package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	"github.com/jmoiron/sqlx"
)

func newWhatsAppEchoApp(t *testing.T) (*App, *sqlx.DB, int) {
	t.Helper()
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	var inboxID int
	if err := db.Get(&inboxID, `INSERT INTO inboxes (channel, name, "from", config)
		VALUES ('whatsapp', 'WA', '', '{"phone_number_id":"PN1","waba_id":"WABA1"}') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	return app, db, inboxID
}

// deliverWhatsApp sends one webhook delivery. message is the JSON of one entry of messages or message_echoes.
func deliverWhatsApp(t *testing.T, app *App, inboxID int, field, list, message string) {
	t.Helper()
	payload, err := whatsapp.ParsePayload(fmt.Appendf(nil, `{"object":"whatsapp_business_account","entry":[{"id":"WABA1","changes":[{"field":%q,
		"value":{"messaging_product":"whatsapp","metadata":{"display_phone_number":"905550000000","phone_number_id":"PN1"},%q:[%s]}}]}]}`, field, list, message))
	if err != nil {
		t.Fatal(err)
	}
	if err := processWhatsAppPayload(t.Context(), app, inboxID, payload); err != nil {
		t.Fatal(err)
	}
}

func waGuest(t *testing.T, app *App, inboxID int, from, id, text string) {
	t.Helper()
	deliverWhatsApp(t, app, inboxID, "messages", "messages", fmt.Sprintf(`{%s,"id":%q,"timestamp":"%d","type":"text","text":{"body":%q}}`, from, id, time.Now().Unix()-60, text))
}

func waEcho(t *testing.T, app *App, inboxID int, to, id, content string) {
	t.Helper()
	deliverWhatsApp(t, app, inboxID, "smb_message_echoes", "message_echoes", fmt.Sprintf(`{"from":"905550000000",%s,"id":%q,"timestamp":"%d",%s}`, to, id, time.Now().Unix(), content))
}

func TestWhatsAppEchoFromPhoneIsTeamReply(t *testing.T) {
	app, db, inboxID := newWhatsAppEchoApp(t)
	waGuest(t, app, inboxID, `"from":"905321112233"`, "wamid.guest", "Merhaba")
	var before time.Time
	if err := db.Get(&before, `SELECT last_inbound_at FROM conversations`); err != nil {
		t.Fatal(err)
	}
	// Meta may deliver the same event twice.
	for range 2 {
		waEcho(t, app, inboxID, `"to":"905321112233"`, "wamid.phone", `"type":"text","text":{"body":"Evet müsait"}`)
	}
	var row struct {
		Content, Status, Sender string
		App                     bool
	}
	if err := db.Get(&row, `SELECT m.content, m.status, u.email AS sender, COALESCE((m.meta->>'whatsapp_app_reply')::boolean, false) AS app
		FROM conversation_messages m JOIN users u ON u.id = m.sender_id WHERE m.type = 'outgoing'`); err != nil {
		t.Fatal(err)
	}
	var conv struct {
		First   sql.NullTime `db:"first_reply_at"`
		Waiting sql.NullTime `db:"waiting_since"`
		Inbound time.Time    `db:"last_inbound_at"`
	}
	if err := db.Get(&conv, `SELECT first_reply_at, waiting_since, last_inbound_at FROM conversations`); err != nil {
		t.Fatal(err)
	}
	if row.Content != "Evet müsait" || row.Status != "sent" || row.Sender != "System" || !row.App || !conv.First.Valid || conv.Waiting.Valid {
		t.Fatalf("row=%+v conv=%+v", row, conv)
	}
	if !conv.Inbound.Equal(before) {
		t.Fatal("a phone reply must not move the 24-hour reply window")
	}
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE type = 'outgoing'`); n != 1 {
		t.Fatalf("outgoing rows = %d, want 1", n)
	}
}

// Staff can write first from the phone, also to a guest who hides their number. The guest's answer joins that thread and runs the new-conversation rules once.
func TestWhatsAppEchoStartsAThread(t *testing.T) {
	app, db, inboxID := newWhatsAppEchoApp(t)
	var botID int
	if err := db.Get(&botID, `INSERT INTO users (type, first_name, last_name, email, enabled) VALUES ('ai_assistant', 'Bot', '', 'bot@example.test', true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO automation_rules (name, type, events, rules) VALUES ('wa ai', 'new_conversation', '{}', $1)`,
		fmt.Sprintf(`[{"group_operator":"OR","groups":[{"logical_op":"OR","rules":[{"field":"inbox","field_type":"conversation","operator":"equals","value":"%d"}]}],"actions":[{"type":"assign_user","value":["%d"]}]}]`, inboxID, botID))
	app.automation.ReloadRules()

	waEcho(t, app, inboxID, `"to_user_id":"TR.100"`, "wamid.phone", `"type":"text","text":{"body":"Villanız hazır"}`)
	waGuest(t, app, inboxID, `"from_user_id":"TR.100"`, "wamid.guest", "Teşekkürler")

	if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE type = 'outgoing'`); n != 1 {
		t.Fatalf("outgoing rows = %d, want 1", n)
	}
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversations`); n != 1 {
		t.Fatalf("conversations = %d, want 1", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for igCount(t, db, `SELECT COUNT(*) FROM conversations WHERE assigned_user_id = $1`, botID) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the guest's first message did not run the new-conversation rules")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := igWebhookOf(app).count(wmodels.EventConversationCreated); n != 1 {
		t.Fatalf("conversation.created fired %d times, want 1", n)
	}

	// The next guest message is an ordinary one.
	db.MustExec(`UPDATE conversations SET assigned_user_id = NULL`)
	waGuest(t, app, inboxID, `"from_user_id":"TR.100"`, "wamid.guest2", "Saat kaçta?")
	time.Sleep(300 * time.Millisecond)
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversations WHERE assigned_user_id IS NOT NULL`); n != 0 {
		t.Fatal("the new-conversation rules ran twice")
	}
}

func TestWhatsAppEchoStoresPhoto(t *testing.T) {
	app, db, inboxID := newWhatsAppEchoApp(t)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/photo" {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("photo"))
			return
		}
		fmt.Fprintf(w, `{"url":"%s/photo","mime_type":"image/jpeg","file_size":5,"id":"MEDIA1"}`, server.URL)
	}))
	t.Cleanup(server.Close)
	app.whatsappClient = whatsapp.New(app.lo)
	app.whatsappClient.SetBaseURL(server.URL)

	waEcho(t, app, inboxID, `"to":"905321112233"`, "wamid.photo", `"type":"image","image":{"id":"MEDIA1","mime_type":"image/jpeg","caption":"Havuz"}`)
	if n := igCount(t, db, `SELECT COUNT(*) FROM media m JOIN conversation_messages cm ON cm.id = m.model_id AND m.model_type = 'messages' WHERE cm.type = 'outgoing' AND cm.content = 'Havuz'`); n != 1 {
		t.Fatalf("stored photos = %d, want 1", n)
	}
}

func TestWhatsAppEchoSkipsNonMessages(t *testing.T) {
	app, db, inboxID := newWhatsAppEchoApp(t)
	for _, typ := range []string{"reaction", "edit", "revoke"} {
		waEcho(t, app, inboxID, `"to":"905321112233"`, "wamid."+typ, fmt.Sprintf(`"type":%q`, typ))
	}
	waEcho(t, app, inboxID, `"to":""`, "wamid.nobody", `"type":"text","text":{"body":"x"}`)
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages`); n != 0 {
		t.Fatalf("messages = %d, want 0", n)
	}
}

func TestWhatsAppEchoToBlockedGuestIsIgnored(t *testing.T) {
	app, db, inboxID := newWhatsAppEchoApp(t)
	waGuest(t, app, inboxID, `"from":"905321112233"`, "wamid.guest", "Merhaba")
	db.MustExec(`UPDATE users SET enabled = false WHERE type = 'contact'`)
	waEcho(t, app, inboxID, `"to":"905321112233"`, "wamid.phone", `"type":"text","text":{"body":"x"}`)
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE type = 'outgoing'`); n != 0 {
		t.Fatalf("outgoing rows = %d, want 0", n)
	}
}
