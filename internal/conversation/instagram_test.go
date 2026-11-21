package conversation

import (
	"database/sql"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/automation"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/inbox"
	slaModels "github.com/abhinavxd/libredesk/internal/sla/models"
	"github.com/abhinavxd/libredesk/internal/template"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/jmoiron/sqlx"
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

func TestRecordInstagramAppReplyCountsAsTeamReply(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t)
	got, err := m.RecordInstagramAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "Yes, it is free", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.app.1"), Channel: "instagram"})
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
