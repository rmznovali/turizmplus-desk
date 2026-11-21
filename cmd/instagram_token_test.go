package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/instagram"
)

func seedInstagramInboxExpiring(t *testing.T, app *App, igID, token string, expires time.Time) int {
	t.Helper()
	cfg, err := json.Marshal(instagramChannel.Config{InstagramID: igID, Username: "u" + igID, AccessToken: token, TokenExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	in, err := app.inbox.Create(imodels.Inbox{Name: "@" + igID, Channel: "instagram", Enabled: true, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	return in.ID
}

func storedInstagramConfig(t *testing.T, app *App, id int) instagramChannel.Config {
	t.Helper()
	rec, err := app.inbox.GetDBRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	var c instagramChannel.Config
	if err := json.Unmarshal(rec.Config, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRefreshInstagramTokensRenewsSoonExpiring(t *testing.T) {
	app, _, _, fake := newInstagramTestApp(t)
	soon := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(5*24*time.Hour))
	far := seedInstagramInboxExpiring(t, app, "1002", "OLD2", time.Now().Add(40*24*time.Hour))
	var reloaded []int
	refreshInstagramTokens(t.Context(), app, func(id int) error { reloaded = append(reloaded, id); return nil })
	s, f := storedInstagramConfig(t, app, soon), storedInstagramConfig(t, app, far)
	if s.AccessToken != "LONG2" || time.Until(s.TokenExpiresAt) < 59*24*time.Hour || f.AccessToken != "OLD2" || !reflect.DeepEqual(reloaded, []int{soon}) || fake.count("GET /refresh_access_token") != 1 {
		t.Fatalf("soon=%+v far=%+v reloaded=%v", s, f, reloaded)
	}
}

func TestRefreshInstagramTokensPartialFailures(t *testing.T) {
	t.Run("meta error keeps token and does not flag", func(t *testing.T) {
		app, _, _, _ := newInstagramTestApp(t)
		var metaCalls atomic.Int32
		fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			metaCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer fail.Close()
		app.instagramClient.SetBaseURL(fail.URL)
		id := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(5*24*time.Hour))
		reloads := 0
		refreshInstagramTokens(t.Context(), app, func(int) error { reloads++; return nil })
		if c := storedInstagramConfig(t, app, id); c.AccessToken != "OLD1" {
			t.Fatalf("token changed: %+v", c)
		}
		if _, flagged := app.inboxAuthErrors.Load(id); flagged || reloads != 0 {
			t.Fatalf("flagged=%v reloads=%d", flagged, reloads)
		}
		if n := metaCalls.Load(); n != 1 {
			t.Fatalf("meta was called %d times, want 1", n)
		}
	})
	t.Run("reload error still keeps the new token", func(t *testing.T) {
		app, _, _, fake := newInstagramTestApp(t)
		id := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(5*24*time.Hour))
		refreshInstagramTokens(t.Context(), app, func(int) error { return errors.New("boom") })
		if c := storedInstagramConfig(t, app, id); c.AccessToken != "LONG2" {
			t.Fatalf("new token not saved: %+v", c)
		}
		refreshInstagramTokens(t.Context(), app, func(int) error { return nil })
		if n := fake.count("GET /refresh_access_token"); n != 1 {
			t.Fatalf("refresh calls = %d, want 1", n)
		}
	})
}

func TestRefreshInstagramTokensFlagsAuthErrorAndExpired(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	var tokens []string
	reject := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokens = append(tokens, r.URL.Query().Get("access_token"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid OAuth access token","code":190}}`))
	}))
	defer reject.Close()
	app.instagramClient.SetBaseURL(reject.URL)
	rejected := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(5*24*time.Hour))
	expired := seedInstagramInboxExpiring(t, app, "1002", "OLD2", time.Now().Add(-time.Hour))
	refreshInstagramTokens(t.Context(), app, func(int) error { return nil })
	if _, ok := app.inboxAuthErrors.Load(rejected); !ok {
		t.Fatal("rejected inbox not flagged")
	}
	if _, ok := app.inboxAuthErrors.Load(expired); !ok {
		t.Fatal("expired inbox not flagged")
	}
	if !reflect.DeepEqual(tokens, []string{"OLD1"}) {
		t.Fatalf("meta saw tokens %v, want only OLD1", tokens)
	}
}

func TestInstagramAuthErrorHookFlagsMatchingInbox(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	a := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(40*24*time.Hour))
	b := seedInstagramInboxExpiring(t, app, "1002", "OLD2", time.Now().Add(40*24*time.Hour))
	makeInstagramAuthErrorHook(app)(instagram.Account{InstagramID: "1001", AccessToken: "OLD1"})
	if _, ok := app.inboxAuthErrors.Load(a); !ok {
		t.Fatal("matching inbox not flagged")
	}
	if _, ok := app.inboxAuthErrors.Load(b); ok {
		t.Fatal("other inbox flagged")
	}
}

// A refresh answer with no usable expiry must not overwrite the key or make the inbox look expired.
func TestRefreshInstagramTokensKeepsOldKeyWithoutExpiry(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	noExpiry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"LONG3","token_type":"bearer"}`))
	}))
	defer noExpiry.Close()
	app.instagramClient.SetBaseURL(noExpiry.URL)
	expires := time.Now().Add(5 * 24 * time.Hour).Truncate(time.Second)
	id := seedInstagramInboxExpiring(t, app, "1001", "OLD1", expires)
	reloads := 0
	refreshInstagramTokens(t.Context(), app, func(int) error { reloads++; return nil })
	c := storedInstagramConfig(t, app, id)
	if c.AccessToken != "OLD1" || !c.TokenExpiresAt.Equal(expires) || reloads != 0 {
		t.Fatalf("config=%+v reloads=%d", c, reloads)
	}
}

func TestRefreshInstagramTokensStopsWhenCancelled(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	expired := seedInstagramInboxExpiring(t, app, "1002", "OLD2", time.Now().Add(-time.Hour))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	refreshInstagramTokens(ctx, app, func(int) error { return nil })
	if _, flagged := app.inboxAuthErrors.Load(expired); flagged {
		t.Fatal("a cancelled run must not touch any inbox")
	}
}

// An admin who reconnects while Meta answers a refresh must keep the new key.
func TestRefreshInstagramTokensKeepsAKeyReconnectedMeanwhile(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	var id int
	reconnect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg, _ := json.Marshal(instagramChannel.Config{InstagramID: "1001", Username: "u1001", AccessToken: "RECONNECTED", TokenExpiresAt: time.Now().Add(60 * 24 * time.Hour)})
		if err := app.inbox.UpdateConfig(id, cfg); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"REFRESHED","expires_in":5184000}`))
	}))
	defer reconnect.Close()
	app.instagramClient.SetBaseURL(reconnect.URL)
	id = seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(5*24*time.Hour))
	reloads := 0
	refreshInstagramTokens(t.Context(), app, func(int) error { reloads++; return nil })
	if c := storedInstagramConfig(t, app, id); c.AccessToken != "RECONNECTED" || reloads != 0 {
		t.Fatalf("config=%+v reloads=%d", c, reloads)
	}
}

func TestInstagramAuthFlagSurvivesUnrelatedReloads(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	id := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(40*24*time.Hour))
	makeInstagramAuthErrorHook(app)(instagram.Account{InstagramID: "1001", AccessToken: "OLD1"})
	if !keepInstagramAuthFlag(app, id) {
		t.Fatal("a save or toggle must not clear the flag")
	}
	cfg, _ := json.Marshal(instagramChannel.Config{InstagramID: "1001", Username: "u1001", AccessToken: "NEWKEY", TokenExpiresAt: time.Now().Add(60 * 24 * time.Hour)})
	if err := app.inbox.UpdateConfig(id, cfg); err != nil {
		t.Fatal(err)
	}
	if keepInstagramAuthFlag(app, id) {
		t.Fatal("a new key must clear the flag")
	}
	// A flag that is not an Instagram one (another channel, or none) is never kept.
	app.inboxAuthErrors.Store(id, time.Now())
	if keepInstagramAuthFlag(app, id) {
		t.Fatal("only Instagram flags are kept")
	}
	app.inboxAuthErrors.Delete(id)
	if keepInstagramAuthFlag(app, id) {
		t.Fatal("no flag, nothing to keep")
	}
}

func TestFlagExpiredInstagramInboxesAtBoot(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	expired := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(-time.Hour))
	valid := seedInstagramInboxExpiring(t, app, "1002", "OLD2", time.Now().Add(40*24*time.Hour))
	flagExpiredInstagramInboxes(app)
	if _, ok := app.inboxAuthErrors.Load(expired); !ok {
		t.Fatal("expired inbox not flagged")
	}
	if _, ok := app.inboxAuthErrors.Load(valid); ok {
		t.Fatal("valid inbox flagged")
	}
}

// A reconnect that lands while the renewal is saving must be applied after it, never overwritten by it.
func TestRenewalSaveLocksTheInboxRow(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	id := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(5*24*time.Hour))
	reconnected := make(chan struct{})
	saved, err := app.inbox.UpdateConfigWith(id, func(current json.RawMessage) (json.RawMessage, bool, error) {
		go func() {
			defer close(reconnected)
			cfg, _ := json.Marshal(instagramChannel.Config{InstagramID: "1001", Username: "u1001", AccessToken: "RECONNECTED", TokenExpiresAt: time.Now().Add(60 * 24 * time.Hour)})
			if err := app.inbox.UpdateConfig(id, cfg); err != nil {
				t.Error(err)
			}
		}()
		time.Sleep(300 * time.Millisecond)
		next, err := json.Marshal(instagramChannel.Config{InstagramID: "1001", Username: "u1001", AccessToken: "REFRESHED", TokenExpiresAt: time.Now().Add(60 * 24 * time.Hour)})
		return next, true, err
	})
	if err != nil || !saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	<-reconnected
	if c := storedInstagramConfig(t, app, id); c.AccessToken != "RECONNECTED" {
		t.Fatalf("the reconnect was overwritten: %+v", c)
	}
	// And when the stored key is no longer the one renewed, nothing is saved.
	saved, err = app.inbox.UpdateConfigWith(id, func(json.RawMessage) (json.RawMessage, bool, error) { return nil, false, nil })
	if err != nil || saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
}

func TestInstagramAuthErrorHookIgnoresAReplacedKey(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	id := seedInstagramInboxExpiring(t, app, "1001", "NEWKEY", time.Now().Add(40*24*time.Hour))
	// The send that failed used the key before the reconnect.
	makeInstagramAuthErrorHook(app)(instagram.Account{InstagramID: "1001", AccessToken: "OLD1"})
	if _, ok := app.inboxAuthErrors.Load(id); ok {
		t.Fatal("a reconnected inbox was flagged for its old key")
	}
	makeInstagramAuthErrorHook(app)(instagram.Account{InstagramID: "1001", AccessToken: "NEWKEY"})
	if v, ok := app.inboxAuthErrors.Load(id); !ok || v.(instagramAuthFlag).token != "NEWKEY" {
		t.Fatalf("flag = %v %v", v, ok)
	}
}
