package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/automation"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/inbox"
	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	mmodels "github.com/abhinavxd/libredesk/internal/media/models"
	slaModels "github.com/abhinavxd/libredesk/internal/sla/models"
	"github.com/abhinavxd/libredesk/internal/template"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

// recordingSLA records the metrics marked as met.
type recordingSLA struct{ metrics []string }

func (*recordingSLA) ApplySLA(time.Time, int, int, int) (slaModels.SLAPolicy, error) {
	return slaModels.SLAPolicy{}, nil
}
func (*recordingSLA) CreateNextResponseSLAEvent(int, int, int, int) (time.Time, error) {
	return time.Time{}, nil
}
func (r *recordingSLA) SetLatestSLAEventMetAt(_ int, metric string) (time.Time, error) {
	r.metrics = append(r.metrics, metric)
	return time.Now(), nil
}
func (*recordingSLA) EvaluateConversationSLA(int) error { return nil }

func newInstagramConversationTest(t *testing.T) (*Manager, *sqlx.DB, models.Conversation) {
	t.Helper()
	db := testutil.NewDB(t, "instagram_conversation")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	lang := testutil.NewI18n(t)
	inboxes, err := inbox.New(&lo, db, lang, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	if err := user.CreateSystemUser(t.Context(), "", db); err != nil {
		t.Fatal(err)
	}
	engine, err := automation.New(automation.Opts{DB: db, Lo: &lo, I18n: lang})
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{
		db: db, lo: &lo, i18n: lang, inboxStore: inboxes, userStore: users,
		template: &template.Manager{}, mediaStore: whatsAppReplyMedia{},
		webhookStore: whatsAppReplyWebhook{}, wsHub: ws.NewHub(&lo, nil),
		slaStore: &recordingSLA{}, automation: engine,
	}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	engine.SetConversationStore(m)
	var contactID, inboxID int
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Ayse', 'Y') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (channel, name, "from") VALUES ('instagram', 'IG test', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var conv models.Conversation
	if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id, subject, last_inbound_at, waiting_since)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE category = 'open' LIMIT 1), 'DM', NOW(), NOW())
		RETURNING id, uuid, reference_number, inbox_id, contact_id`, contactID, inboxID); err != nil {
		t.Fatal(err)
	}
	return m, db, conv
}

func insertOutgoing(t *testing.T, db *sqlx.DB, conv models.Conversation, status string, private bool, source any, age string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO conversation_messages (type, status, conversation_id, content, text_content, sender_id, sender_type, private, content_type, source_id, meta, created_at)
		VALUES ('outgoing', $1, $2, 'x', 'x', (SELECT id FROM users WHERE email = 'System'), 'agent', $3, 'text', $4, '{}', NOW() - $5::interval)`,
		status, conv.ID, private, source, age); err != nil {
		t.Fatal(err)
	}
}

func TestRecordAppReplyCountsAsTeamReply(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	got, err := m.RecordAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "Yes, it is free", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.app.1"), Channel: "instagram"}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var row struct {
		Type, Status, Sender string
		App                  bool
	}
	if err := db.Get(&row, `SELECT m.type AS type, m.status AS status, u.email AS sender, (m.meta->>'instagram_app_reply')::bool AS app FROM conversation_messages m JOIN users u ON u.id = m.sender_id WHERE m.uuid = $1`, got.UUID); err != nil {
		t.Fatal(err)
	}
	var firstReply, waiting sql.NullTime
	if err := db.QueryRow(`SELECT first_reply_at, waiting_since FROM conversations WHERE id = $1`, conv.ID).Scan(&firstReply, &waiting); err != nil {
		t.Fatal(err)
	}
	sla := m.slaStore.(*recordingSLA)
	if row.Type != "outgoing" || row.Status != "sent" || row.Sender != "System" || !row.App || !firstReply.Valid || waiting.Valid || len(sla.metrics) != 1 || sla.metrics[0] != "next_response" {
		t.Fatalf("row=%+v first=%v waiting=%v sla=%v", row, firstReply, waiting, sla.metrics)
	}
}

func TestHasInFlightOutgoing(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	check := func(want bool, label string) {
		t.Helper()
		got, err := m.HasInFlightOutgoing(conv.ContactID, conv.InboxID)
		if err != nil || got != want {
			t.Fatalf("%s: got %v err %v, want %v", label, got, err, want)
		}
	}
	check(false, "empty")
	insertOutgoing(t, db, conv, "pending", false, "mid.x", "0 seconds")
	check(false, "has source id")
	insertOutgoing(t, db, conv, "pending", true, nil, "0 seconds")
	check(false, "private note")
	insertOutgoing(t, db, conv, "sent", false, nil, "3 minutes")
	check(false, "sent without source id, too old")
	insertOutgoing(t, db, conv, "pending", false, nil, "10 minutes")
	check(true, "old pending is still in flight")
}

func TestApplyInstagramSeenMarksEarlierMessages(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	insertOutgoing(t, db, conv, "sent", false, "s1", "3 minutes")
	insertOutgoing(t, db, conv, "sent", false, "s2", "2 minutes")
	insertOutgoing(t, db, conv, "sent", false, "s3", "1 minute")
	if err := m.ApplyInstagramSeen("s2", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyInstagramSeen("unknown", time.Time{}); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{"s1": "read", "s2": "read", "s3": ""} {
		var got string
		if err := db.Get(&got, `SELECT COALESCE(meta->>'provider_status', '') FROM conversation_messages WHERE source_id = $1`, src); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s: provider_status %q, want %q", src, got, want)
		}
	}
}

// newInstagramReplyTest is newInstagramConversationTest with the contact linked to IGSID1.
func newInstagramReplyTest(t *testing.T) (*Manager, *sqlx.DB, models.Conversation) {
	t.Helper()
	m, db, conv := newInstagramConversationTest(t)
	if _, err := db.Exec(`INSERT INTO contact_channel_identities (contact_id, channel, identifier) VALUES ($1, 'instagram', 'IGSID1')`, conv.ContactID); err != nil {
		t.Fatal(err)
	}
	return m, db, conv
}

func queueIG(m *Manager, conv models.Conversation, media []mmodels.Media, content string) (models.Message, error) {
	return m.QueueReply(media, conv.InboxID, 1, conv.ContactID, conv.UUID, content, nil, nil, nil, "", map[string]any{})
}

func TestQueueInstagramReply(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	msg, err := queueIG(m, conv, nil, "<p>Merhaba</p>")
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Instagram instagramChannel.SendMeta `json:"instagram"`
	}
	if err := json.Unmarshal(msg.Meta, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Instagram.RecipientID != "IGSID1" || msg.Status != models.MessageStatusPending || msg.Content != "Merhaba" {
		t.Fatalf("%+v %s %q", meta, msg.Status, msg.Content)
	}
	for _, tc := range []struct {
		name    string
		setup   string
		content string
		media   []mmodels.Media
		wantKey string
	}{
		{"window closed", `UPDATE conversations SET last_inbound_at = NOW() - INTERVAL '25 hours'`, "Hi", nil, "conversation.instagram.error.windowClosed"},
		{"two photos", "", "", []mmodels.Media{{Filename: "a.png", ContentType: "image/png", Size: 10}, {Filename: "b.png", ContentType: "image/png", Size: 10}}, "conversation.instagram.error.oneAttachment"},
		{"text with photo", "", "Hi", []mmodels.Media{{Filename: "a.png", ContentType: "image/png", Size: 10}}, "conversation.instagram.error.textWithImage"},
		{"blank", "", "<p> </p>", nil, "globals.messages.messageOrAttachmentRequired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != "" {
				db.MustExec(tc.setup)
				t.Cleanup(func() { db.MustExec(`UPDATE conversations SET last_inbound_at = NOW()`) })
			}
			_, err := queueIG(m, conv, tc.media, tc.content)
			if err == nil || err.Error() != m.i18n.T(tc.wantKey) {
				t.Fatalf("got %v", err)
			}
		})
	}
	t.Run("pdf names the file", func(t *testing.T) {
		_, err := queueIG(m, conv, []mmodels.Media{{Filename: "menu.pdf", ContentType: "application/pdf", Size: 10}}, "")
		if err == nil || !strings.Contains(err.Error(), "menu.pdf") || strings.Contains(err.Error(), "{") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("too large photo", func(t *testing.T) {
		_, err := queueIG(m, conv, []mmodels.Media{{Filename: "big.png", ContentType: "image/png", Size: instagramMaxImageBytes + 1}}, "")
		if err == nil || !strings.Contains(err.Error(), "8 MB") || !strings.Contains(err.Error(), "big.png") || strings.Contains(err.Error(), "{") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("one photo only", func(t *testing.T) {
		got, err := queueIG(m, conv, []mmodels.Media{{Filename: "a.png", ContentType: "image/png", Size: 10}}, "<p></p>")
		if err != nil || got.Content != "" {
			t.Fatalf("%v %q", err, got.Content)
		}
	})
}

func TestQueueInstagramReplyContactNotLinked(t *testing.T) {
	m, _, conv := newInstagramConversationTest(t)
	_, err := queueIG(m, conv, nil, "Hi")
	if err == nil || err.Error() != m.i18n.T("conversation.instagram.error.contactNotLinked") {
		t.Fatalf("got %v", err)
	}
}

func TestQueueInstagramReplySplitsLongText(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	text := strings.TrimSpace(strings.Repeat("Çok güzel bir villa, havuzu şık ve ığdır gibi. ", 47))
	if len(text) < 2400 || len(text) > 2700 {
		t.Fatalf("fixture is %d bytes", len(text))
	}
	if _, err := queueIG(m, conv, nil, "<p>"+text+"</p>"); err != nil {
		t.Fatal(err)
	}
	var parts []string
	if err := db.Select(&parts, `SELECT content FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing' ORDER BY id`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if len(parts) != 3 {
		t.Fatalf("got %d messages", len(parts))
	}
	for _, p := range parts {
		if len(p) > 1000 || !utf8.ValidString(p) || strings.TrimSpace(p) == "" {
			t.Fatalf("bad part (%d bytes)", len(p))
		}
	}
	if strings.Join(parts, " ") != text {
		t.Fatal("parts do not add up to the text")
	}
}

func TestSplitInstagramTextNoWhitespace(t *testing.T) {
	text := strings.Repeat("ş", 1200) // 2400 bytes, no break point
	parts := splitInstagramText(text, 1000)
	if strings.Join(parts, "") != text || len(parts) != 3 {
		t.Fatalf("got %d parts", len(parts))
	}
	for _, p := range parts {
		if len(p) > 1000 || !utf8.ValidString(p) {
			t.Fatalf("bad part (%d bytes)", len(p))
		}
	}
}

func TestRenderMessageInTemplateInstagram(t *testing.T) {
	m, _, _ := newInstagramConversationTest(t)
	if err := m.RenderMessageInTemplate("instagram", &models.Message{Content: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestMarkPendingForRetryClearsInstagramSourceID(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	insertOutgoing(t, db, conv, "failed", false, "mid.f", "1 minute")
	var uuid string
	if err := db.Get(&uuid, `SELECT uuid FROM conversation_messages WHERE source_id = 'mid.f'`); err != nil {
		t.Fatal(err)
	}
	if err := m.MarkMessageAsPending(uuid); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Status   string
		SourceID sql.NullString `db:"source_id"`
	}
	if err := db.Get(&row, `SELECT status, source_id FROM conversation_messages WHERE uuid = $1`, uuid); err != nil {
		t.Fatal(err)
	}
	if row.Status != "pending" || row.SourceID.Valid {
		t.Fatalf("%+v", row)
	}
}

type failingInstagramInbox struct{ inbox.Inbox }

func (failingInstagramInbox) Channel() string                   { return "instagram" }
func (failingInstagramInbox) Send(models.OutboundMessage) error { return errors.New("meta down") }

type failingInboxStore struct{ *inbox.Manager }

func (failingInboxStore) Get(int) (inbox.Inbox, error) { return failingInstagramInbox{}, nil }

type noAttachmentMedia struct{ mediaStore }

func (noAttachmentMedia) GetByModel(int, string) ([]mmodels.Media, error) { return nil, nil }

func TestSendOutgoingInstagramFailureIsRecorded(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	m.inboxStore = failingInboxStore{m.inboxStore.(*inbox.Manager)}
	m.mediaStore = noAttachmentMedia{m.mediaStore}
	msg, err := queueIG(m, conv, nil, "Hi")
	if err != nil {
		t.Fatal(err)
	}
	m.sendOutgoingMessage(msg)
	var row struct {
		Status string
		Reason sql.NullString
	}
	if err := db.Get(&row, `SELECT status, meta->>'provider_failure_reason' AS reason FROM conversation_messages WHERE uuid = $1`, msg.UUID); err != nil {
		t.Fatal(err)
	}
	if row.Status != "failed" || row.Reason.String != "meta down" {
		t.Fatalf("%+v", row)
	}
}

func TestSendInstagramCSAT(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	count := func() int {
		var n int
		if err := db.Get(&n, `SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing'`, conv.ID); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := m.sendInstagramCSAT(1, conv, "csat-uuid", "https://desk.example.com/csat/csat-uuid"); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Text string `db:"text_content"`
		CSAT string `db:"csat"`
	}
	if err := db.Get(&row, `SELECT text_content, meta->>'is_csat' AS csat FROM conversation_messages WHERE conversation_id = $1`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if count() != 1 || !strings.Contains(row.Text, "https://desk.example.com/csat/csat-uuid") || row.CSAT != "true" {
		t.Fatalf("%+v", row)
	}
	db.MustExec(`DELETE FROM conversation_messages WHERE conversation_id = $1`, conv.ID)
	db.MustExec(`UPDATE conversations SET last_inbound_at = NOW() - INTERVAL '25 hours'`)
	if err := m.sendInstagramCSAT(1, conv, "csat-uuid", "https://x/y"); err != nil || count() != 0 {
		t.Fatalf("closed window: err %v, %d messages", err, count())
	}
}

func TestInstagramSeenTarget(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	if _, err := db.Exec(`INSERT INTO conversation_messages (type, status, conversation_id, content, text_content, sender_id, sender_type, private, content_type, source_id, meta)
		VALUES ('incoming', 'received', $1, 'x', 'x', $2, 'contact', false, 'text', 'mid.in', '{}')`, conv.ID, conv.ContactID); err != nil {
		t.Fatal(err)
	}
	var agent int
	if err := db.Get(&agent, `SELECT id FROM users WHERE email = 'System'`); err != nil {
		t.Fatal(err)
	}
	inboxID, igsid, err := m.InstagramSeenTarget(conv.UUID, agent, "")
	if err != nil || inboxID != conv.InboxID || igsid != "IGSID1" {
		t.Fatalf("%d %q %v", inboxID, igsid, err)
	}
	if _, err := m.UpdateUserLastSeen(conv.UUID, agent, ""); err != nil {
		t.Fatal(err)
	}
	inboxID, igsid, err = m.InstagramSeenTarget(conv.UUID, agent, "")
	if err != nil || inboxID != 0 || igsid != "" {
		t.Fatalf("after seen: %d %q %v", inboxID, igsid, err)
	}
}

func TestSplitInstagramTextKeepsRunesWhole(t *testing.T) {
	for name, word := range map[string]string{
		"cyrillic":  "хорошо ",
		"cyrillic2": "Рим ",
		"french":    "très là ",
		"polish":    "mają się ",
		"nbsp":      "a\u00a0b\u00a0",
		"emoji":     "ok\U0001F605 ",
	} {
		for prefix := 0; prefix <= 12; prefix++ {
			text := strings.Repeat("x", prefix) + " " + strings.Repeat(word, 600)
			parts := splitInstagramText(text, 1000)
			for _, p := range parts {
				if !utf8.ValidString(p) || len(p) > 1000 || p == "" {
					t.Fatalf("%s/%d: bad part (%d bytes, valid=%v)", name, prefix, len(p), utf8.ValidString(p))
				}
			}
			squash := func(s string) string { return strings.Join(strings.FieldsFunc(s, unicode.IsSpace), "") }
			if squash(strings.Join(parts, " ")) != squash(text) {
				t.Fatalf("%s/%d: parts do not rejoin to the text", name, prefix)
			}
		}
	}
}

func TestQueueInstagramReplyIsAllOrNothing(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	db.MustExec(`CREATE FUNCTION ig_fail_part() RETURNS trigger AS $$ BEGIN IF NEW.content LIKE 'FAILME%' THEN RAISE EXCEPTION 'forced'; END IF; RETURN NEW; END $$ LANGUAGE plpgsql`)
	db.MustExec(`CREATE TRIGGER ig_fail_part BEFORE INSERT ON conversation_messages FOR EACH ROW EXECUTE FUNCTION ig_fail_part()`)
	text := strings.Repeat("a", 990) + " FAILME" + strings.Repeat("b", 1100)
	if _, err := queueIG(m, conv, nil, text); err == nil {
		t.Fatal("expected an error")
	}
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing'`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d rows queued", n)
	}
}

func TestRecordAppReplyKeepsTheEventTime(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	sentAt := time.Now().Add(-30 * time.Minute).Truncate(time.Second)
	got, err := m.RecordAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "Late", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.app.late"), Channel: "instagram"}, sentAt)
	if err != nil {
		t.Fatal(err)
	}
	var created time.Time
	if err := db.Get(&created, `SELECT created_at FROM conversation_messages WHERE uuid = $1`, got.UUID); err != nil {
		t.Fatal(err)
	}
	if !created.Equal(sentAt) {
		t.Fatalf("created_at = %v, want %v", created, sentAt)
	}
	// The live update and the conversation list use the event time too.
	var lastAt time.Time
	if err := db.Get(&lastAt, `SELECT last_message_at FROM conversations WHERE id = $1`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if !lastAt.Equal(sentAt) {
		t.Fatalf("last_message_at = %v, want %v", lastAt, sentAt)
	}
}

// countingFailingInbox fails every send and counts them.
type countingFailingInbox struct {
	inbox.Inbox
	sends *int
}

func (countingFailingInbox) Channel() string { return "instagram" }
func (c countingFailingInbox) Send(models.OutboundMessage) error {
	*c.sends++
	return errors.New("meta down")
}

type countingInboxStore struct {
	*inbox.Manager
	sends *int
}

func (s countingInboxStore) Get(int) (inbox.Inbox, error) {
	return countingFailingInbox{sends: s.sends}, nil
}

func longInstagramText() string {
	return strings.TrimSpace(strings.Repeat("Çok güzel bir villa, havuzu şık ve ığdır gibi. ", 47))
}

func TestInstagramLaterPartsFailWhenAnEarlierPartFails(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	sends := 0
	m.inboxStore = countingInboxStore{m.inboxStore.(*inbox.Manager), &sends}
	m.mediaStore = noAttachmentMedia{m.mediaStore}
	if _, err := queueIG(m, conv, nil, "<p>"+longInstagramText()+"</p>"); err != nil {
		t.Fatal(err)
	}
	// The sender picks the oldest pending message of a conversation, one at a time.
	for range 5 {
		var pending []models.Message
		if err := m.q.GetOutgoingPendingMessages.Select(&pending, pq.Array([]int{})); err != nil {
			t.Fatal(err)
		}
		if len(pending) == 0 {
			break
		}
		m.sendOutgoingMessage(pending[0])
	}
	var statuses []string
	if err := db.Select(&statuses, `SELECT status FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing' ORDER BY id`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if strings.Join(statuses, ",") != "failed,failed,failed" || sends != 1 {
		t.Fatalf("statuses = %v, sends = %d", statuses, sends)
	}
}

func TestInstagramCitationsOnlyOnTheFirstPart(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t)
	if _, err := m.QueueReply(nil, conv.InboxID, 1, conv.ContactID, conv.UUID, "<p>"+longInstagramText()+"</p>", nil, nil, nil, "", map[string]any{"ai_article_ids": []int{7}}); err != nil {
		t.Fatal(err)
	}
	var withCitations []bool
	if err := db.Select(&withCitations, `SELECT meta ? 'ai_article_ids' FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing' ORDER BY id`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if len(withCitations) != 3 || !withCitations[0] || withCitations[1] || withCitations[2] {
		t.Fatalf("ai_article_ids on parts = %v", withCitations)
	}
}

func TestSplitInstagramTextKeepsCharactersWhole(t *testing.T) {
	family := "\U0001F469\u200d\U0001F469\u200d\U0001F467"
	accented := "e\u0301"
	scotland := "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F"
	for name, unit := range map[string]string{"family emoji": family, "skin tone": "\U0001F44D\U0001F3FD", "decomposed accent": accented, "flag": "\U0001F1F9\U0001F1F7", "two flags": "\U0001F1F9\U0001F1F7\U0001F1E9\U0001F1EA", "tag flag": scotland} {
		for pad := 0; pad < len(unit)+2; pad++ {
			// The unit straddles the 1000 byte cut for some pad.
			text := strings.Repeat("a", 1000-pad) + unit + strings.Repeat("b", 50)
			parts := splitInstagramText(text, 1000)
			if strings.Join(parts, "") != text {
				t.Fatalf("%s/%d: parts do not rejoin", name, pad)
			}
			for _, p := range parts {
				if strings.HasPrefix(p, "\u200d") || strings.HasPrefix(p, "\u0301") || strings.HasPrefix(p, "\U0001F3FD") {
					t.Fatalf("%s/%d: a part starts in the middle of a character: %q", name, pad, p[:8])
				}
				if first, _ := utf8.DecodeRuneInString(p); first >= 0xE0020 && first <= 0xE007F {
					t.Fatalf("%s/%d: a part starts with a tag character", name, pad)
				}
				if trailingRegionalIndicators(p)%2 == 1 {
					t.Fatalf("%s/%d: a part ends in the middle of a flag", name, pad)
				}
				if strings.HasSuffix(p, "\u200d") {
					t.Fatalf("%s/%d: a part ends in the middle of a character", name, pad)
				}
			}
		}
	}
}

// A phone reply stored late, after a newer guest message, keeps its place in the thread but neither moves the list back nor answers that newer message.
func TestLateInstagramAppReplyDoesNotAnswerANewerGuestMessage(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	guestAt := time.Now().Add(-1 * time.Minute).Truncate(time.Second)
	db.MustExec(`INSERT INTO conversation_messages (type, status, conversation_id, content, text_content, sender_id, sender_type, private, content_type, source_id, meta, created_at)
		VALUES ('incoming', 'received', $1, 'Merhaba', 'Merhaba', $2, 'contact', false, 'text', 'mid.guest.new', '{}', $3)`, conv.ID, conv.ContactID, guestAt)
	db.MustExec(`UPDATE conversations SET last_message_at = $2, last_inbound_at = $2, waiting_since = $2, last_message = 'Merhaba', last_message_sender = 'contact' WHERE id = $1`, conv.ID, guestAt)
	sentAt := guestAt.Add(-30 * time.Minute)
	got, err := m.RecordAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "Late", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.app.late2"), Channel: "instagram"}, sentAt)
	if err != nil {
		t.Fatal(err)
	}
	var created, lastAt time.Time
	var waiting sql.NullTime
	if err := db.QueryRow(`SELECT m.created_at, c.last_message_at, c.waiting_since FROM conversation_messages m JOIN conversations c ON c.id = m.conversation_id WHERE m.uuid = $1`, got.UUID).Scan(&created, &lastAt, &waiting); err != nil {
		t.Fatal(err)
	}
	if !created.Equal(sentAt) {
		t.Fatalf("created_at = %v, want the event time %v", created, sentAt)
	}
	var lastMessage, lastSender string
	if err := db.QueryRow(`SELECT last_message, last_message_sender FROM conversations WHERE id = $1`, conv.ID).Scan(&lastMessage, &lastSender); err != nil {
		t.Fatal(err)
	}
	if lastMessage != "Merhaba" || lastSender != "contact" || !lastAt.Equal(guestAt) {
		t.Fatalf("the late reply became the last message: %q by %q at %v", lastMessage, lastSender, lastAt)
	}
	if !waiting.Valid || len(m.slaStore.(*recordingSLA).metrics) != 0 {
		t.Fatalf("the late reply answered the newer guest message: waiting=%v sla=%v", waiting, m.slaStore.(*recordingSLA).metrics)
	}
}

// A guest message stored late by a queue retry has a recent insert time but an old event time: a phone answer after that event still answers it.
func TestInstagramAppReplyAnswersALateStoredGuestMessage(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	eventAt := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	// Inserted just now (a retry), but sent 10 minutes ago.
	db.MustExec(`INSERT INTO conversation_messages (type, status, conversation_id, content, text_content, sender_id, sender_type, private, content_type, source_id, meta)
		VALUES ('incoming', 'received', $1, 'Merhaba', 'Merhaba', $2, 'contact', false, 'text', 'mid.guest.retry', '{}')`, conv.ID, conv.ContactID)
	db.MustExec(`UPDATE conversations SET last_inbound_at = $2, waiting_since = $2 WHERE id = $1`, conv.ID, eventAt)
	if _, err := m.RecordAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "Yes", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.app.ans"), Channel: "instagram"}, eventAt.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var waiting sql.NullTime
	if err := db.Get(&waiting, `SELECT waiting_since FROM conversations WHERE id = $1`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if waiting.Valid || len(m.slaStore.(*recordingSLA).metrics) != 1 {
		t.Fatalf("the phone answer did not count: waiting=%v sla=%v", waiting, m.slaStore.(*recordingSLA).metrics)
	}
}

// A guest message stored while a phone reply is being recorded must stay the last message.
func TestInstagramAppReplyCannotOverwriteAGuestMessageStoredMeanwhile(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	oldAt := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	db.MustExec(`UPDATE conversations SET last_message_at = $2, last_inbound_at = $2, last_message = 'Eski', last_message_sender = 'contact' WHERE id = $1`, conv.ID, oldAt)
	guestDone := make(chan struct{})
	hook := func() {
		go func() {
			defer close(guestDone)
			guest := models.Message{Channel: "instagram", ConversationID: conv.ID, ConversationUUID: conv.UUID, SenderID: conv.ContactID, SenderType: models.SenderTypeContact,
				Type: models.MessageIncoming, Status: models.MessageStatusReceived, InboxID: conv.InboxID, Content: "Yeni", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.guest.meanwhile")}
			if err := m.InsertMessage(&guest); err != nil {
				t.Error(err)
			}
		}()
		// The guest insert has had time to run: with the row locked it waits, without a lock it is done.
		time.Sleep(300 * time.Millisecond)
	}
	appReplyAfterRead.Store(&hook)
	t.Cleanup(func() { appReplyAfterRead.Store(nil) })
	_, replyErr := m.RecordAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "Phone", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.app.meanwhile"), Channel: "instagram"}, time.Now().Add(-time.Minute))
	// The guest goroutine must be finished before any failure ends the test.
	if replyErr != nil {
		<-guestDone
		t.Fatal(replyErr)
	}
	<-guestDone
	var last, sender string
	if err := db.QueryRow(`SELECT last_message, last_message_sender FROM conversations WHERE id = $1`, conv.ID).Scan(&last, &sender); err != nil {
		t.Fatal(err)
	}
	if last != "Yeni" || sender != "contact" {
		t.Fatalf("last message = %q by %q, want the guest message", last, sender)
	}
}

func TestNewMessageBroadcastFlagsPhoneAppReplies(t *testing.T) {
	conv := &models.ConversationListItem{}
	for _, key := range []string{InstagramAppReplyMetaKey, WhatsAppAppReplyMetaKey} {
		app := &models.Message{Meta: json.RawMessage(`{"` + key + `":true}`)}
		if got := newMessageBroadcastData(app, conv, "x"); got["phone_app_reply"] != true {
			t.Fatalf("%s: an app reply is not flagged: %v", key, got)
		}
	}
	normal := &models.Message{Meta: json.RawMessage(`{"echo_id":"e1"}`)}
	got := newMessageBroadcastData(normal, conv, "x")
	if _, ok := got["phone_app_reply"]; ok || got["echo_id"] != "e1" {
		t.Fatalf("a normal message must not carry the flag: %v", got)
	}
}

func TestUnreadCountIgnoresPhoneAppReplies(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	m.settingsStore = stubSettingsStore{}
	var agent int
	if err := db.Get(&agent, `SELECT id FROM users WHERE email = 'System'`); err != nil {
		t.Fatal(err)
	}
	unread := func() int {
		items, err := m.GetConversations(agent, 0, []int{}, []string{models.AllConversations}, "", "", "", 1, 10)
		if err != nil || len(items) != 1 {
			t.Fatalf("items=%d err=%v", len(items), err)
		}
		return items[0].UnreadMessageCount
	}
	for _, channel := range []string{"instagram", "whatsapp"} {
		if _, err := m.RecordAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "From the phone", ContentType: models.ContentTypeText, SourceID: null.StringFrom(channel + ".app.unread"), Channel: channel}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if n := unread(); n != 0 {
		t.Fatalf("a phone reply counted as unread: %d", n)
	}
	db.MustExec(`INSERT INTO conversation_messages (type, status, conversation_id, content, text_content, sender_id, sender_type, private, content_type, source_id, meta)
		VALUES ('incoming', 'received', $1, 'Merhaba', 'Merhaba', $2, 'contact', false, 'text', 'mid.guest.unread', '{}')`, conv.ID, conv.ContactID)
	if n := unread(); n != 1 {
		t.Fatalf("unread = %d, want the guest message only", n)
	}
}
