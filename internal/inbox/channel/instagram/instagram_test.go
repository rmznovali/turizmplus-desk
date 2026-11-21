package instagram

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/zerodha/logf"
)

type updater struct{ uuid, sourceID string }

func (u *updater) UpdateMessageSourceID(messageUUID, sourceID string) error {
	u.uuid, u.sourceID = messageUUID, sourceID
	return nil
}

func testLogger() *logf.Logger {
	l := logf.New(logf.Opts{Level: logf.FatalLevel})
	return &l
}

func newAdapter(t *testing.T, h http.HandlerFunc, up SourceIDUpdater) *Instagram {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := instagram.New(testLogger())
	c.SetBaseURL(srv.URL)
	inb, err := New(nil, Opts{
		ID: 1, Name: "ig", Client: c, Lo: testLogger(), SourceUpdater: up,
		Config: Config{InstagramID: "17841", AccessToken: "TOK"},
	})
	if err != nil {
		t.Fatal(err)
	}
	inb.retryBackoff = 0
	return inb
}

func TestNewValidates(t *testing.T) {
	c := instagram.New(testLogger())
	ok := Config{InstagramID: "1", AccessToken: "T"}
	cases := map[string]Opts{
		"client": {Config: ok, Lo: testLogger()},
		"logger": {Config: ok, Client: c},
		"id":     {Config: Config{AccessToken: "T"}, Client: c, Lo: testLogger()},
		"token":  {Config: Config{InstagramID: "1"}, Client: c, Lo: testLogger()},
	}
	for name, o := range cases {
		if _, err := New(nil, o); err == nil {
			t.Errorf("missing %s: expected error", name)
		}
	}
}

func TestSendText(t *testing.T) {
	var got map[string]any
	up := &updater{}
	inb := newAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"recipient_id":"IGSID1","message_id":"mid.out.1"}`))
	}, up)
	err := inb.Send(models.OutboundMessage{
		UUID: "uuid-1", Content: "<p>Hello <b>there</b></p>", ContentType: "html",
		Meta: json.RawMessage(`{"instagram":{"recipient_id":"IGSID1"}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := got["message"].(map[string]any)
	if msg["text"] != "Hello there" {
		t.Fatalf("text = %v", msg["text"])
	}
	if up.uuid != "uuid-1" || up.sourceID != "mid.out.1" {
		t.Fatalf("updater got %q %q", up.uuid, up.sourceID)
	}
}

func TestSendImage(t *testing.T) {
	var got map[string]any
	inb := newAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"message_id":"mid.out.2"}`))
	}, nil)
	err := inb.Send(models.OutboundMessage{
		UUID: "u", Meta: json.RawMessage(`{"instagram":{"recipient_id":"IGSID1"}}`),
		Attachments: []attachment.Attachment{{URL: "https://desk.example.com/uploads/a.png?sig=x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := got["message"].(map[string]any)
	att, _ := msg["attachment"].(map[string]any)
	payload, _ := att["payload"].(map[string]any)
	if payload["url"] != "https://desk.example.com/uploads/a.png?sig=x" {
		t.Fatalf("payload = %v", payload)
	}
}

func TestSendRetriesOnlyOnThrottleOrServerError(t *testing.T) {
	var calls atomic.Int32
	statuses := []int{500, 500, 200}
	inb := newAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		s := statuses[calls.Add(1)-1]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s)
		if s == 200 {
			w.Write([]byte(`{"message_id":"m"}`))
			return
		}
		w.Write([]byte(`{"error":{"message":"boom"}}`))
	}, nil)
	msg := models.OutboundMessage{UUID: "u", TextContent: "hi", Meta: json.RawMessage(`{"instagram":{"recipient_id":"I"}}`)}
	if err := inb.Send(msg); err != nil || calls.Load() != 3 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}

	calls.Store(0)
	statuses = []int{400}
	inb = newAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write([]byte(`{"error":{"message":"bad"}}`))
	}, nil)
	if err := inb.Send(msg); err == nil || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestSendRequiresRecipient(t *testing.T) {
	var calls atomic.Int32
	inb := newAdapter(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }, nil)
	err := inb.Send(models.OutboundMessage{UUID: "u", TextContent: "hi", Meta: json.RawMessage(`{}`)})
	if err == nil || calls.Load() != 0 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}
