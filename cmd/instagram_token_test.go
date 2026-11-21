package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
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
		fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	makeInstagramAuthErrorHook(app)(instagram.Account{InstagramID: "1001"})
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
