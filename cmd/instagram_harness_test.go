package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/setting"
	"github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/alicebob/miniredis/v2"
	"github.com/jmoiron/sqlx"
)

// fakeInstagram stands in for the Instagram Graph and OAuth hosts.
type fakeInstagram struct {
	*httptest.Server
	mu          sync.Mutex
	calls       map[string]int // "METHOD path" -> count
	meUserID    string
	meUsername  string
	failSub     bool
	subDelay    time.Duration
	profile     string
	mediaStatus int
	mediaBody   []byte
	sent        []map[string]any
}

func (f *fakeInstagram) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

func newFakeInstagram(t *testing.T) *fakeInstagram {
	t.Helper()
	f := &fakeInstagram{
		calls:       map[string]int{},
		meUserID:    "17841400000000001",
		meUsername:  "villa_agency",
		profile:     `{"name":"Ayşe Yılmaz","username":"ayse.y"}`,
		mediaStatus: http.StatusOK,
		mediaBody:   []byte("xxxxxxxxxx"),
	}
	write := func(w http.ResponseWriter, code int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls[r.Method+" "+r.URL.Path]++
		delay, failSub := f.subDelay, f.failSub
		f.mu.Unlock()
		p := r.URL.Path
		switch {
		case r.Method == http.MethodPost && p == "/oauth/access_token":
			write(w, 200, `{"access_token":"SHORT1","user_id":"`+f.meUserID+`"}`)
		case r.Method == http.MethodGet && p == "/access_token":
			write(w, 200, `{"access_token":"LONG1","token_type":"bearer","expires_in":5184000}`)
		case r.Method == http.MethodGet && p == "/refresh_access_token":
			write(w, 200, `{"access_token":"LONG2","token_type":"bearer","expires_in":5184000}`)
		case r.Method == http.MethodGet && p == "/"+instagram.DefaultAPIVersion+"/me":
			write(w, 200, `{"user_id":"`+f.meUserID+`","username":"`+f.meUsername+`","name":"Villa Agency"}`)
		case strings.HasSuffix(p, "/subscribed_apps"):
			if r.Method == http.MethodPost {
				time.Sleep(delay)
				if failSub {
					write(w, 400, `{"error":{"message":"no messaging access","code":10}}`)
					return
				}
			}
			write(w, 200, `{"success":true}`)
		case r.Method == http.MethodPost && strings.HasSuffix(p, "/messages"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.sent = append(f.sent, body)
			f.mu.Unlock()
			write(w, 200, `{"recipient_id":"1","message_id":"mid.1"}`)
		case r.Method == http.MethodGet && strings.HasPrefix(p, "/media/"):
			w.WriteHeader(f.mediaStatus)
			_, _ = w.Write(f.mediaBody)
		case r.Method == http.MethodGet && strings.HasPrefix(p, "/"+instagram.DefaultAPIVersion+"/"):
			write(w, 200, f.profile)
		default:
			write(w, 404, `{"error":{"message":"unknown","code":1}}`)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func newInstagramTestApp(t *testing.T) (*App, *sqlx.DB, *miniredis.Miniredis, *fakeInstagram) {
	t.Helper()
	app, db, mr := testInboxAppWithRedis(t, "live")
	s, err := setting.New(setting.Opts{DB: db, Lo: app.lo, EncryptionKey: "0123456789abcdef0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(models.InstagramSettings{AppID: "APP1", AppSecret: "SECRET1", WebhookVerifyToken: "VERIFY1"}); err != nil {
		t.Fatal(err)
	}
	app.setting, app.db = s, db
	fake := newFakeInstagram(t)
	app.instagramClient = instagram.New(app.lo)
	app.instagramClient.SetBaseURL(fake.URL)
	app.consts.Store(&constants{AppBaseURL: "https://desk.example.com", MaxFileUploadSizeMB: 20})
	return app, db, mr, fake
}
