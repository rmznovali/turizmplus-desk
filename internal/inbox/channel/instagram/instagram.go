// Package instagram implements an Instagram direct message inbox.
package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/zerodha/logf"
)

const ChannelInstagram = "instagram"

const MetaCallTimeout = 30 * time.Second

const (
	sendMaxAttempts  = 3
	sendRetryBackoff = 2 * time.Second
)

// Config is the per-inbox Instagram configuration from the inbox config JSONB, with the token already decrypted.
type Config struct {
	InstagramID    string    `json:"instagram_id"`
	Username       string    `json:"username"`
	AccessToken    string    `json:"access_token"`
	TokenExpiresAt time.Time `json:"token_expires_at"`
}

func (c Config) Account() instagram.Account {
	return instagram.Account{InstagramID: c.InstagramID, AccessToken: c.AccessToken}
}

// SendMeta is the per-message metadata, stored under message.meta["instagram"].
type SendMeta struct {
	RecipientID string `json:"recipient_id"`
}

// SourceIDUpdater persists the Meta message ID for status correlation.
type SourceIDUpdater interface {
	UpdateMessageSourceID(messageUUID, sourceID string) error
}

type Instagram struct {
	id            int
	name          string
	config        Config
	client        *instagram.Client
	lo            *logf.Logger
	messageStore  inbox.MessageStore
	sourceUpdater SourceIDUpdater
	retryBackoff  time.Duration
}

type Opts struct {
	ID            int
	Name          string
	Config        Config
	Client        *instagram.Client
	Lo            *logf.Logger
	SourceUpdater SourceIDUpdater
}

func New(store inbox.MessageStore, opts Opts) (*Instagram, error) {
	if opts.Client == nil {
		return nil, fmt.Errorf("instagram client is required")
	}
	if opts.Lo == nil {
		return nil, fmt.Errorf("logger is required")
	}
	if opts.Config.InstagramID == "" || opts.Config.AccessToken == "" {
		return nil, fmt.Errorf("instagram_id and access_token are required")
	}
	return &Instagram{
		id:            opts.ID,
		name:          opts.Name,
		config:        opts.Config,
		client:        opts.Client,
		lo:            opts.Lo,
		messageStore:  store,
		sourceUpdater: opts.SourceUpdater,
		retryBackoff:  sendRetryBackoff,
	}, nil
}

func (i *Instagram) Identifier() int          { return i.id }
func (i *Instagram) Config() Config           { return i.config }
func (i *Instagram) Channel() string          { return ChannelInstagram }
func (i *Instagram) Name() string             { return i.name }
func (i *Instagram) FromAddress() string      { return "" }
func (i *Instagram) ReplyToAddress() string   { return "" }
func (i *Instagram) FromNameTemplate() string { return "" }
func (i *Instagram) Close() error             { return nil }

// Receive is a no-op. Inbound messages arrive via the webhook handler.
func (i *Instagram) Receive(ctx context.Context) error { return nil }

// Send sends one message as given. It retries a 429 or 5xx only, since a send carries no idempotency key and Meta may already have accepted it.
func (i *Instagram) Send(message models.OutboundMessage) error {
	var err error
	for attempt := 1; ; attempt++ {
		err = i.send(message)
		if err == nil || attempt >= sendMaxAttempts || !metaRefusedSend(err) {
			return err
		}
		i.lo.Warn("meta refused the instagram send, retrying", "message_uuid", message.UUID, "attempt", attempt, "error", err)
		time.Sleep(i.retryBackoff * time.Duration(attempt))
	}
}

func metaRefusedSend(err error) bool {
	var ae *instagram.APIError
	if !errors.As(err, &ae) {
		return false
	}
	return ae.StatusCode == http.StatusTooManyRequests || ae.StatusCode >= http.StatusInternalServerError
}

func (i *Instagram) send(message models.OutboundMessage) error {
	meta, err := parseSendMeta(message.Meta)
	if err != nil {
		return fmt.Errorf("parsing instagram send meta: %w", err)
	}
	if meta.RecipientID == "" {
		return fmt.Errorf("missing recipient id on outbound message")
	}

	ctx, cancel := context.WithTimeout(context.Background(), MetaCallTimeout)
	defer cancel()

	acc := i.config.Account()
	var sourceID string
	switch {
	case len(message.Attachments) > 0:
		sourceID, err = i.client.SendImage(ctx, acc, meta.RecipientID, message.Attachments[0].URL)
	case strings.TrimSpace(textBody(message)) != "":
		sourceID, err = i.client.SendText(ctx, acc, meta.RecipientID, textBody(message))
	default:
		return fmt.Errorf("outbound message has no content")
	}

	if sourceID != "" && i.sourceUpdater != nil {
		if upErr := i.sourceUpdater.UpdateMessageSourceID(message.UUID, sourceID); upErr != nil {
			i.lo.Error("failed to persist instagram source id", "message_uuid", message.UUID, "source_id", sourceID, "error", upErr)
		}
	}
	return err
}

func parseSendMeta(raw json.RawMessage) (SendMeta, error) {
	var meta SendMeta
	if len(raw) == 0 {
		return meta, nil
	}
	var envelope struct {
		Instagram json.RawMessage `json:"instagram"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return meta, err
	}
	if len(envelope.Instagram) == 0 {
		return meta, nil
	}
	if err := json.Unmarshal(envelope.Instagram, &meta); err != nil {
		return meta, fmt.Errorf("decoding instagram meta envelope: %w", err)
	}
	return meta, nil
}

// boldTag is dropped before conversion because HTML2Text turns "</b>" into a full stop.
var boldTag = regexp.MustCompile(`(?i)</?(b|strong)\b[^>]*>`)

func textBody(m models.OutboundMessage) string {
	if m.ContentType == models.ContentTypeHTML && m.Content != "" {
		return stringutil.HTML2Text(boldTag.ReplaceAllString(m.Content, ""))
	}
	if m.TextContent != "" {
		return m.TextContent
	}
	return m.Content
}
