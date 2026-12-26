package main

import (
	"context"
	"encoding/json"
	htmltemplate "html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	activitylog "github.com/abhinavxd/libredesk/internal/activity_log"
	"github.com/abhinavxd/libredesk/internal/automation"
	"github.com/abhinavxd/libredesk/internal/conversation"
	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/media"
	fs "github.com/abhinavxd/libredesk/internal/media/stores/localfs"
	nmodels "github.com/abhinavxd/libredesk/internal/notification/models"
	"github.com/abhinavxd/libredesk/internal/ratelimit"
	"github.com/abhinavxd/libredesk/internal/setting"
	"github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/abhinavxd/libredesk/internal/sla"
	slaModels "github.com/abhinavxd/libredesk/internal/sla/models"
	"github.com/abhinavxd/libredesk/internal/template"
	"github.com/abhinavxd/libredesk/internal/user"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/alicebob/miniredis/v2"
	"github.com/jmoiron/sqlx"
)

// fakeInstagram stands in for the Instagram Graph and OAuth hosts.
type fakeInstagram struct {
	*httptest.Server
	mu           sync.Mutex
	calls        map[string]int // "METHOD path" -> count
	meUserID     string
	meUsername   string
	failSub      bool
	failExchange bool
	subDelay     time.Duration
	profile      string
	mediaStatus  int
	mediaBody    []byte
	sent         []map[string]any
}

func (f *fakeInstagram) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

func (f *fakeInstagram) snapshot() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]int, len(f.calls))
	for k, v := range f.calls {
		out[k] = v
	}
	return out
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
		delay, failSub, failExchange := f.subDelay, f.failSub, f.failExchange
		f.mu.Unlock()
		p := r.URL.Path
		switch {
		case r.Method == http.MethodPost && p == "/oauth/access_token" && failExchange:
			write(w, 400, `{"error_type":"OAuthException","code":400,"error_message":"Invalid authorization code"}`)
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
			w.Header().Set("Content-Type", "image/jpeg")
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
	app.rateLimit = ratelimit.New(app.redis, app.lo, "")
	app.consts.Store(&constants{AppBaseURL: "https://desk.example.com", MaxFileUploadSizeMB: 20})
	return app, db, mr, fake
}

// stubSLA and noopDispatcher stand in for the stores ingestion calls but these tests do not exercise.
type stubSLA struct{}

func (stubSLA) ApplySLA(time.Time, int, int, int) (slaModels.SLAPolicy, error) {
	return slaModels.SLAPolicy{}, nil
}
func (stubSLA) CreateNextResponseSLAEvent(int, int, int, int) (time.Time, error) {
	return time.Time{}, nil
}
func (stubSLA) SetLatestSLAEventMetAt(int, string) (time.Time, error) {
	return time.Time{}, sla.ErrLatestSLAEventNotFound
}
func (stubSLA) EvaluateConversationSLA(int) error { return nil }

// recordingWebhook keeps the events conversations trigger.
type recordingWebhook struct {
	mu     sync.Mutex
	events []wmodels.WebhookEvent
}

func (w *recordingWebhook) TriggerEvent(e wmodels.WebhookEvent, _ any) {
	w.mu.Lock()
	w.events = append(w.events, e)
	w.mu.Unlock()
}

func (w *recordingWebhook) HasSubscribers(wmodels.WebhookEvent) bool { return true }

func (w *recordingWebhook) TriggerWebhook(int, wmodels.WebhookEvent, any) {}

func (w *recordingWebhook) count(e wmodels.WebhookEvent) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, got := range w.events {
		if got == e {
			n++
		}
	}
	return n
}

// igWebhooks maps each test app to the webhook recorder its conversation manager triggers.
var igWebhooks sync.Map

func igWebhookOf(app *App) *recordingWebhook {
	v, _ := igWebhooks.Load(app)
	return v.(*recordingWebhook)
}

type noopDispatcher struct{}

func (noopDispatcher) Send(nmodels.Notification) ([]nmodels.DeliveryResult, error) { return nil, nil }

// withInstagramIngest wires what ingestion needs on top of newInstagramTestApp: users, media, the automation engine and the conversation manager.
func withInstagramIngest(t *testing.T, app *App, db *sqlx.DB) {
	t.Helper()
	var err error
	app.user, err = user.New(app.i18n, user.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	if err := user.CreateSystemUser(t.Context(), "", db); err != nil {
		t.Fatal(err)
	}
	system, err := app.user.GetSystemUser()
	if err != nil {
		t.Fatal(err)
	}
	store, err := fs.New(fs.Opts{
		UploadPath: t.TempDir(),
		UploadURI:  "/uploads",
		RootURL:    func() string { return "http://localhost:9010" },
		SigningKey: "test",
		Expiry:     time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	mediaMgr, err := media.New(media.Opts{Store: store, Lo: app.lo, DB: db, I18n: app.i18n, RootURL: func() string { return "http://localhost:9010" }})
	if err != nil {
		t.Fatal(err)
	}
	app.activityLog, err = activitylog.New(activitylog.Opts{DB: db, Lo: app.lo, I18n: app.i18n})
	if err != nil {
		t.Fatal(err)
	}
	engine, err := automation.New(automation.Opts{DB: db, Lo: app.lo, I18n: app.i18n})
	if err != nil {
		t.Fatal(err)
	}
	app.automation = engine
	tpls, err := template.New(app.lo, db, htmltemplate.New("web"), htmltemplate.New("email"), nil, app.i18n, "")
	if err != nil {
		t.Fatal(err)
	}
	hook := &recordingWebhook{}
	igWebhooks.Store(app, hook)
	t.Cleanup(func() { igWebhooks.Delete(app) })
	app.conversation, err = conversation.New(ws.NewHub(app.lo, nil), app.i18n, stubSLA{}, nil, nil, app.inbox, app.user, nil, mediaMgr, app.setting, nil,
		engine, tpls, hook, noopDispatcher{}, conversation.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	engine.SetConversationStore(app.conversation)
	engine.SetSystemUserID(system.ID)
	ctx, cancel := context.WithCancel(context.Background())
	go engine.Run(ctx, 1)
	t.Cleanup(cancel)

	prev, prevBlock := instagramMediaRetryDelay, instagramStreamBlock
	instagramMediaRetryDelay, instagramStreamBlock = 10*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { instagramMediaRetryDelay, instagramStreamBlock = prev, prevBlock })
}

func seedIngestInstagramInbox(t *testing.T, db *sqlx.DB, accountID string, enabled bool) int {
	t.Helper()
	var id int
	if err := db.Get(&id, `INSERT INTO inboxes (channel, name, "from", config, enabled)
		VALUES ('instagram', $1, '', $2, $3) RETURNING id`,
		"ig "+accountID, `{"instagram_id":"`+accountID+`","access_token":"LONG1"}`, enabled); err != nil {
		t.Fatal(err)
	}
	return id
}

func igMessage(mid, guest, text string, media ...instagram.ParsedMedia) instagram.ParsedEvent {
	return instagram.ParsedEvent{
		Kind: instagram.EventMessage, AccountID: "17841400000000001", GuestID: guest,
		MID: mid, Text: text, Media: media, Timestamp: time.Now(),
	}
}
