package main

import (
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/setting/models"
)

func startInstagramConnectState(t *testing.T, app *App, flowType string, inboxID int) (string, error) {
	t.Helper()
	raw, err := startInstagramConnect(app, flowType, inboxID)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state"), nil
}

func countInstagramInboxes(t *testing.T, app *App) int {
	t.Helper()
	var n int
	if err := app.db.Get(&n, `SELECT COUNT(*) FROM inboxes WHERE channel = 'instagram' AND deleted_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	return n
}

func seedInstagramInbox(t *testing.T, app *App, igID string) int {
	t.Helper()
	cfg := `{"instagram_id":"` + igID + `","username":"old","access_token":"OLD","token_expires_at":"2026-01-01T00:00:00Z"}`
	in, err := app.inbox.Create(imodels.Inbox{Name: "@old", Channel: "instagram", Enabled: true, Config: json.RawMessage(cfg)})
	if err != nil {
		t.Fatal(err)
	}
	return in.ID
}

func noReload(int) error { return nil }

func TestConnectInstagramNewInbox(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	state, err := startInstagramConnectState(t, app, FlowTypeNewInbox, 0)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded []int
	got, err := connectInstagramAccount(t.Context(), app, state, "CODE1", func(id int) error { reloaded = append(reloaded, id); return nil })
	if err != nil || got != "/admin/inboxes?success=instagram_connected" {
		t.Fatalf("%q %v", got, err)
	}
	var name, cfg string
	db.QueryRow(`SELECT name, config::text FROM inboxes WHERE channel = 'instagram'`).Scan(&name, &cfg)
	if name != "@villa_agency" || !strings.Contains(cfg, `"instagram_id": "17841400000000001"`) || len(reloaded) != 1 || fake.count("POST /v26.0/17841400000000001/subscribed_apps") != 1 {
		t.Fatalf("name=%q cfg=%s reloaded=%v calls=%v", name, cfg, reloaded, fake.calls)
	}
	// A state works once.
	if _, err := connectInstagramAccount(t.Context(), app, state, "CODE1", noReload); err == nil {
		t.Fatal("reused state must be rejected")
	}
}

func TestConnectInstagramDuplicate(t *testing.T) {
	app, _, _, fake := newInstagramTestApp(t)
	seedInstagramInbox(t, app, "17841400000000001")
	state, _ := startInstagramConnectState(t, app, FlowTypeNewInbox, 0)
	got, err := connectInstagramAccount(t.Context(), app, state, "CODE1", noReload)
	if err != nil || got != "/admin/inboxes?error=instagram_already_connected" {
		t.Fatalf("%q %v", got, err)
	}
	if n := countInstagramInboxes(t, app); n != 1 {
		t.Fatalf("inboxes = %d", n)
	}
	if fake.count("POST /v26.0/17841400000000001/subscribed_apps") != 0 {
		t.Fatal("must not subscribe a duplicate")
	}
}

func TestReconnectInstagramWrongAccount(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	id := seedInstagramInbox(t, app, "999")
	state, _ := startInstagramConnectState(t, app, FlowTypeReconnect, id)
	got, err := connectInstagramAccount(t.Context(), app, state, "CODE1", noReload)
	if err != nil || got != "/admin/inboxes?error=instagram_account_mismatch" {
		t.Fatalf("%q %v", got, err)
	}
	rec, _ := app.inbox.GetDBRecord(id)
	if !strings.Contains(string(rec.Config), `"instagram_id": "999"`) && !strings.Contains(string(rec.Config), `"instagram_id":"999"`) {
		t.Fatalf("config changed: %s", rec.Config)
	}
	if strings.Contains(string(rec.Config), "LONG1") {
		t.Fatal("token must not be replaced")
	}
}

func TestReconnectInstagramSameAccount(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	id := seedInstagramInbox(t, app, "17841400000000001")
	state, _ := startInstagramConnectState(t, app, FlowTypeReconnect, id)
	var reloaded []int
	got, err := connectInstagramAccount(t.Context(), app, state, "CODE1", func(i int) error { reloaded = append(reloaded, i); return nil })
	if err != nil || got != "/admin/inboxes?success=instagram_reconnected" {
		t.Fatalf("%q %v", got, err)
	}
	rec, err := app.inbox.GetDBRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		AccessToken    string    `json:"access_token"`
		TokenExpiresAt time.Time `json:"token_expires_at"`
	}
	if err := json.Unmarshal(rec.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.AccessToken != "LONG1" || !cfg.TokenExpiresAt.After(time.Now().Add(24*time.Hour)) || len(reloaded) != 1 || reloaded[0] != id {
		t.Fatalf("cfg=%+v reloaded=%v", cfg, reloaded)
	}
}

func TestConnectInstagramSubscribeFailure(t *testing.T) {
	app, _, _, fake := newInstagramTestApp(t)
	fake.failSub = true
	state, _ := startInstagramConnectState(t, app, FlowTypeNewInbox, 0)
	got, err := connectInstagramAccount(t.Context(), app, state, "CODE1", noReload)
	if err != nil || got != "/admin/inboxes?error=instagram_subscribe_failed" {
		t.Fatalf("%q %v", got, err)
	}
	if n := countInstagramInboxes(t, app); n != 0 {
		t.Fatalf("inboxes = %d", n)
	}
}

func TestStartInstagramConnectNotConfigured(t *testing.T) {
	app, _, mr, _ := newInstagramTestApp(t)
	if err := app.setting.Update(models.InstagramSettings{AppID: "", AppSecret: "SECRET1", WebhookVerifyToken: "VERIFY1"}); err != nil {
		t.Fatal(err)
	}
	_, err := startInstagramConnect(app, FlowTypeNewInbox, 0)
	if err == nil || err.Error() != app.i18n.T("admin.inbox.instagram.error.notConfigured") {
		t.Fatalf("err = %v", err)
	}
	if err := app.setting.Update(models.InstagramSettings{AppID: "APP1", AppSecret: "SECRET1", WebhookVerifyToken: "VERIFY1"}); err != nil {
		t.Fatal(err)
	}
	state, err := startInstagramConnectState(t, app, FlowTypeNewInbox, 0)
	if err != nil {
		t.Fatal(err)
	}
	ttl := mr.TTL("inbox_oauth:" + state)
	if ttl <= 14*time.Minute || ttl > 15*time.Minute {
		t.Fatalf("ttl = %v", ttl)
	}
}

func TestConnectInstagramConcurrentSameAccount(t *testing.T) {
	app, _, _, fake := newInstagramTestApp(t)
	fake.subDelay = 200 * time.Millisecond
	s1, _ := startInstagramConnectState(t, app, FlowTypeNewInbox, 0)
	s2, _ := startInstagramConnectState(t, app, FlowTypeNewInbox, 0)
	results := make([]string, 2)
	var wg sync.WaitGroup
	for i, s := range []string{s1, s2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = connectInstagramAccount(t.Context(), app, s, "CODE1", noReload)
		}()
	}
	wg.Wait()
	ok, dup := 0, 0
	for _, r := range results {
		switch r {
		case "/admin/inboxes?success=instagram_connected":
			ok++
		case "/admin/inboxes?error=instagram_already_connected":
			dup++
		}
	}
	if ok != 1 || dup != 1 || countInstagramInboxes(t, app) != 1 {
		t.Fatalf("results=%v inboxes=%d", results, countInstagramInboxes(t, app))
	}
}

func TestUnsubscribeInstagramAfterDelete(t *testing.T) {
	app, _, _, fake := newInstagramTestApp(t)
	id := seedInstagramInbox(t, app, "17841400000000001")
	rec, err := app.inbox.GetDBRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	unsubscribeInstagramAfterDelete(app, rec)
	if n := fake.count("DELETE /v26.0/17841400000000001/subscribed_apps"); n != 1 {
		t.Fatalf("delete calls = %d (%v)", n, fake.calls)
	}
}
