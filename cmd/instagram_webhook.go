package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/attachment"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/streamqueue"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

const (
	instagramMediaAttemptTimeout = 3 * time.Minute
	instagramMediaMaxAttempts    = 3
	instagramProfileTimeout      = 10 * time.Second
	instagramUnsupportedPreview  = "[unsupported Instagram message]"
	instagramEchoPoll            = 250 * time.Millisecond

	// instagramBadSignatureRule is the rate limit rule for webhook posts that fail the signature check.
	instagramBadSignatureRule = "instagram_webhook"
)

var (
	errNoEnabledInstagramInbox = errors.New("no enabled instagram inbox for event")
	errInstagramEchoPending    = errors.New("instagram echo is waiting for an in-flight send")
	instagramEchoWait          = 2 * time.Second // var so tests can shorten it
	instagramEchoBetweenChecks func()            // test seam: runs between the in-flight and existence reads

	// instagramGuestLocks serializes the events of one guest, so a redelivered mid cannot be stored twice.
	instagramGuestLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)}
	// instagramConversationLocks serializes the open-conversation lookup + create per contact and inbox.
	instagramConversationLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)}
	instagramMediaRetryDelay   = 2 * time.Second // var so tests can shorten it
)

type instagramMediaResult struct {
	Media      instagram.ParsedMedia
	Attachment *attachment.Attachment // nil when the download failed for good
	TooLarge   bool                   // the media exceeds the upload limit, so there is no copy
}

// processInstagramPayload applies every event in one delivery. Returning an error retries the whole delivery.
func processInstagramPayload(ctx context.Context, app *App, payload *instagram.WebhookPayload) error {
	var errs []error
	for _, ev := range payload.Events() {
		if err := ingestInstagramEvent(ctx, app, ev); err != nil {
			app.lo.Error("error ingesting instagram event", "kind", ev.Kind, "mid", ev.MID, "error", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func ingestInstagramEvent(ctx context.Context, app *App, ev instagram.ParsedEvent) error {
	switch ev.Kind {
	case instagram.EventMessage:
		return ingestInstagramMessage(ctx, app, ev)
	case instagram.EventEcho:
		return ingestInstagramEcho(ctx, app, ev)
	case instagram.EventSeen:
		return applyInstagramSeenEvent(app, ev)
	default:
		app.lo.Debug("ignoring instagram event kind", "kind", ev.Kind, "mid", ev.MID)
		return nil
	}
}

func ingestInstagramMessage(ctx context.Context, app *App, ev instagram.ParsedEvent) error {
	if ev.MID == "" || ev.GuestID == "" {
		// A retry cannot fill in a missing id, so drop it instead of retrying until the dead-letter queue.
		app.lo.Error("dropping instagram message without a message id or sender", "account_id", ev.AccountID, "mid", ev.MID, "guest_id", ev.GuestID)
		return nil
	}

	inbRec, cfg, err := resolveInstagramInbox(app, ev.AccountID)
	if errors.Is(err, errNoEnabledInstagramInbox) {
		// Retrying cannot fix an unknown or disabled account, so drop instead of poisoning the delivery.
		app.lo.Warn("dropping instagram message: no enabled inbox for account", "account_id", ev.AccountID, "mid", ev.MID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolving inbox: %w", err)
	}
	inboxID := inbRec.ID

	defer instagramGuestLocks.lock(ev.AccountID + ":" + ev.GuestID)()

	contactID, err := upsertInstagramContact(ctx, app, cfg, ev.GuestID)
	if err != nil {
		return fmt.Errorf("resolving contact: %w", err)
	}
	contact, err := app.user.GetContactOrVisitor(contactID, "" /** email **/)
	if err != nil {
		return fmt.Errorf("checking contact: %w", err)
	}
	if !contact.Enabled {
		return nil
	}

	// Skip the media download up front when the message is already ingested (retries, Meta redeliveries).
	if exists, err := app.conversation.AdvanceWhatsAppWindowForMessage(ev.MID, ev.Timestamp); err != nil {
		return fmt.Errorf("repairing duplicate: %w", err)
	} else if exists {
		return nil
	}

	results, err := fetchInstagramMedia(ctx, app, ev.Media)
	if err != nil {
		return fmt.Errorf("downloading instagram media: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	defer instagramConversationLocks.lock(strconv.Itoa(contactID) + ":" + strconv.Itoa(inboxID))()

	content := instagramMessageContent(app, ev, results)

	conversationID, conversationUUID, isNewConversation, rulesOnly, err := findOrCreateInstagramConversation(app, inbRec, contactID, content, true)
	if err != nil {
		return err
	}
	attachments := instagramAttachments(results)

	var meta json.RawMessage
	if ev.Unsupported && content == instagramUnsupportedPreview {
		meta = json.RawMessage(`{"ig_unsupported":true}`)
	}

	msg := cmodels.Message{
		Channel:          instagramChannel.ChannelInstagram,
		ConversationID:   conversationID,
		ConversationUUID: conversationUUID,
		SenderID:         contactID,
		SenderType:       cmodels.SenderTypeContact,
		Type:             cmodels.MessageIncoming,
		Status:           cmodels.MessageStatusReceived,
		InboxID:          inboxID,
		Content:          content,
		ContentType:      cmodels.ContentTypeText,
		SourceID:         null.StringFrom(ev.MID),
		Attachments:      attachments,
		Meta:             meta,
	}
	if _, err := app.conversation.ProcessIncomingWhatsAppMessage(msg, isNewConversation, ev.Timestamp); err != nil {
		return fmt.Errorf("processing instagram message: %w", err)
	}
	if rulesOnly {
		app.conversation.RunInstagramNewConversationRules(conversationUUID)
	}
	return nil
}

// ingestInstagramEcho stores a reply staff sent from the Instagram phone app as a team reply.
// The echo of a reply sent from this Desk is skipped: it either already has its mid stored, or the send is still in flight.
func ingestInstagramEcho(ctx context.Context, app *App, ev instagram.ParsedEvent) error {
	if ev.MID == "" || ev.GuestID == "" {
		app.lo.Error("dropping instagram echo without a message id or recipient", "account_id", ev.AccountID, "mid", ev.MID, "guest_id", ev.GuestID)
		return nil
	}

	inbRec, cfg, err := resolveInstagramInbox(app, ev.AccountID)
	if errors.Is(err, errNoEnabledInstagramInbox) {
		app.lo.Warn("dropping instagram echo: no enabled inbox for account", "account_id", ev.AccountID, "mid", ev.MID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolving inbox: %w", err)
	}
	inboxID := inbRec.ID

	defer instagramGuestLocks.lock(ev.AccountID + ":" + ev.GuestID)()

	if exists, err := app.conversation.MessageExists(ev.MID); err != nil {
		return fmt.Errorf("checking duplicate: %w", err)
	} else if exists {
		return nil
	}

	contactID, err := upsertInstagramContact(ctx, app, cfg, ev.GuestID)
	if err != nil {
		return fmt.Errorf("resolving contact: %w", err)
	}

	// Read "in flight" first and "exists" second: a send that finished before the first read has its mid stored by the second.
	for deadline := time.Now().Add(instagramEchoWait); ; {
		inFlight, err := app.conversation.HasInFlightOutgoing(contactID, inboxID)
		if err != nil {
			return fmt.Errorf("checking in-flight send: %w", err)
		}
		if instagramEchoBetweenChecks != nil {
			instagramEchoBetweenChecks()
		}
		if exists, err := app.conversation.MessageExists(ev.MID); err != nil {
			return fmt.Errorf("checking duplicate: %w", err)
		} else if exists {
			return nil
		}
		if !inFlight {
			break
		}
		if !time.Now().Before(deadline) {
			if streamqueue.IsLastAttempt(ctx) {
				// The queue dead-letters after this delivery, and a phone reply must never be lost: record it.
				app.lo.Warn("instagram echo still waiting for an in-flight send on the last attempt, recording it as a phone reply", "mid", ev.MID)
				break
			}
			return errInstagramEchoPending
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(instagramEchoPoll):
		}
	}

	results, err := fetchInstagramMedia(ctx, app, ev.Media)
	if err != nil {
		return fmt.Errorf("downloading instagram media: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	defer instagramConversationLocks.lock(strconv.Itoa(contactID) + ":" + strconv.Itoa(inboxID))()

	content := instagramMessageContent(app, ev, results)

	conversationID, conversationUUID, isNewConversation, _, err := findOrCreateInstagramConversation(app, inbRec, contactID, content, false)
	if err != nil {
		return err
	}
	attachments := instagramAttachments(results)

	if _, err := app.conversation.RecordInstagramAppReply(cmodels.Message{
		Channel:          instagramChannel.ChannelInstagram,
		ConversationID:   conversationID,
		ConversationUUID: conversationUUID,
		InboxID:          inboxID,
		Content:          content,
		ContentType:      cmodels.ContentTypeText,
		SourceID:         null.StringFrom(ev.MID),
		Attachments:      attachments,
	}, ev.Timestamp); err != nil {
		return fmt.Errorf("recording instagram app reply: %w", err)
	}
	// A thread started from the phone app is a new conversation like any other: integrations hear about it, but no new-conversation rules run.
	if isNewConversation {
		app.conversation.TriggerInstagramConversationCreated(conversationUUID)
	}
	return nil
}

// findOrCreateInstagramConversation returns the conversation a message belongs in: the open one, a recently resolved one the insert reopens, or a new one.
// isNew means the thread is not announced yet (new, or left empty by an attempt whose insert failed): the message insert announces it and runs the new-conversation rules.
// rulesOnly is for a guest message in a thread a phone reply already announced: it has no guest message yet, so only the rules still have to run.
func findOrCreateInstagramConversation(app *App, inbRec imodels.Inbox, contactID int, content string, forGuest bool) (int, string, bool, bool, error) {
	inboxID := inbRec.ID
	id, uuid, err := app.conversation.GetLatestOpenConversationForContact(contactID, inboxID)
	if errors.Is(err, sql.ErrNoRows) && inbRec.ReopenWindowHours > 0 {
		// Reuse a recently-resolved conversation. The message insert hook reopens it.
		id, uuid, err = app.conversation.GetReopenableConversationForContact(contactID, inboxID, inbRec.ReopenWindowHours)
	}
	if errors.Is(err, sql.ErrNoRows) {
		id, uuid, err = app.conversation.CreateConversation(
			contactID,
			inboxID,
			content,    /** last_message **/
			time.Now(), /** last_message_at **/
			"",         /** subject **/
			false,      /** append_ref_num_to_subject **/
			nil,        /** meta **/
			nil,        /** custom_attributes **/
			0,          /** max_conversations **/
			0,          /** rate_limit_window **/
		)
		if err != nil {
			return 0, "", false, false, fmt.Errorf("creating conversation: %w", err)
		}
		return id, uuid, true, false, nil
	}
	if err != nil {
		return 0, "", false, false, fmt.Errorf("looking up conversation: %w", err)
	}
	hasMessages, err := app.conversation.ConversationHasMessages(id, false)
	if err != nil {
		return 0, "", false, false, fmt.Errorf("checking conversation messages: %w", err)
	}
	if !forGuest || !hasMessages {
		return id, uuid, !hasMessages, false, nil
	}
	hasGuestMessage, err := app.conversation.ConversationHasMessages(id, true)
	if err != nil {
		return 0, "", false, false, fmt.Errorf("checking conversation messages: %w", err)
	}
	return id, uuid, false, !hasGuestMessage, nil
}

// instagramAttachments collects the downloaded copies.
func instagramAttachments(results []instagramMediaResult) attachment.Attachments {
	var attachments attachment.Attachments
	for _, r := range results {
		if r.Attachment != nil {
			attachments = append(attachments, *r.Attachment)
		}
	}
	return attachments
}

// applyInstagramSeenEvent marks our messages the guest has read.
func applyInstagramSeenEvent(app *App, ev instagram.ParsedEvent) error {
	if ev.MID == "" {
		return nil
	}
	return app.conversation.ApplyInstagramSeen(ev.MID, ev.Timestamp)
}

// resolveInstagramInbox finds the enabled inbox of a professional account. A GetAll failure is retryable, unlike an unknown account.
func resolveInstagramInbox(app *App, accountID string) (imodels.Inbox, instagramChannel.Config, error) {
	entries, err := app.instagramCache.enabledInboxes(app)
	if err != nil {
		return imodels.Inbox{}, instagramChannel.Config{}, err
	}
	for _, e := range entries {
		if e.cfg.InstagramID == accountID {
			return e.rec, e.cfg, nil
		}
	}
	return imodels.Inbox{}, instagramChannel.Config{}, errNoEnabledInstagramInbox
}

// decodeInstagramConfig decodes the config of an Instagram inbox record.
func decodeInstagramConfig(rec imodels.Inbox) (instagramChannel.Config, error) {
	var cfg instagramChannel.Config
	err := json.Unmarshal(rec.Config, &cfg)
	return cfg, err
}

// forEachEnabledInstagramInbox invokes fn with each enabled Instagram inbox's record and decoded config. Returning false stops iteration.
func forEachEnabledInstagramInbox(app *App, fn func(rec imodels.Inbox, cfg instagramChannel.Config) bool) error {
	return forEachInstagramInbox(app, false, fn)
}

// forEachInstagramInbox is forEachEnabledInstagramInbox, optionally with the disabled inboxes too.
func forEachInstagramInbox(app *App, includeDisabled bool, fn func(rec imodels.Inbox, cfg instagramChannel.Config) bool) error {
	inboxes, err := app.inbox.GetAll()
	if err != nil {
		// GetAll fails wholesale when any single row cannot be decoded, so an empty result here is not "no inboxes".
		return fmt.Errorf("listing inboxes: %w", err)
	}
	for _, rec := range inboxes {
		if rec.Channel != instagramChannel.ChannelInstagram || (!rec.Enabled && !includeDisabled) {
			continue
		}
		cfg, err := decodeInstagramConfig(rec)
		if err != nil {
			app.lo.Warn("skipping instagram inbox with unparseable config", "inbox_id", rec.ID, "error", err)
			continue
		}
		if !fn(rec, cfg) {
			return nil
		}
	}
	return nil
}

// instagramConfigForInbox prefers the running inbox's in-memory config. The DB fallback covers disabled or unregistered inboxes.
func instagramConfigForInbox(app *App, inboxID int) (instagramChannel.Config, error) {
	if inb, err := app.inbox.Get(inboxID); err == nil {
		if ig, ok := inb.(interface {
			Config() instagramChannel.Config
		}); ok {
			return ig.Config(), nil
		}
	}
	rec, err := app.inbox.GetDBRecord(inboxID)
	if err != nil {
		return instagramChannel.Config{}, err
	}
	if rec.Channel != instagramChannel.ChannelInstagram {
		return instagramChannel.Config{}, fmt.Errorf("inbox %d is not an instagram inbox", rec.ID)
	}
	cfg, err := decodeInstagramConfig(rec)
	if err != nil {
		return instagramChannel.Config{}, fmt.Errorf("decoding instagram inbox config: %w", err)
	}
	return cfg, nil
}

// upsertInstagramContact returns the contact of a guest, creating it with the Instagram profile name on first sight.
func upsertInstagramContact(ctx context.Context, app *App, cfg instagramChannel.Config, igsid string) (int, error) {
	id, err := app.user.GetContactIDByChannelIdentity(instagramChannel.ChannelInstagram, igsid)
	if err == nil {
		return id, nil
	}
	var envErr envelope.Error
	if !errors.As(err, &envErr) || envErr.ErrorType != envelope.NotFoundError {
		return 0, err
	}

	pctx, cancel := context.WithTimeout(ctx, instagramProfileTimeout)
	defer cancel()
	profile, err := app.instagramClient.GetUserProfile(pctx, cfg.Account(), igsid)
	if err != nil {
		app.lo.Warn("error fetching instagram profile, creating contact without a name", "igsid", igsid, "error", err)
		profile = instagram.UserProfile{}
	}
	name := profile.Name
	first, last := splitName(name)
	if name == "" && profile.Username != "" {
		first, last = "@"+profile.Username, ""
	}
	contact := umodels.User{
		Type:      umodels.UserTypeContact,
		FirstName: first,
		LastName:  last,
	}
	return app.user.UpsertContactByChannelIdentity(instagramChannel.ChannelInstagram, igsid, &contact)
}

// fetchInstagramMedia downloads a copy of every media item. A permanent failure leaves Attachment nil so a placeholder is stored. Any other failure propagates for a queue retry.
func fetchInstagramMedia(ctx context.Context, app *App, media []instagram.ParsedMedia) ([]instagramMediaResult, error) {
	results := make([]instagramMediaResult, 0, len(media))
	maxBytes := int64(app.consts.Load().(*constants).MaxFileUploadSizeMB) * 1024 * 1024
	for _, m := range media {
		var (
			body        []byte
			contentType string
			err         error
			tooLarge    bool
		)
		for attempt := 1; ; attempt++ {
			dlCtx, cancel := context.WithTimeout(ctx, instagramMediaAttemptTimeout)
			body, contentType, err = app.instagramClient.DownloadMedia(dlCtx, m.URL, maxBytes)
			cancel()
			if err == nil {
				break
			}
			if errors.Is(err, instagram.ErrMediaTooLarge) {
				app.lo.Warn("instagram media exceeds the configured upload limit, inserting placeholder", "kind", m.Kind, "max_bytes", maxBytes)
				tooLarge = true
				break
			}
			if isPermanentInstagramMediaError(err) {
				app.lo.Warn("instagram media permanently unavailable, inserting placeholder", "kind", m.Kind, "error", err)
				break
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if attempt >= instagramMediaMaxAttempts && streamqueue.IsLastAttempt(ctx) {
				// Never lose a guest message: the queue dead-letters after this delivery, so store the placeholder.
				app.lo.Warn("instagram media still failing on the last queue attempt, inserting placeholder", "kind", m.Kind, "error", err)
				break
			}
			if attempt >= instagramMediaMaxAttempts {
				app.lo.Warn("error downloading instagram media, will retry job", "kind", m.Kind, "attempts", attempt, "error", err)
				return nil, err
			}
			app.lo.Warn("error downloading instagram media, retrying", "kind", m.Kind, "attempt", attempt, "error", err)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(instagramMediaRetryDelay):
			}
		}

		res := instagramMediaResult{Media: m, TooLarge: tooLarge}
		if err == nil && len(body) == 0 {
			app.lo.Warn("instagram media downloaded empty, inserting placeholder", "kind", m.Kind)
		} else if err == nil {
			res.Attachment = &attachment.Attachment{
				Name:        defaultMediaFilename(instagramFileKind(contentType), contentType),
				ContentType: contentType,
				Content:     body,
				Size:        len(body),
				Disposition: attachment.DispositionAttachment,
			}
		}
		results = append(results, res)
	}
	return results, nil
}

func instagramFileKind(contentType string) string {
	for _, kind := range []string{"image", "video", "audio"} {
		if strings.HasPrefix(contentType, kind+"/") {
			return kind
		}
	}
	return "document"
}

// isPermanentInstagramMediaError reports whether a retry cannot help: a 4xx answer (except 408 and 429), or a URL the client refuses to fetch.
// Anything unrecognised, such as a network error, is treated as transient.
func isPermanentInstagramMediaError(err error) bool {
	var ae *instagram.APIError
	if errors.As(err, &ae) {
		return ae.StatusCode >= 400 && ae.StatusCode < 500 &&
			ae.StatusCode != http.StatusRequestTimeout && ae.StatusCode != http.StatusTooManyRequests
	}
	return errors.Is(err, instagram.ErrMediaRefused)
}

// instagramMessageContent builds the stored text: the guest's text, then one line per shared item, then placeholders for media that could not be saved.
func instagramMessageContent(app *App, ev instagram.ParsedEvent, results []instagramMediaResult) string {
	var lines []string
	if ev.Text != "" {
		lines = append(lines, ev.Text)
	}
	for _, r := range results {
		var key string
		switch r.Media.Kind {
		case instagram.MediaStoryMention:
			key = "conversation.instagram.storyMention"
		case instagram.MediaStoryReply:
			key = "conversation.instagram.storyReply"
		case instagram.MediaStoryShare:
			key = "conversation.instagram.sharedStory"
		case instagram.MediaPost:
			key = "conversation.instagram.sharedPost"
		case instagram.MediaReel:
			key = "conversation.instagram.sharedReel"
		}
		if key != "" {
			lines = append(lines, app.i18n.Ts(key, "link", r.Media.URL))
			switch {
			case r.Attachment != nil:
			case r.TooLarge:
				lines = append(lines, app.i18n.T("conversation.instagram.mediaTooLarge"))
			default:
				lines = append(lines, app.i18n.T("conversation.instagram.mediaExpired"))
			}
			continue
		}
		if r.Attachment == nil {
			switch r.Media.Kind {
			case instagram.MediaImage, instagram.MediaVideo, instagram.MediaAudio, instagram.MediaFile:
				lines = append(lines, "["+r.Media.Kind+"]")
			}
		}
	}
	if len(lines) == 0 && ev.Unsupported {
		return instagramUnsupportedPreview
	}
	return strings.Join(lines, "\n")
}

func handleInstagramWebhookVerify(r *fastglue.Request) error {
	app := r.Context.(*App)

	mode := string(r.RequestCtx.QueryArgs().Peek("hub.mode"))
	token := string(r.RequestCtx.QueryArgs().Peek("hub.verify_token"))
	challenge := string(r.RequestCtx.QueryArgs().Peek("hub.challenge"))

	if mode != "subscribe" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "invalid hub.mode", nil, envelope.InputError)
	}
	settings, err := app.instagramCache.appSettings(app)
	if err != nil {
		app.lo.Error("error loading instagram settings for webhook verification", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "error loading settings", nil, envelope.GeneralError)
	}
	if settings.WebhookVerifyToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(settings.WebhookVerifyToken)) != 1 {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "verify token mismatch", nil, envelope.PermissionError)
	}

	r.RequestCtx.SetStatusCode(fasthttp.StatusOK)
	r.RequestCtx.SetBodyString(challenge)
	return nil
}

func handleInstagramWebhookEvent(r *fastglue.Request) error {
	app := r.Context.(*App)

	body := append([]byte(nil), r.RequestCtx.PostBody()...)

	settings, err := app.instagramCache.appSettings(app)
	if err != nil {
		app.lo.Error("error loading instagram settings for webhook event", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "error loading settings", nil, envelope.GeneralError)
	}
	if settings.AppSecret == "" {
		app.lo.Error("instagram webhook rejected: app secret not configured")
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "webhook app secret not configured", nil, envelope.PermissionError)
	}
	signature := string(r.RequestCtx.Request.Header.Peek("X-Hub-Signature-256"))
	if !instagram.VerifySignature(body, signature, settings.AppSecret) {
		app.lo.Warn("instagram webhook signature verification failed")
		// Only requests that fail the signature count, so Meta's own deliveries are never limited.
		if err := app.rateLimit.Check(r.RequestCtx, instagramBadSignatureRule); err != nil {
			return err
		}
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "invalid signature", nil, envelope.PermissionError)
	}

	ingester := app.igIngester()
	if ingester == nil {
		// A webhook can arrive before the first inbox save has started the pipeline.
		if err := ensureInstagramIngester(app); err != nil {
			app.lo.Error("error starting instagram ingester on demand", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "instagram ingester unavailable", nil, envelope.GeneralError)
		}
		ingester = app.igIngester()
	}
	if ingester == nil {
		// No enabled Instagram inbox: retrying cannot help, so acknowledge and drop.
		app.lo.Warn("dropping instagram webhook: no enabled instagram inbox")
		return r.SendEnvelope(map[string]string{"status": "ok"})
	}
	if err := ingester.Enqueue(body); err != nil {
		app.lo.Error("error enqueuing instagram webhook to durable stream, asking meta to retry", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "busy, retry shortly", nil, envelope.GeneralError)
	}

	return r.SendEnvelope(map[string]string{"status": "ok"})
}

// markInstagramSeen tells Instagram the agent has read the guest's messages. Best effort: it logs and swallows failures.
func markInstagramSeen(app *App, inboxID int, igsid string) {
	if app.instagramClient == nil || igsid == "" {
		return
	}
	cfg, err := instagramConfigForInbox(app, inboxID)
	if err != nil {
		app.lo.Error("error fetching inbox config for instagram seen", "inbox_id", inboxID, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), instagramChannel.MetaCallTimeout)
	defer cancel()
	if err := app.instagramClient.MarkSeen(ctx, cfg.Account(), igsid); err != nil {
		app.lo.Warn("error marking instagram conversation seen", "inbox_id", inboxID, "error", err)
	}
}
