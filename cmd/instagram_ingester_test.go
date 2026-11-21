package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/ratelimit"
	"github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/abhinavxd/libredesk/internal/streamqueue"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func igSign(body, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func igVerifyRequest(app *App, query url.Values) *fastglue.Request {
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.SetRequestURI("/webhooks/instagram?" + query.Encode())
	return &fastglue.Request{RequestCtx: ctx, Context: app}
}

func igEventRequest(app *App, body, signature string) *fastglue.Request {
	// Init gives the context the server state that redis calls read through ctx.Done.
	ctx := &fasthttp.RequestCtx{}
	ctx.Init(&fasthttp.Request{}, nil, nil)
	ctx.Request.SetBodyString(body)
	if signature != "" {
		ctx.Request.Header.Set("X-Hub-Signature-256", signature)
	}
	return &fastglue.Request{RequestCtx: ctx, Context: app}
}

func TestInstagramWebhookVerify(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	cases := []struct {
		name  string
		query url.Values
		code  int
		body  string
	}{
		{"ok", url.Values{"hub.mode": {"subscribe"}, "hub.verify_token": {"VERIFY1"}, "hub.challenge": {"C123"}}, 200, "C123"},
		{"wrong token", url.Values{"hub.mode": {"subscribe"}, "hub.verify_token": {"WRONG"}, "hub.challenge": {"C123"}}, 403, ""},
		{"wrong mode", url.Values{"hub.mode": {"unsubscribe"}, "hub.verify_token": {"VERIFY1"}, "hub.challenge": {"C123"}}, 400, ""},
	}
	for _, c := range cases {
		r := igVerifyRequest(app, c.query)
		if err := handleInstagramWebhookVerify(r); err != nil {
			t.Fatal(err)
		}
		if got := r.RequestCtx.Response.StatusCode(); got != c.code {
			t.Fatalf("%s: status %d, want %d", c.name, got, c.code)
		}
		if c.body != "" && string(r.RequestCtx.Response.Body()) != c.body {
			t.Fatalf("%s: body %q", c.name, r.RequestCtx.Response.Body())
		}
	}
}

func TestInstagramWebhookEventSignature(t *testing.T) {
	app, db, mr, _ := newInstagramTestApp(t)
	seedIngestInstagramInbox(t, db, igAccount, true)
	body := `{"object":"instagram","entry":[]}`

	// A stored ingester that never runs, so no consumer can ack the entry before it is inspected.
	ing, err := newInstagramIngester(app)
	if err != nil {
		t.Fatal(err)
	}
	app.instagramIngester.Store(ing)
	t.Cleanup(ing.Close)

	r := igEventRequest(app, body, igSign(body, "SECRET1"))
	if err := handleInstagramWebhookEvent(r); err != nil {
		t.Fatal(err)
	}
	if got := r.RequestCtx.Response.StatusCode(); got != 200 {
		t.Fatalf("status %d: %s", got, r.RequestCtx.Response.Body())
	}
	entries, err := mr.Stream(instagramStream)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
	var payload string
	for i := 0; i+1 < len(entries[0].Values); i += 2 {
		if entries[0].Values[i] == "payload" {
			payload = entries[0].Values[i+1]
		}
	}
	var job instagramJob
	if err := json.Unmarshal([]byte(payload), &job); err != nil || string(job.Body) != body {
		t.Fatalf("job body %q (err %v), want %q", job.Body, err, body)
	}

	r = igEventRequest(app, body, igSign(body, "OTHER"))
	if err := handleInstagramWebhookEvent(r); err != nil {
		t.Fatal(err)
	}
	if got := r.RequestCtx.Response.StatusCode(); got != 403 {
		t.Fatalf("bad signature: status %d", got)
	}
	r = igEventRequest(app, body, "")
	_ = handleInstagramWebhookEvent(r)
	if got := r.RequestCtx.Response.StatusCode(); got != 403 {
		t.Fatalf("missing signature: status %d", got)
	}
	if entries, _ := mr.Stream(instagramStream); len(entries) != 1 {
		t.Fatalf("a rejected request was enqueued: %d entries", len(entries))
	}
}

// An account with no enabled inbox gets 200 so Meta does not retry; the event is dropped.
func TestInstagramWebhookEventWithoutInboxIsDropped(t *testing.T) {
	app, _, mr, _ := newInstagramTestApp(t)
	body := `{"object":"instagram","entry":[]}`
	r := igEventRequest(app, body, igSign(body, "SECRET1"))
	if err := handleInstagramWebhookEvent(r); err != nil {
		t.Fatal(err)
	}
	if got := r.RequestCtx.Response.StatusCode(); got != 200 {
		t.Fatalf("status %d", got)
	}
	if mr.Exists(instagramStream) {
		t.Fatal("nothing should be enqueued without an instagram inbox")
	}
}

func TestInstagramWebhookEventRedisDown(t *testing.T) {
	app, db, _ := testInboxAppWithRedis(t, "")
	s, _, _, _ := newInstagramTestApp(t)
	app.setting, app.db = s.setting, db
	seedIngestInstagramInbox(t, db, igAccount, true)
	body := `{"object":"instagram","entry":[]}`
	r := igEventRequest(app, body, igSign(body, "SECRET1"))
	if err := handleInstagramWebhookEvent(r); err != nil {
		t.Fatal(err)
	}
	if got := r.RequestCtx.Response.StatusCode(); got != 503 {
		t.Fatalf("status %d, want 503", got)
	}
}

func TestInstagramIngesterStaysOffWithoutInstagramInbox(t *testing.T) {
	app, db, _ := testInboxAppWithRedis(t, "")
	if _, err := db.Exec(`INSERT INTO inboxes (channel, config, "name", enabled, "from")
		VALUES ('email', '{}'::jsonb, 'mail', true, 'a@b.test')`); err != nil {
		t.Fatal(err)
	}
	if err := ensureInstagramIngester(app); err != nil {
		t.Fatalf("must boot with redis down: %v", err)
	}
	if app.igIngester() != nil {
		t.Fatal("expected no ingester without an instagram inbox")
	}
}

func TestInstagramIngesterStartsForInstagramInbox(t *testing.T) {
	app, db, mr := testInboxAppWithRedis(t, "live")
	if err := ensureInstagramIngester(app); err != nil || app.igIngester() != nil {
		t.Fatalf("err=%v ingester=%v", err, app.igIngester())
	}
	seedIngestInstagramInbox(t, db, igAccount, true)
	if err := ensureInstagramIngester(app); err != nil {
		t.Fatal(err)
	}
	started := app.igIngester()
	if started == nil {
		t.Fatal("expected the ingester to start")
	}
	t.Cleanup(started.Close)
	if !mr.Exists(instagramStream) {
		t.Fatal("expected the durable stream")
	}
	if err := ensureInstagramIngester(app); err != nil || app.igIngester() != started {
		t.Fatal("a second call replaced the running ingester")
	}
}

func TestInstagramHandleDropsUnusableJobs(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	h := (&InstagramIngester{}).handle(app)
	if err := h(t.Context(), []byte("not json")); err != nil {
		t.Fatalf("undecodable job: %v", err)
	}
}

// An unparseable webhook body can never succeed, so it must go to the dead-letter stream, not vanish.
func TestInstagramHandleDeadLettersUnparseablePayload(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	h := (&InstagramIngester{}).handle(app)
	err := h(t.Context(), []byte(`{"body":"\"x\""}`))
	if !errors.Is(err, streamqueue.ErrPermanent) {
		t.Fatalf("err = %v, want streamqueue.ErrPermanent", err)
	}
}

// A signed body for another Meta object is not ours: drop it with one warning, never dead-letter it.
func TestInstagramHandleDropsOtherObjects(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	var buf bytes.Buffer
	lo := logf.New(logf.Opts{Level: logf.WarnLevel, Writer: &buf})
	app.lo = &lo
	h := (&InstagramIngester{}).handle(app)
	if err := h(t.Context(), []byte(`{"body":{"object":"page","entry":[]}}`)); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if n := strings.Count(buf.String(), "level=warn"); n != 1 || strings.Contains(buf.String(), "level=error") {
		t.Fatalf("log:\n%s", buf.String())
	}
	// A body that claims object=instagram but does not parse still goes to the dead-letter stream.
	err := h(t.Context(), []byte(`{"body":{"object":"instagram","entry":"x"}}`))
	if !errors.Is(err, streamqueue.ErrPermanent) {
		t.Fatalf("err = %v, want streamqueue.ErrPermanent", err)
	}
}

func igTestPayload(mid string, media string) string {
	return `{"object":"instagram","entry":[{"id":"` + igAccount + `","time":1,"messaging":[{"sender":{"id":"IGSID1"},"recipient":{"id":"` + igAccount + `"},"timestamp":1763700000000,"message":{"mid":"` + mid + `","text":"hello"` + media + `}}]}]}`
}

func TestInstagramIngesterProcessesEnqueuedMessage(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	ing, err := newInstagramIngester(app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ing.Close)
	// Enqueue first: miniredis does not wake a blocked read on a new entry, so a worker started earlier waits out its 5s block.
	if err := ing.Enqueue([]byte(igTestPayload("mid.q1", ""))); err != nil {
		t.Fatal(err)
	}
	go ing.Run()
	deadline := time.Now().Add(5 * time.Second)
	for igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE type = 'incoming' AND source_id = 'mid.q1'`) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("message was not ingested within 5s")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// On the queue's last attempt a media download that keeps failing must still store the guest's message.
func TestInstagramMediaFailureStoresPlaceholderOnLastAttempt(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	seedIngestInstagramInbox(t, db, igAccount, true)
	fake.mediaStatus = 500
	payload, err := instagram.ParsePayload([]byte(igTestPayload("mid.last", `,"attachments":[{"type":"image","payload":{"url":"`+fake.URL+`/media/a.jpg"}}]`)))
	if err != nil {
		t.Fatal(err)
	}

	if err := processInstagramPayload(t.Context(), app, payload); err == nil {
		t.Fatal("a non-final attempt must fail so the queue retries")
	}
	if igCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE source_id = 'mid.last'`) != 0 {
		t.Fatal("nothing should be stored before the last attempt")
	}

	if err := processInstagramPayload(streamqueue.WithLastAttempt(t.Context()), app, payload); err != nil {
		t.Fatal(err)
	}
	_, content, _ := igMessageRow(t, db, "mid.last")
	if content != "hello\n[image]" {
		t.Fatalf("content=%q", content)
	}
}

// Only posts that fail the signature count towards the limit, so Meta's own deliveries are never refused.
func TestInstagramBadSignatureIsRateLimitedButMetaIsNot(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	seedIngestInstagramInbox(t, db, igAccount, true)
	app.rateLimit.AddRule(ratelimit.Rule{Name: instagramBadSignatureRule, Enabled: true, RequestsPerMinute: 2})
	ing, err := newInstagramIngester(app)
	if err != nil {
		t.Fatal(err)
	}
	app.instagramIngester.Store(ing)
	t.Cleanup(ing.Close)
	body := `{"object":"instagram","entry":[]}`
	var codes []int
	for range 4 {
		r := igEventRequest(app, body, igSign(body, "WRONG"))
		_ = handleInstagramWebhookEvent(r)
		codes = append(codes, r.RequestCtx.Response.StatusCode())
	}
	if codes[0] != 403 || codes[1] != 403 || codes[2] != 429 || codes[3] != 429 {
		t.Fatalf("status codes %v, want 403 403 429 429", codes)
	}
	for range 5 {
		r := igEventRequest(app, body, igSign(body, "SECRET1"))
		if err := handleInstagramWebhookEvent(r); err != nil {
			t.Fatal(err)
		}
		if got := r.RequestCtx.Response.StatusCode(); got != 200 {
			t.Fatalf("a signed delivery got status %d", got)
		}
	}
}

func TestInstagramWebhookSettingsAreCached(t *testing.T) {
	app, _, _, _ := newInstagramTestApp(t)
	first, err := app.instagramCache.appSettings(app)
	if err != nil || first.AppSecret != "SECRET1" {
		t.Fatalf("%+v %v", first, err)
	}
	if err := app.setting.Update(models.InstagramSettings{AppID: "APP1", AppSecret: "SECRET2", WebhookVerifyToken: "VERIFY1"}); err != nil {
		t.Fatal(err)
	}
	if cached, _ := app.instagramCache.appSettings(app); cached.AppSecret != "SECRET1" {
		t.Fatalf("the second read hit the database: %+v", cached)
	}
	app.instagramCache.resetSettings()
	if fresh, _ := app.instagramCache.appSettings(app); fresh.AppSecret != "SECRET2" {
		t.Fatalf("a reset must reload: %+v", fresh)
	}
}

func TestInstagramInboxLookupIsCachedAndReset(t *testing.T) {
	app, db, _, _ := newInstagramTestApp(t)
	if _, _, err := resolveInstagramInbox(app, igAccount); !errors.Is(err, errNoEnabledInstagramInbox) {
		t.Fatalf("err = %v", err)
	}
	// An empty answer is not kept: a new inbox must be noticed at once.
	id := seedIngestInstagramInbox(t, db, igAccount, true)
	if rec, _, err := resolveInstagramInbox(app, igAccount); err != nil || rec.ID != id {
		t.Fatalf("rec=%d err=%v", rec.ID, err)
	}
	db.MustExec(`UPDATE inboxes SET enabled = false WHERE id = $1`, id)
	if _, _, err := resolveInstagramInbox(app, igAccount); err != nil {
		t.Fatalf("the lookup was not cached: %v", err)
	}
	app.instagramCache.resetInboxes()
	if _, _, err := resolveInstagramInbox(app, igAccount); !errors.Is(err, errNoEnabledInstagramInbox) {
		t.Fatalf("a reset must reload: %v", err)
	}
}
