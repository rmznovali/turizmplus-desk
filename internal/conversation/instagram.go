package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	mmodels "github.com/abhinavxd/libredesk/internal/media/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
)

const (
	// instagramMaxTextBytes is Meta's text limit: 1000 bytes of UTF-8, not characters.
	instagramMaxTextBytes  = 1000
	instagramMaxImageBytes = 8 * 1024 * 1024 // Meta's image attachment cap
)

var instagramImageTypes = []string{"image/jpeg", "image/png"}

// instagramProviderStatusRead is the provider_status Instagram read receipts store.
const instagramProviderStatusRead = "read"

// instagramReplyGroupKey ties the messages of one split reply together, so a failed part can fail the parts after it.
const instagramReplyGroupKey = "instagram_reply_group"

// These keys mark an outgoing message that staff sent from the channel's own phone app.
const (
	InstagramAppReplyMetaKey = "instagram_app_reply"
	WhatsAppAppReplyMetaKey  = "whatsapp_app_reply"
)

// appReplyAfterRead is a test seam, run once RecordAppReply holds the conversation lock.
var appReplyAfterRead atomic.Pointer[func()]

// RecordAppReply stores a reply sent from the Instagram or WhatsApp Business phone app as a sent team reply. It never enters the send queue.
// sentAt is when the provider says the reply was sent: a reply stored after a retry keeps its place in the thread. Zero means now.
func (m *Manager) RecordAppReply(msg models.Message, sentAt time.Time) (models.Message, error) {
	systemUser, err := m.userStore.GetSystemUser()
	if err != nil {
		return models.Message{}, err
	}
	msg.Type = models.MessageOutgoing
	msg.SenderType = models.SenderTypeAgent
	msg.SenderID = systemUser.ID
	msg.Status = models.MessageStatusSent
	metaKey := InstagramAppReplyMetaKey
	if msg.Channel == inbox.ChannelWhatsApp {
		metaKey = WhatsAppAppReplyMetaKey
	}
	msg.Meta = json.RawMessage(`{"` + metaKey + `":true}`)

	if err := m.uploadMessageAttachments(&msg); err != nil {
		return models.Message{}, err
	}
	tx, err := m.db.Beginx()
	if err != nil {
		m.lo.Error("error beginning message insert transaction", "error", err)
		return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()
	// A reply stored late must not drag the conversation back in time, nor answer a guest message that came after it.
	var latest struct {
		LastMessageAt sql.NullTime `db:"last_message_at"`
		LastInbound   sql.NullTime `db:"last_inbound_at"`
	}
	if err := tx.Stmtx(m.q.LockConversationForAppReply).Get(&latest, msg.ConversationID); err != nil {
		m.lo.Error("error reading the conversation before a phone app reply", "conversation_id", msg.ConversationID, "error", err)
		return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if hook := appReplyAfterRead.Load(); hook != nil {
		(*hook)()
	}
	inlineUUIDs, err := m.InsertMessageTx(tx, &msg)
	if err != nil {
		return models.Message{}, err
	}
	answersLatest, skipLastMessage := true, false
	if !sentAt.IsZero() {
		if _, err := tx.Exec(`UPDATE conversation_messages SET created_at = $1 WHERE id = $2`, sentAt, msg.ID); err != nil {
			m.lo.Error("error setting the time of a phone app reply", "message_id", msg.ID, "error", err)
			return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		msg.CreatedAt = sentAt
		// An older reply must not become the conversation's last message.
		skipLastMessage = latest.LastMessageAt.Valid && sentAt.Before(latest.LastMessageAt.Time)
		// last_inbound_at is the guest's event time, the same clock as sentAt.
		answersLatest = !latest.LastInbound.Valid || !sentAt.Before(latest.LastInbound.Time)
	}
	// Decided and saved under the row lock, so no guest message can be overwritten as the last one.
	lastMessage := m.appReplyLastMessageText(&msg, inlineUUIDs)
	if !skipLastMessage {
		if _, err := tx.Stmtx(m.q.UpdateConversationLastMessage).Exec(msg.ConversationID, msg.ConversationUUID, lastMessage, msg.SenderType, msg.CreatedAt, msg.Type, msg.Private, msg.SenderID); err != nil {
			m.lo.Error("error updating conversation last message", "error", err)
			return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}
	if err := tx.Commit(); err != nil {
		m.lo.Error("error committing message insert transaction", "error", err)
		return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	m.afterAppReplyInsert(&msg, inlineUUIDs, lastMessage)
	if answersLatest {
		m.recordAgentReply(msg)
	}
	return msg, nil
}

// appReplyLastMessageText is the list preview of a message, as AfterMessageInsert builds it.
func (m *Manager) appReplyLastMessageText(message *models.Message, inlineUUIDs []string) string {
	lastMessage := message.TextContent
	if strings.TrimSpace(lastMessage) == "" {
		switch {
		case len(message.Media) > 0:
			lastMessage = m.getMediaPreview(message.Media[0])
		case len(inlineUUIDs) > 0:
			lastMessage = m.i18n.T("globals.terms.image")
		}
	}
	return lastMessage
}

// afterAppReplyInsert is AfterMessageInsert for a phone reply without the last-message update, which RecordAppReply already did under the row lock.
// It repeats AfterMessageInsert's other steps because upstream's always overwrites the last message.
func (m *Manager) afterAppReplyInsert(message *models.Message, inlineUUIDs []string, lastMessage string) {
	m.addConversationParticipant(message.SenderID, message.ConversationUUID)

	var convItem *models.ConversationListItem
	if item, err := m.GetConversationListItem(message.ConversationUUID); err == nil {
		convItem = &item
	} else {
		m.lo.Error("error fetching conversation list item for broadcast", "uuid", message.ConversationUUID, "error", err)
	}
	m.BroadcastNewMessage(message, convItem, lastMessage)

	if refetched, err := m.GetMessage(message.UUID); err != nil {
		m.lo.Error("error fetching message after insert", "error", err)
	} else {
		*message = refetched
	}
	m.webhookStore.TriggerEvent(wmodels.EventMessageCreated, message)
}

// RunNewConversationRules runs the new-conversation rules of a thread a phone-app reply already announced, so it is not announced twice.
func (m *Manager) RunNewConversationRules(conversationUUID string) {
	conversation, err := m.GetConversation(0, conversationUUID, "")
	if err != nil {
		m.lo.Error("error fetching conversation for the new-conversation rules", "conversation_uuid", conversationUUID, "error", err)
		return
	}
	m.automation.EvaluateNewConversationRules(conversation)
}

// ConversationHasMessages reports whether a conversation holds any incoming or outgoing message, or with incomingOnly any guest message.
func (m *Manager) ConversationHasMessages(conversationID int, incomingOnly bool) (bool, error) {
	var has bool
	if err := m.db.Get(&has, `SELECT EXISTS (SELECT 1 FROM conversation_messages WHERE conversation_id = $1 AND (type = 'incoming' OR (NOT $2 AND type = 'outgoing')))`, conversationID, incomingOnly); err != nil {
		return false, err
	}
	return has, nil
}

// TriggerConversationCreated tells integrations about a conversation the phone-app echo started. No new-conversation rules run for it.
func (m *Manager) TriggerConversationCreated(conversationUUID string) {
	conversation, err := m.GetConversation(0, conversationUUID, "")
	if err != nil {
		m.lo.Error("error fetching conversation for the created webhook", "conversation_uuid", conversationUUID, "error", err)
		return
	}
	m.webhookStore.TriggerEvent(wmodels.EventConversationCreated, conversation)
}

// AwaitsNewConversationRules reports whether staff started this thread from the WhatsApp phone app and the guest has not written yet.
func (m *Manager) AwaitsNewConversationRules(conversationID int) (bool, error) {
	var awaits bool
	err := m.db.Get(&awaits, `SELECT COALESCE((
		SELECT type = 'outgoing' AND COALESCE((meta->>'whatsapp_app_reply')::boolean, false) FROM conversation_messages
		WHERE conversation_id = $1 AND type IN ('incoming', 'outgoing') AND private = false ORDER BY id LIMIT 1
	), false) AND NOT EXISTS (SELECT 1 FROM conversation_messages WHERE conversation_id = $1 AND type = 'incoming')`, conversationID)
	return awaits, err
}

// HasInFlightOutgoing reports whether a reply to this contact is queued but has no provider message id yet.
func (m *Manager) HasInFlightOutgoing(contactID, inboxID int) (bool, error) {
	var inFlight bool
	if err := m.q.HasInFlightOutgoing.Get(&inFlight, contactID, inboxID); err != nil {
		return false, err
	}
	return inFlight, nil
}

// ApplyInstagramSeen marks our sent messages up to the one with this provider id as read. An unknown id is ignored.
func (m *Manager) ApplyInstagramSeen(mid string, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}
	ts := at.UTC().Format(time.RFC3339)
	patch, err := json.Marshal(map[string]any{
		"provider_status":            instagramProviderStatusRead,
		"provider_status_updated_at": ts,
		"provider_read_at":           ts,
	})
	if err != nil {
		return err
	}
	var rows []struct {
		UUID             string          `db:"uuid"`
		ConversationUUID string          `db:"conversation_uuid"`
		Meta             json.RawMessage `db:"meta"`
	}
	if err := m.q.ApplyInstagramSeen.Select(&rows, mid, patch); err != nil && !errors.Is(err, sql.ErrNoRows) {
		m.lo.Error("error applying instagram seen receipt", "source_id", mid, "error", err)
		return err
	}
	for _, r := range rows {
		m.BroadcastMessageUpdate(r.ConversationUUID, r.UUID, map[string]any{"meta": stripCSATUUID(r.Meta)})
	}
	return nil
}

// prepareInstagramOutbound checks a reply against Instagram's rules and writes the recipient into metaMap.
// It returns the plain-text messages to queue, in order: each at most 1000 bytes, or none for a one-photo reply.
func (m *Manager) prepareInstagramOutbound(inboxRecord imodels.Inbox, conversationUUID, content string, media []mmodels.Media, metaMap map[string]any) ([]string, error) {
	var conv struct {
		InboxID   int `db:"inbox_id"`
		ContactID int `db:"contact_id"`
	}
	if err := m.q.GetConversationInboxContact.Get(&conv, conversationUUID); err != nil {
		m.lo.Error("error fetching conversation inbox and contact", "conversation_uuid", conversationUUID, "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if conv.InboxID != inboxRecord.ID {
		return nil, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	igsid, err := m.instagramGuestID(conv.ContactID)
	if err != nil {
		return nil, err
	}
	if igsid == "" {
		return nil, envelope.NewError(envelope.InputError, m.i18n.T("conversation.instagram.error.contactNotLinked"), nil)
	}
	if !m.whatsAppWindowOpen(conv.ContactID, conv.InboxID) {
		return nil, envelope.NewError(envelope.InputError, m.i18n.T("conversation.instagram.error.windowClosed"), nil)
	}
	text := strings.TrimSpace(stringutil.HTML2Instagram(content))
	if len(media) > 1 {
		return nil, envelope.NewError(envelope.InputError, m.i18n.T("conversation.instagram.error.oneAttachment"), nil)
	}
	for _, md := range media {
		if !slices.Contains(instagramImageTypes, strings.ToLower(md.ContentType)) {
			return nil, envelope.NewError(envelope.InputError, m.i18n.Ts("conversation.instagram.error.imageOnly", "name", md.Filename), nil)
		}
		if md.Size > instagramMaxImageBytes {
			return nil, envelope.NewError(envelope.InputError, m.i18n.Ts("conversation.instagram.error.imageTooLarge", "name", md.Filename, "size", strconv.Itoa(instagramMaxImageBytes/(1024*1024))), nil)
		}
		if text != "" {
			return nil, envelope.NewError(envelope.InputError, m.i18n.T("conversation.instagram.error.textWithImage"), nil)
		}
	}
	if len(media) == 0 && text == "" {
		return nil, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.messageOrAttachmentRequired"), nil)
	}

	raw, err := json.Marshal(instagram.SendMeta{RecipientID: igsid})
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	metaMap["instagram"] = json.RawMessage(raw)
	if len(media) > 0 {
		return nil, nil
	}
	return splitInstagramText(text, instagramMaxTextBytes), nil
}

// splitInstagramText cuts text into parts of at most max bytes, at whitespace when possible and never inside a rune.
func splitInstagramText(text string, max int) []string {
	var parts []string
	for len(text) > max {
		cut := graphemeCut(text, max)
		at := strings.LastIndexFunc(text[:cut], unicode.IsSpace)
		if at <= 0 {
			parts = append(parts, text[:cut])
			text = text[cut:]
			continue
		}
		_, width := utf8.DecodeRuneInString(text[at:])
		parts = append(parts, strings.TrimRightFunc(text[:at], unicode.IsSpace))
		text = strings.TrimLeftFunc(text[at+width:], unicode.IsSpace)
	}
	return append(parts, text)
}

// graphemeCut returns where to cut text at most max bytes in: never inside a rune and, when a clean break exists, never inside a character
// built from several runes (letter plus accent, emoji with a skin tone or joiners).
func graphemeCut(text string, max int) int {
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	safe := cut
	for safe > 0 {
		next, _ := utf8.DecodeRuneInString(text[safe:])
		prev, size := utf8.DecodeLastRuneInString(text[:safe])
		insideFlag := isRegionalIndicator(next) && isRegionalIndicator(prev) && trailingRegionalIndicators(text[:safe])%2 == 1
		if !continuesCharacter(next) && prev != zeroWidthJoiner && !insideFlag {
			return safe
		}
		safe -= size
	}
	// One unbreakable character longer than max: cut it at the rune boundary.
	return cut
}

const zeroWidthJoiner = '\u200d'

// continuesCharacter reports runes that attach to the one before: marks, joiners, skin tones and emoji tag characters.
func continuesCharacter(r rune) bool {
	return r == zeroWidthJoiner || unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) || (r >= 0x1F3FB && r <= 0x1F3FF) || (r >= 0xE0020 && r <= 0xE007F)
}

// A flag is two regional indicators, so a cut between them splits it.
func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

func trailingRegionalIndicators(s string) int {
	n := 0
	for {
		r, size := utf8.DecodeLastRuneInString(s)
		if !isRegionalIndicator(r) {
			return n
		}
		n++
		s = s[:len(s)-size]
	}
}

// sendInstagramCSAT sends the rating link inside the 24-hour window. Outside it the survey is skipped.
func (m *Manager) sendInstagramCSAT(actorUserID int, conversation models.Conversation, csatUUID, csatURL string) error {
	if !m.whatsAppWindowOpen(conversation.ContactID, conversation.InboxID) {
		m.lo.Info("instagram CSAT skipped: the 24-hour window is closed", "conversation_uuid", conversation.UUID)
		return nil
	}
	meta := map[string]any{"is_csat": true, "is_automated": true, "csat_uuid": csatUUID}
	content := m.i18n.Ts("conversation.instagram.csatMessage", "link", csatURL)
	if _, err := m.QueueReply(nil, conversation.InboxID, actorUserID, conversation.ContactID, conversation.UUID, content, nil, nil, nil, "" /** sendFrom **/, meta); err != nil {
		m.lo.Error("error sending instagram CSAT link", "conversation_uuid", conversation.UUID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// instagramGuestID returns the contact's Instagram-scoped ID, or "" when none is linked.
func (m *Manager) instagramGuestID(contactID int) (string, error) {
	identities, err := m.userStore.GetChannelIdentities(contactID)
	if err != nil {
		return "", err
	}
	for _, identity := range identities {
		if identity.Channel == instagram.ChannelInstagram {
			return identity.Identifier, nil
		}
	}
	return "", nil
}

// InstagramSeenTarget returns the inbox ID and guest IGSID of the latest unseen inbound message, or zero values when there is none.
func (m *Manager) InstagramSeenTarget(uuid string, userID int, messageUUID string) (int, string, error) {
	var row struct {
		InboxID   int `db:"inbox_id"`
		ContactID int `db:"contact_id"`
	}
	if err := m.q.GetInstagramSeenTarget.Get(&row, uuid, userID, messageUUID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", nil
		}
		return 0, "", err
	}
	igsid, err := m.instagramGuestID(row.ContactID)
	if err != nil {
		return 0, "", err
	}
	return row.InboxID, igsid, nil
}

// queueInstagramParts queues a long Instagram reply whole or not at all. The first message is the one returned, and the echo id and citations belong to it alone.
func (m *Manager) queueInstagramParts(message models.Message, extraParts []string, metaMap map[string]any) (models.Message, error) {
	group, err := stringutil.RandomAlphanumeric(16)
	if err != nil {
		return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	metaMap[instagramReplyGroupKey] = group
	firstMeta, err := json.Marshal(metaMap)
	if err != nil {
		return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	message.Meta = firstMeta
	delete(metaMap, "echo_id")
	delete(metaMap, "ai_article_ids")
	extraMeta, err := json.Marshal(metaMap)
	if err != nil {
		return models.Message{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	batch := []*models.Message{&message}
	for _, part := range extraParts {
		next := message
		next.ID, next.UUID, next.Content, next.Meta = 0, "", part, extraMeta
		batch = append(batch, &next)
	}
	if err := m.insertMessages(batch); err != nil {
		return models.Message{}, err
	}
	return message, nil
}

// failedEarlierInstagramPart reports whether an earlier part of the same split reply already failed. Parts go out one at a time in order, so the guest must never get part 2 without part 1.
func (m *Manager) failedEarlierInstagramPart(message models.Message) bool {
	var meta map[string]any
	if json.Unmarshal(message.Meta, &meta) != nil {
		return false
	}
	group, _ := meta[instagramReplyGroupKey].(string)
	if group == "" {
		return false
	}
	var failed bool
	if err := m.db.Get(&failed, `SELECT EXISTS (SELECT 1 FROM conversation_messages WHERE conversation_id = $1 AND id < $2 AND status = 'failed' AND meta->>$3 = $4)`,
		message.ConversationID, message.ID, instagramReplyGroupKey, group); err != nil {
		m.lo.Error("error checking earlier parts of an instagram reply", "message_uuid", message.UUID, "error", err)
		return false
	}
	return failed
}

// insertMessages inserts the messages in one transaction. The post-commit effects run only once it has committed.
func (m *Manager) insertMessages(messages []*models.Message) error {
	tx, err := m.db.Beginx()
	if err != nil {
		m.lo.Error("error beginning message insert transaction", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	inlineUUIDs := make([][]string, len(messages))
	for i, msg := range messages {
		if inlineUUIDs[i], err = m.InsertMessageTx(tx, msg); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		m.lo.Error("error committing message insert transaction", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	for i, msg := range messages {
		m.AfterMessageInsert(msg, inlineUUIDs[i])
	}
	return nil
}
