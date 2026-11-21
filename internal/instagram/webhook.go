package instagram

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type EventKind string

const (
	EventMessage EventKind = "message"
	EventEcho    EventKind = "echo"
	EventSeen    EventKind = "seen"
)

const (
	MediaImage        = "image"
	MediaVideo        = "video"
	MediaAudio        = "audio"
	MediaFile         = "file"
	MediaStoryMention = "story_mention"
	MediaStoryReply   = "story_reply"
	MediaStoryShare   = "story_share"
	MediaPost         = "post"
	MediaReel         = "reel"
)

type ParsedMedia struct{ Kind, URL string }

type ParsedEvent struct {
	Kind        EventKind
	AccountID   string // entry.id: our professional account
	GuestID     string // guest's Instagram-scoped id: sender.id, or recipient.id for echoes
	MID         string // message id; for EventSeen the id of the newest message read
	Text        string
	Media       []ParsedMedia
	Unsupported bool
	Timestamp   time.Time // messaging.timestamp (milliseconds); zero if absent
}

type WebhookPayload struct {
	Object string  `json:"object"`
	Entry  []Entry `json:"entry"`
}

type Entry struct {
	ID        string      `json:"id"`
	Time      int64       `json:"time"`
	Messaging []Messaging `json:"messaging"`
}

type Party struct {
	ID string `json:"id"`
}

type Messaging struct {
	Sender    Party    `json:"sender"`
	Recipient Party    `json:"recipient"`
	Timestamp int64    `json:"timestamp"`
	Message   *Message `json:"message,omitempty"`
	Read      *Read    `json:"read,omitempty"`
}

type Message struct {
	MID           string       `json:"mid"`
	Text          string       `json:"text"`
	IsEcho        bool         `json:"is_echo"`
	IsDeleted     bool         `json:"is_deleted"`
	IsUnsupported bool         `json:"is_unsupported"`
	Attachments   []Attachment `json:"attachments"`
	ReplyTo       *ReplyTo     `json:"reply_to,omitempty"`
}

type Attachment struct {
	Type    string `json:"type"`
	Payload struct {
		URL string `json:"url"`
	} `json:"payload"`
}

type ReplyTo struct {
	Story *struct {
		URL string `json:"url"`
	} `json:"story,omitempty"`
}

type Read struct {
	MID string `json:"mid"`
}

// ErrNotInstagram means a webhook body names another Meta object, so it is not for this channel.
var ErrNotInstagram = errors.New("webhook is not for instagram")

// ParsePayload decodes a webhook body and rejects anything that is not an Instagram payload.
func ParsePayload(body []byte) (*WebhookPayload, error) {
	var p WebhookPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("decoding instagram webhook payload: %w", err)
	}
	if p.Object != "instagram" {
		return nil, fmt.Errorf("%w: object %q", ErrNotInstagram, p.Object)
	}
	return &p, nil
}

// Events flattens the payload into message, echo and seen events.
func (p *WebhookPayload) Events() []ParsedEvent {
	var out []ParsedEvent
	for _, e := range p.Entry {
		for _, m := range e.Messaging {
			var ts time.Time
			if m.Timestamp != 0 {
				ts = time.UnixMilli(m.Timestamp).UTC()
			}
			switch {
			case m.Read != nil:
				out = append(out, ParsedEvent{Kind: EventSeen, AccountID: e.ID, GuestID: m.Sender.ID, MID: m.Read.MID, Timestamp: ts})
			case m.Message != nil:
				msg := m.Message
				if msg.IsDeleted || msg.MID == "" {
					continue
				}
				ev := ParsedEvent{Kind: EventMessage, AccountID: e.ID, GuestID: m.Sender.ID, MID: msg.MID, Text: msg.Text, Timestamp: ts}
				if msg.IsEcho {
					ev.Kind = EventEcho
					ev.GuestID = m.Recipient.ID
				}
				ev.Media = parseMedia(msg)
				ev.Unsupported = msg.IsUnsupported || (ev.Text == "" && len(ev.Media) == 0)
				out = append(out, ev)
			}
		}
	}
	return out
}

func parseMedia(msg *Message) []ParsedMedia {
	hasIGPost := false
	for _, a := range msg.Attachments {
		if a.Type == "ig_post" {
			hasIGPost = true
		}
	}
	var media []ParsedMedia
	for _, a := range msg.Attachments {
		u := a.Payload.URL
		switch a.Type {
		case "image", "video", "audio", "file":
			media = append(media, ParsedMedia{Kind: a.Type, URL: u})
		case "story_mention":
			media = append(media, ParsedMedia{Kind: MediaStoryMention, URL: u})
		case "story", "ig_story":
			if u != "" {
				media = append(media, ParsedMedia{Kind: MediaStoryShare, URL: u})
			}
		case "ig_reel", "reel":
			media = append(media, ParsedMedia{Kind: MediaReel, URL: u})
		case "ig_post":
			media = append(media, ParsedMedia{Kind: MediaPost, URL: u})
		case "share":
			if !hasIGPost {
				media = append(media, ParsedMedia{Kind: MediaPost, URL: u})
			}
		}
	}
	if msg.ReplyTo != nil && msg.ReplyTo.Story != nil && msg.ReplyTo.Story.URL != "" {
		media = append(media, ParsedMedia{Kind: MediaStoryReply, URL: msg.ReplyTo.Story.URL})
	}
	return media
}

// VerifySignature validates Meta's full X-Hub-Signature-256 header value (e.g. "sha256=abc...") against the raw body.
func VerifySignature(body []byte, signatureHeader, appSecret string) bool {
	if appSecret == "" || signatureHeader == "" {
		return false
	}
	parts := strings.SplitN(signatureHeader, "=", 2)
	if len(parts) != 2 || parts[0] != "sha256" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(parts[1]))
}
