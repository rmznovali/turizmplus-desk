package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/streamqueue"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/jmoiron/sqlx"
)

const igAccount = "17841400000000001"

func igMessageRow(t *testing.T, db *sqlx.DB, mid string) (id int, content string, meta sql.NullString) {
	t.Helper()
	if err := db.QueryRow(`SELECT id, content, meta::text FROM conversation_messages WHERE source_id = $1`, mid).Scan(&id, &content, &meta); err != nil {
		t.Fatalf("message %s: %v", mid, err)
	}
	return
}

func igCount(t *testing.T, db *sqlx.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Get(&n, query, args...); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestInstagramTextMessageCreatesContactAndConversation(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	inboxID := seedIngestInstagramInbox(t, db, igAccount, true)
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.1", "IGSID1", "Merhaba")); err != nil {
		t.Fatal(err)
	}
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.2", "IGSID1", "Müsait mi?")); err != nil {
		t.Fatal(err)
	}
	var first, last string
	if err := db.QueryRow(`SELECT u.first_name, u.last_name FROM users u JOIN contact_channel_identities i ON i.contact_id = u.id WHERE i.channel = 'instagram' AND i.identifier = 'IGSID1'`).Scan(&first, &last); err != nil {
		t.Fatal(err)
	}
	convs := igCount(t, db, `SELECT COUNT(*) FROM conversations WHERE inbox_id = $1`, inboxID)
	msgs := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE source_id IN ('mid.1','mid.2') AND type = 'incoming'`)
	var inbound sql.NullTime
	if err := db.Get(&inbound, `SELECT last_inbound_at FROM conversations WHERE inbox_id = $1`, inboxID); err != nil {
		t.Fatal(err)
	}
	if first != "Ayşe" || last != "Yılmaz" || convs != 1 || msgs != 2 || !inbound.Valid || fake.count("GET /v26.0/IGSID1") != 1 {
		t.Fatalf("first=%q last=%q convs=%d msgs=%d inbound=%v profileCalls=%d", first, last, convs, msgs, inbound, fake.count("GET /v26.0/IGSID1"))
	}
}

func TestInstagramUsernameFallback(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	fake.profile = `{"username":"ayse.y"}`
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.u", "IGSID2", "Selam")); err != nil {
		t.Fatal(err)
	}
	var first, last string
	if err := db.QueryRow(`SELECT u.first_name, u.last_name FROM users u JOIN contact_channel_identities i ON i.contact_id = u.id WHERE i.identifier = 'IGSID2'`).Scan(&first, &last); err != nil {
		t.Fatal(err)
	}
	if first != "@ayse.y" || last != "" {
		t.Fatalf("first=%q last=%q", first, last)
	}
}

func TestInstagramRedeliveryStoresOnce(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	img := func(name string) instagram.ParsedMedia {
		return instagram.ParsedMedia{Kind: instagram.MediaImage, URL: fake.URL + "/media/" + name}
	}

	ev := igMessage("mid.r", "IGSID3", "", img("a.jpg"))
	for range 2 {
		if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
			t.Fatal(err)
		}
	}

	ev2 := igMessage("mid.r2", "IGSID3", "", img("b.jpg"))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = ingestInstagramEvent(t.Context(), app, ev2)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	for mid, path := range map[string]string{"mid.r": "GET /media/a.jpg", "mid.r2": "GET /media/b.jpg"} {
		rows := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE source_id = $1`, mid)
		if rows != 1 || fake.count(path) != 1 {
			t.Fatalf("%s: rows=%d downloads=%d", mid, rows, fake.count(path))
		}
	}
}

func TestInstagramEventForUnknownAccountIsDropped(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, "555", false)
	for _, account := range []string{"999", "555"} {
		ev := igMessage("mid.x"+account, "IGSID4", "hi", instagram.ParsedMedia{Kind: instagram.MediaImage, URL: fake.URL + "/media/a.jpg"})
		ev.AccountID = account
		if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
			t.Fatalf("account %s: %v", account, err)
		}
	}
	identities := igCount(t, db, `SELECT COUNT(*) FROM contact_channel_identities WHERE channel = 'instagram'`)
	msgs := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE source_id LIKE 'mid.x%'`)
	if identities != 0 || msgs != 0 || fake.count("GET /v26.0/IGSID4") != 0 || fake.count("GET /media/a.jpg") != 0 {
		t.Fatalf("identities=%d msgs=%d profile=%d media=%d", identities, msgs, fake.count("GET /v26.0/IGSID4"), fake.count("GET /media/a.jpg"))
	}
}

func TestInstagramSharedPostOnce(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	postURL := fake.URL + "/media/p.jpg"
	// A shared post arrives as both a share and an ig_post attachment pointing at the same item.
	body := fmt.Sprintf(`{"object":"instagram","entry":[{"id":%q,"time":1,"messaging":[{"sender":{"id":"IGSID5"},"recipient":{"id":%q},"timestamp":1700000000000,
		"message":{"mid":"mid.post","attachments":[
			{"type":"share","payload":{"url":%q}},
			{"type":"ig_post","payload":{"url":%q}}]}}]}]}`, igAccount, igAccount, postURL, postURL)
	payload, err := instagram.ParsePayload([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := processInstagramPayload(t.Context(), app, payload); err != nil {
		t.Fatal(err)
	}
	id, content, _ := igMessageRow(t, db, "mid.post")
	media := igCount(t, db, `SELECT COUNT(*) FROM media WHERE model_id = $1 AND model_type = 'messages'`, id)
	if content != "Shared a post: "+postURL || media != 1 || fake.count("GET /media/p.jpg") != 1 {
		t.Fatalf("content=%q media=%d downloads=%d", content, media, fake.count("GET /media/p.jpg"))
	}
}

func TestInstagramStoryReplyKeepsCopy(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	storyURL := fake.URL + "/media/s.jpg"
	fake.mediaBody = []byte("jpegdata")
	ev := igMessage("mid.sr", "IGSID6", "Çok güzel", instagram.ParsedMedia{Kind: instagram.MediaStoryReply, URL: storyURL})
	if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
		t.Fatal(err)
	}
	id, content, _ := igMessageRow(t, db, "mid.sr")
	var contentType string
	rows := igCount(t, db, `SELECT COUNT(*) FROM media WHERE model_id = $1 AND model_type = 'messages'`, id)
	if err := db.Get(&contentType, `SELECT content_type FROM media WHERE model_id = $1 AND model_type = 'messages'`, id); err != nil {
		t.Fatal(err)
	}
	if content != "Çok güzel\nReplied to our story: "+storyURL || rows != 1 || contentType != "image/jpeg" {
		t.Fatalf("content=%q rows=%d type=%q", content, rows, contentType)
	}
}

func TestInstagramExpiredStoryGivesPlaceholder(t *testing.T) {
	for _, status := range []int{403, 404} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			app, db, _, fake := newInstagramTestApp(t)
			withInstagramIngest(t, app, db)
			seedIngestInstagramInbox(t, db, igAccount, true)
			fake.mediaStatus = status
			url := fake.URL + "/media/s.jpg"
			ev := igMessage("mid.exp", "IGSID7", "", instagram.ParsedMedia{Kind: instagram.MediaStoryMention, URL: url})
			if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
				t.Fatal(err)
			}
			id, content, _ := igMessageRow(t, db, "mid.exp")
			rows := igCount(t, db, `SELECT COUNT(*) FROM media WHERE model_id = $1 AND model_type = 'messages'`, id)
			want := "Mentioned us in their story: " + url + "\nInstagram no longer has this media, so it could not be saved."
			if content != want || rows != 0 || fake.count("GET /media/s.jpg") != 1 {
				t.Fatalf("content=%q media=%d downloads=%d", content, rows, fake.count("GET /media/s.jpg"))
			}
		})
	}
}

func TestInstagramSharedStoryKeepsCopy(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	url := fake.URL + "/media/st.jpg"
	fake.mediaBody = []byte("jpegdata")
	ev := igMessage("mid.ss", "IGSID8", "", instagram.ParsedMedia{Kind: instagram.MediaStoryShare, URL: url})
	if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
		t.Fatal(err)
	}
	id, content, _ := igMessageRow(t, db, "mid.ss")
	rows := igCount(t, db, `SELECT COUNT(*) FROM media WHERE model_id = $1 AND model_type = 'messages'`, id)
	if content != "Shared a story: "+url || rows != 1 {
		t.Fatalf("content=%q media=%d", content, rows)
	}
}

func TestInstagramMediaFailurePlaceholder(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	url := fake.URL + "/media/a.jpg"

	fake.mediaStatus = 404
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.f1", "IGSID9", "", instagram.ParsedMedia{Kind: instagram.MediaImage, URL: url})); err != nil {
		t.Fatal(err)
	}
	if _, content, _ := igMessageRow(t, db, "mid.f1"); content != "[image]" {
		t.Fatalf("content=%q", content)
	}

	fake.mediaStatus = 500
	before := fake.count("GET /media/a.jpg")
	err := ingestInstagramEvent(t.Context(), app, igMessage("mid.f2", "IGSID9", "", instagram.ParsedMedia{Kind: instagram.MediaImage, URL: url}))
	if err == nil {
		t.Fatal("a transient media failure must return an error so the queue retries")
	}
	if rows := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE source_id = 'mid.f2'`); rows != 0 {
		t.Fatalf("rows=%d", rows)
	}
	if got := fake.count("GET /media/a.jpg") - before; got != instagramMediaMaxAttempts {
		t.Fatalf("attempts=%d", got)
	}

	// The retry after the CDN recovers stores the message once, with its copy.
	fake.mediaStatus = 200
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.f2", "IGSID9", "", instagram.ParsedMedia{Kind: instagram.MediaImage, URL: url})); err != nil {
		t.Fatal(err)
	}
	if rows := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE source_id = 'mid.f2'`); rows != 1 {
		t.Fatalf("rows=%d", rows)
	}
}

func TestInstagramOversizedMediaPlaceholder(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	fake.mediaBody = []byte(strings.Repeat("x", 21<<20))
	ev := igMessage("mid.big", "IGSID10", "", instagram.ParsedMedia{Kind: instagram.MediaVideo, URL: fake.URL + "/media/v.mp4"})
	if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
		t.Fatal(err)
	}
	if _, content, _ := igMessageRow(t, db, "mid.big"); content != "[video]" || fake.count("GET /media/v.mp4") != 1 {
		t.Fatalf("content=%q downloads=%d", content, fake.count("GET /media/v.mp4"))
	}
}

func TestInstagramUnsupportedMessage(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	ev := igMessage("mid.un", "IGSID11", "")
	ev.Unsupported = true
	if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
		t.Fatal(err)
	}
	_, content, meta := igMessageRow(t, db, "mid.un")
	var m map[string]any
	if meta.Valid {
		_ = json.Unmarshal([]byte(meta.String), &m)
	}
	if content != "[unsupported Instagram message]" || m["ig_unsupported"] != true {
		t.Fatalf("content=%q meta=%v", content, meta)
	}
}

func TestInstagramNewConversationRunsAutomationRules(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	inboxID := seedIngestInstagramInbox(t, db, igAccount, true)
	var aiUserID int
	if err := db.Get(&aiUserID, `INSERT INTO users (type, first_name, last_name, email, enabled) VALUES ('ai_assistant', 'Bot', '', 'bot@example.test', true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	rules := fmt.Sprintf(`[{"group_operator":"OR","groups":[{"logical_op":"OR","rules":[{"field":"inbox","field_type":"conversation","operator":"equals","value":"%d"}]}],"actions":[{"type":"assign_user","value":["%d"]}]}]`, inboxID, aiUserID)
	if _, err := db.Exec(`INSERT INTO automation_rules (name, type, events, rules) VALUES ('ig ai', 'new_conversation', '{}', $1)`, rules); err != nil {
		t.Fatal(err)
	}
	app.automation.ReloadRules()
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.ai", "IGSID12", "Merhaba")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var assigned sql.NullInt64
		if err := db.Get(&assigned, `SELECT assigned_user_id FROM conversations WHERE inbox_id = $1`, inboxID); err != nil {
			t.Fatal(err)
		}
		if assigned.Valid && int(assigned.Int64) == aiUserID {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("conversation was not assigned to the AI assistant: %v", assigned)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestIsPermanentInstagramMediaError(t *testing.T) {
	// A real DownloadMedia call whose server redirects to a host the client refuses.
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com/x", http.StatusFound)
	}))
	defer redirecting.Close()
	client := instagram.New(nil)
	client.SetBaseURL(redirecting.URL)
	_, _, redirectErr := client.DownloadMedia(context.Background(), redirecting.URL+"/media/a.jpg", 100)
	_, _, directErr := client.DownloadMedia(context.Background(), "https://evil.example.com/x", 100)

	// A connection that cannot be made is a network error.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	client.SetBaseURL(deadURL)
	_, _, netErr := client.DownloadMedia(context.Background(), deadURL+"/media/a.jpg", 100)

	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"403":              {&instagram.APIError{StatusCode: 403}, true},
		"404":              {&instagram.APIError{StatusCode: 404}, true},
		"408":              {&instagram.APIError{StatusCode: 408}, false},
		"429":              {&instagram.APIError{StatusCode: 429}, false},
		"500":              {&instagram.APIError{StatusCode: 500}, false},
		"direct refusal":   {directErr, true},
		"redirect refusal": {redirectErr, true},
		"network error":    {netErr, false},
		"deadline":         {context.DeadlineExceeded, false},
		"plain error":      {errors.New("boom"), false},
	} {
		if tc.err == nil {
			t.Fatalf("%s: setup produced no error", name)
		}
		if got := isPermanentInstagramMediaError(tc.err); got != tc.want {
			t.Errorf("%s: permanent=%v want %v (%v)", name, got, tc.want, tc.err)
		}
	}
}

func igEcho(mid, guest, text string) instagram.ParsedEvent {
	ev := igMessage(mid, guest, text)
	ev.Kind = instagram.EventEcho
	return ev
}

// seedIGGuestConversation ingests one guest message and returns the conversation id and the guest's contact id.
func seedIGGuestConversation(t *testing.T, app *App, db *sqlx.DB, guest string) (convID, contactID int) {
	t.Helper()
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.guest."+guest, guest, "Merhaba")); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT c.id, c.contact_id FROM conversations c JOIN contact_channel_identities i ON i.contact_id = c.contact_id WHERE i.identifier = $1`, guest).Scan(&convID, &contactID); err != nil {
		t.Fatal(err)
	}
	return
}

func insertIGOutgoing(t *testing.T, db *sqlx.DB, convID int, status string, source any) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO conversation_messages (type, status, conversation_id, content, text_content, sender_id, sender_type, private, content_type, source_id, meta)
		VALUES ('outgoing', $1, $2, 'ok', 'ok', (SELECT id FROM users WHERE email = 'System'), 'agent', false, 'text', $3, '{}')`, status, convID, source); err != nil {
		t.Fatal(err)
	}
}

func TestInstagramEchoOfOwnSendIsSkipped(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	convID, _ := seedIGGuestConversation(t, app, db, "IGSID1")
	insertIGOutgoing(t, db, convID, "sent", "mid.out.1")
	if err := ingestInstagramEvent(t.Context(), app, igEcho("mid.out.1", "IGSID1", "ok")); err != nil {
		t.Fatal(err)
	}
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing'`, convID); n != 1 {
		t.Fatalf("outgoing rows = %d, want 1", n)
	}
}

func TestInstagramEchoFromPhoneIsTeamReply(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	convID, _ := seedIGGuestConversation(t, app, db, "IGSID1")
	if err := ingestInstagramEvent(t.Context(), app, igEcho("mid.phone.1", "IGSID1", "Evet müsait")); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Content, Status, Sender string
		App                     bool
	}
	if err := db.Get(&row, `SELECT m.content AS content, m.status AS status, u.email AS sender, (m.meta->>'instagram_app_reply') = 'true' AS app
		FROM conversation_messages m JOIN users u ON u.id = m.sender_id WHERE m.conversation_id = $1 AND m.type = 'outgoing'`, convID); err != nil {
		t.Fatal(err)
	}
	var first, waiting sql.NullTime
	if err := db.QueryRow(`SELECT first_reply_at, waiting_since FROM conversations WHERE id = $1`, convID).Scan(&first, &waiting); err != nil {
		t.Fatal(err)
	}
	pending := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE status = 'pending'`)
	if row.Content != "Evet müsait" || row.Status != "sent" || row.Sender != "System" || !row.App || !first.Valid || waiting.Valid || pending != 0 {
		t.Fatalf("row=%+v first=%v waiting=%v pending=%d", row, first, waiting, pending)
	}
}

func TestInstagramEchoWaitsForInFlightSend(t *testing.T) {
	prev := instagramEchoWait
	t.Cleanup(func() { instagramEchoWait = prev })
	run := func(t *testing.T, storeMid bool, mid string) error {
		app, db, _, _ := newInstagramTestApp(t)
		withInstagramIngest(t, app, db)
		seedIngestInstagramInbox(t, db, igAccount, true)
		convID, _ := seedIGGuestConversation(t, app, db, "IGSID1")
		insertIGOutgoing(t, db, convID, "pending", nil)
		instagramEchoWait = time.Second
		errCh := make(chan error, 1)
		go func() { errCh <- ingestInstagramEvent(t.Context(), app, igEcho("mid.race", "IGSID1", "ok")) }()
		if storeMid {
			time.Sleep(300 * time.Millisecond)
			if _, err := db.Exec(`UPDATE conversation_messages SET source_id = $2, status = 'sent' WHERE conversation_id = $1 AND type = 'outgoing'`, convID, mid); err != nil {
				t.Fatal(err)
			}
		}
		err := <-errCh
		want := 1
		if mid == "mid.other" {
			want = 2
		}
		if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing'`, convID); n != want {
			t.Fatalf("outgoing rows = %d, want %d", n, want)
		}
		return err
	}
	t.Run("mid stored while waiting", func(t *testing.T) {
		if err := run(t, true, "mid.race"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("send resolves to another mid, phone reply still recorded", func(t *testing.T) {
		if err := run(t, true, "mid.other"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("send never finishes", func(t *testing.T) {
		if err := run(t, false, ""); !errors.Is(err, errInstagramEchoPending) {
			t.Fatalf("err = %v, want errInstagramEchoPending", err)
		}
	})
}

func TestInstagramSeenMarksRead(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	convID, _ := seedIGGuestConversation(t, app, db, "IGSID1")
	insertIGOutgoing(t, db, convID, "sent", "mid.out.1")
	for _, mid := range []string{"mid.out.1", ""} {
		ev := instagram.ParsedEvent{Kind: instagram.EventSeen, AccountID: igAccount, GuestID: "IGSID1", MID: mid, Timestamp: time.Now()}
		if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
			t.Fatal(err)
		}
	}
	var status string
	if err := db.Get(&status, `SELECT COALESCE(meta->>'provider_status', '') FROM conversation_messages WHERE source_id = 'mid.out.1'`); err != nil {
		t.Fatal(err)
	}
	if status != "read" {
		t.Fatalf("provider_status = %q", status)
	}
}

func TestInstagramEchoRechecksAfterSendCompletes(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	convID, _ := seedIGGuestConversation(t, app, db, "IGSID1")
	insertIGOutgoing(t, db, convID, "pending", nil)
	// The send finishes and stores its mid between the in-flight read and the existence read.
	instagramEchoBetweenChecks = func() {
		instagramEchoBetweenChecks = nil
		if _, err := db.Exec(`UPDATE conversation_messages SET source_id = 'mid.late', status = 'sent' WHERE conversation_id = $1 AND type = 'outgoing'`, convID); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { instagramEchoBetweenChecks = nil })
	if err := ingestInstagramEvent(t.Context(), app, igEcho("mid.late", "IGSID1", "ok")); err != nil {
		t.Fatal(err)
	}
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing'`, convID); n != 1 {
		t.Fatalf("outgoing rows = %d, want 1", n)
	}
}

func TestMarkInstagramSeenCallsMeta(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	inboxID := seedIngestInstagramInbox(t, db, igAccount, true)
	markInstagramSeen(app, inboxID, "IGSID1")
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.sent) != 1 {
		t.Fatalf("got %d calls", len(fake.sent))
	}
	got, _ := json.Marshal(fake.sent[0])
	if string(got) != `{"recipient":{"id":"IGSID1"},"sender_action":"mark_seen"}` {
		t.Fatalf("body %s", got)
	}
}

func TestInstagramEventsWithoutIDsAreDropped(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	for name, ev := range map[string]instagram.ParsedEvent{
		"message without mid":    igMessage("", "IGSID1", "hi"),
		"message without sender": igMessage("mid.x", "", "hi"),
		"echo without mid":       igEcho("", "IGSID1", "hi"),
		"echo without recipient": igEcho("mid.y", "", "hi"),
	} {
		if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
			t.Fatalf("%s: %v (a retry cannot fix it)", name, err)
		}
	}
	if n := igCount(t, db, `SELECT COUNT(*) FROM conversation_messages`); n != 0 {
		t.Fatalf("%d messages stored", n)
	}
}

// A retry after a failed insert finds the empty conversation the first attempt created: it must still run the new-conversation rules.
func TestInstagramRetryIntoEmptyConversationRunsAutomationRules(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	inboxID := seedIngestInstagramInbox(t, db, igAccount, true)
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.first", "IGSID13", "Merhaba")); err != nil {
		t.Fatal(err)
	}
	// Leave what a crashed insert leaves: the conversation without its message.
	db.MustExec(`DELETE FROM conversation_messages WHERE source_id = 'mid.first'`)
	var aiUserID int
	if err := db.Get(&aiUserID, `INSERT INTO users (type, first_name, last_name, email, enabled) VALUES ('ai_assistant', 'Bot', '', 'bot13@example.test', true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	rules := fmt.Sprintf(`[{"group_operator":"OR","groups":[{"logical_op":"OR","rules":[{"field":"inbox","field_type":"conversation","operator":"equals","value":"%d"}]}],"actions":[{"type":"assign_user","value":["%d"]}]}]`, inboxID, aiUserID)
	if _, err := db.Exec(`INSERT INTO automation_rules (name, type, events, rules) VALUES ('ig ai retry', 'new_conversation', '{}', $1)`, rules); err != nil {
		t.Fatal(err)
	}
	app.automation.ReloadRules()
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.first", "IGSID13", "Merhaba")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var assigned sql.NullInt64
		if err := db.Get(&assigned, `SELECT assigned_user_id FROM conversations WHERE inbox_id = $1`, inboxID); err != nil {
			t.Fatal(err)
		}
		if assigned.Valid && int(assigned.Int64) == aiUserID {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the retried message did not run the new-conversation rules: %v", assigned)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestInstagramOversizedStoryHasItsOwnLine(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	fake.mediaBody = []byte(strings.Repeat("x", 21<<20))
	ev := igMessage("mid.bigstory", "IGSID14", "", instagram.ParsedMedia{Kind: instagram.MediaStoryMention, URL: fake.URL + "/media/s.mp4"})
	if err := ingestInstagramEvent(t.Context(), app, ev); err != nil {
		t.Fatal(err)
	}
	_, content, _ := igMessageRow(t, db, "mid.bigstory")
	if !strings.Contains(content, app.i18n.T("conversation.instagram.mediaTooLarge")) || strings.Contains(content, app.i18n.T("conversation.instagram.mediaExpired")) {
		t.Fatalf("content = %q", content)
	}
}

func TestInstagramEchoStartedConversationFiresCreatedWebhook(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	hook := igWebhookOf(app)
	if err := ingestInstagramEvent(t.Context(), app, igEcho("mid.phone.new", "IGSIDNEW", "Merhaba, size yazıyoruz")); err != nil {
		t.Fatal(err)
	}
	if n := hook.count(wmodels.EventConversationCreated); n != 1 {
		t.Fatalf("conversation.created fired %d times, want 1", n)
	}
	// A second phone reply lands in the same conversation and fires nothing more.
	if err := ingestInstagramEvent(t.Context(), app, igEcho("mid.phone.next", "IGSIDNEW", "Devam")); err != nil {
		t.Fatal(err)
	}
	if n := hook.count(wmodels.EventConversationCreated); n != 1 {
		t.Fatalf("conversation.created fired %d times after a second reply, want 1", n)
	}
}

// A phone reply must never be dead-lettered: on the queue's last attempt it is recorded even though a send still looks in flight.
func TestInstagramEchoOnLastAttemptIsRecorded(t *testing.T) {
	prev := instagramEchoWait
	t.Cleanup(func() { instagramEchoWait = prev })
	instagramEchoWait = 300 * time.Millisecond
	run := func(t *testing.T, ctx context.Context) (error, int) {
		app, db, _, _ := newInstagramTestApp(t)
		withInstagramIngest(t, app, db)
		seedIngestInstagramInbox(t, db, igAccount, true)
		convID, _ := seedIGGuestConversation(t, app, db, "IGSID1")
		insertIGOutgoing(t, db, convID, "pending", nil)
		err := ingestInstagramEvent(ctx, app, igEcho("mid.stuck", "IGSID1", "ok"))
		return err, igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing'`, convID)
	}
	if err, n := run(t, t.Context()); !errors.Is(err, errInstagramEchoPending) || n != 1 {
		t.Fatalf("earlier attempt: err=%v rows=%d", err, n)
	}
	if err, n := run(t, streamqueue.WithLastAttempt(t.Context())); err != nil || n != 2 {
		t.Fatalf("last attempt: err=%v rows=%d, want the phone reply recorded", err, n)
	}
}

// A phone reply that landed first in the empty conversation must not stop the first guest message from running the new-conversation rules.
func TestInstagramGuestRetryAfterEchoStillRunsAutomationRules(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	inboxID := seedIngestInstagramInbox(t, db, igAccount, true)
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.g1", "IGSID15", "Merhaba")); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`DELETE FROM conversation_messages WHERE source_id = 'mid.g1'`)
	if err := ingestInstagramEvent(t.Context(), app, igEcho("mid.phone15", "IGSID15", "Hos geldiniz")); err != nil {
		t.Fatal(err)
	}
	var aiUserID int
	if err := db.Get(&aiUserID, `INSERT INTO users (type, first_name, last_name, email, enabled) VALUES ('ai_assistant', 'Bot', '', 'bot15@example.test', true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	rules := fmt.Sprintf(`[{"group_operator":"OR","groups":[{"logical_op":"OR","rules":[{"field":"inbox","field_type":"conversation","operator":"equals","value":"%d"}]}],"actions":[{"type":"assign_user","value":["%d"]}]}]`, inboxID, aiUserID)
	if _, err := db.Exec(`INSERT INTO automation_rules (name, type, events, rules) VALUES ('ig ai echo', 'new_conversation', '{}', $1)`, rules); err != nil {
		t.Fatal(err)
	}
	app.automation.ReloadRules()
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.g1", "IGSID15", "Merhaba")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var assigned sql.NullInt64
		if err := db.Get(&assigned, `SELECT assigned_user_id FROM conversations WHERE inbox_id = $1`, inboxID); err != nil {
			t.Fatal(err)
		}
		if assigned.Valid && int(assigned.Int64) == aiUserID {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the first guest message did not run the new-conversation rules: %v", assigned)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A thread the phone reply started is announced once: the guest message that follows only runs the rules.
func TestInstagramGuestMessageAfterEchoAnnouncesTheThreadOnce(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	inboxID := seedIngestInstagramInbox(t, db, igAccount, true)
	hook := igWebhookOf(app)
	var aiUserID int
	if err := db.Get(&aiUserID, `INSERT INTO users (type, first_name, last_name, email, enabled) VALUES ('ai_assistant', 'Bot', '', 'bot16@example.test', true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	rules := fmt.Sprintf(`[{"group_operator":"OR","groups":[{"logical_op":"OR","rules":[{"field":"inbox","field_type":"conversation","operator":"equals","value":"%d"}]}],"actions":[{"type":"assign_user","value":["%d"]}]}]`, inboxID, aiUserID)
	if _, err := db.Exec(`INSERT INTO automation_rules (name, type, events, rules) VALUES ('ig ai once', 'new_conversation', '{}', $1)`, rules); err != nil {
		t.Fatal(err)
	}
	app.automation.ReloadRules()
	if err := ingestInstagramEvent(t.Context(), app, igEcho("mid.phone16", "IGSID16", "Merhaba, size yazıyoruz")); err != nil {
		t.Fatal(err)
	}
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.g16", "IGSID16", "Müsait mi?")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var assigned sql.NullInt64
		if err := db.Get(&assigned, `SELECT assigned_user_id FROM conversations WHERE inbox_id = $1`, inboxID); err != nil {
			t.Fatal(err)
		}
		if assigned.Valid && int(assigned.Int64) == aiUserID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the new-conversation rules did not run: %v", assigned)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if n := hook.count(wmodels.EventConversationCreated); n != 1 {
		t.Fatalf("conversation.created fired %d times, want 1", n)
	}
}
