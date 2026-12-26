package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	whatsappChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/whatsapp"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	"github.com/volatiletech/null/v9"
)

// ingestWhatsAppEcho stores a reply staff sent from the WhatsApp Business phone app as a team reply.
// Meta sends no echo for replies sent from this Desk, so there is no in-flight send to wait for.
func ingestWhatsAppEcho(ctx context.Context, app *App, inboxID int, m whatsapp.ParsedMessage) error {
	switch m.Type {
	case "reaction", "ephemeral", "edit", "revoke":
		return nil
	}
	identities := whatsAppSenderIdentities(m)
	if m.ID == "" || len(identities) == 0 {
		app.lo.Warn("dropping whatsapp phone app reply without an id or recipient", "inbox_id", inboxID, "wa_message_id", m.ID, "type", m.Type)
		return nil
	}
	if ing := app.ingester(); ing != nil {
		// Same order as ingestWhatsAppMessage to avoid deadlocks.
		keys := slices.Clone(identities)
		slices.Sort(keys)
		for _, identifier := range keys {
			defer ing.lockSender(identifier)()
		}
	}

	inbRec, cfg, err := resolveWhatsAppInbox(app, inboxID, m.PhoneNumberID)
	if errors.Is(err, errNoEnabledWhatsAppInbox) {
		app.lo.Warn("dropping whatsapp phone app reply: no enabled inbox for event", "url_inbox_id", inboxID, "phone_number_id", m.PhoneNumberID, "wa_message_id", m.ID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolving inbox: %w", err)
	}

	if exists, err := app.conversation.MessageExists(m.ID); err != nil {
		return fmt.Errorf("checking duplicate: %w", err)
	} else if exists {
		return nil
	}

	contactID, err := upsertWhatsAppContact(app, inbRec.ID, m, identities, cfg.WABAID)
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

	attachments, err := fetchWhatsAppAttachments(ctx, app, cfg, m)
	if err != nil {
		return fmt.Errorf("downloading whatsapp media: %w", err)
	}

	defer lockWhatsAppConversation(contactID, inbRec.ID)()

	content := textPreview(m)
	conversationID, conversationUUID, isNew, _, err := findOrCreatePhoneThread(app, inbRec, contactID, content, false /** forGuest **/)
	if err != nil {
		return err
	}
	// The "[image]"-style placeholder only stays when the media download failed.
	if m.Text == "" && m.Caption == "" && len(attachments) > 0 {
		content = ""
	}
	if _, err := app.conversation.RecordAppReply(cmodels.Message{
		Channel:          whatsappChannel.ChannelWhatsApp,
		ConversationID:   conversationID,
		ConversationUUID: conversationUUID,
		InboxID:          inbRec.ID,
		Content:          content,
		ContentType:      cmodels.ContentTypeText,
		SourceID:         null.StringFrom(m.ID),
		Attachments:      attachments,
	}, m.Timestamp); err != nil {
		return fmt.Errorf("recording whatsapp phone app reply: %w", err)
	}
	if isNew {
		app.conversation.TriggerConversationCreated(conversationUUID)
	}
	return nil
}
