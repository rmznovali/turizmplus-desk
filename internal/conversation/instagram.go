package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
)

// InstagramAppReplyMetaKey marks an outgoing message that staff sent from the Instagram phone app.
const InstagramAppReplyMetaKey = "instagram_app_reply"

// RecordInstagramAppReply stores a reply sent from the Instagram phone app as a sent team reply. It never enters the send queue.
func (m *Manager) RecordInstagramAppReply(msg models.Message) (models.Message, error) {
	systemUser, err := m.userStore.GetSystemUser()
	if err != nil {
		return models.Message{}, err
	}
	msg.Type = models.MessageOutgoing
	msg.SenderType = models.SenderTypeAgent
	msg.SenderID = systemUser.ID
	msg.Status = models.MessageStatusSent
	msg.Meta = json.RawMessage(`{"` + InstagramAppReplyMetaKey + `":true}`)

	if err := m.uploadMessageAttachments(&msg); err != nil {
		return models.Message{}, err
	}
	if err := m.InsertMessage(&msg); err != nil {
		return models.Message{}, err
	}
	m.recordAgentReply(msg)
	return msg, nil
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
		"provider_status":            WhatsAppStatusRead,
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
