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
