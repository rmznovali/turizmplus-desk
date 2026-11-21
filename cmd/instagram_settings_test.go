package main

import (
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/setting"
	"github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestInstagramURLs(t *testing.T) {
	if got := instagramWebhookURL("https://desk.example.com/"); got != "https://desk.example.com/webhooks/instagram" {
		t.Fatal(got)
	}
	if got := instagramRedirectURL("https://desk.example.com"); got != "https://desk.example.com/api/v1/inboxes/instagram/callback" {
		t.Fatal(got)
	}
}

func TestMaskAndMergeInstagramSettings(t *testing.T) {
	cur := models.InstagramSettings{AppID: "111", AppSecret: "S1", WebhookVerifyToken: "V1"}
	m := maskInstagramSettings(cur)
	if m.AppID != "111" || m.AppSecret != strings.Repeat("•", 10) || m.WebhookVerifyToken != strings.Repeat("•", 10) {
		t.Fatalf("%+v", m)
	}
	if got := maskInstagramSettings(models.InstagramSettings{}); got.AppSecret != "" {
		t.Fatal("empty secret must stay empty")
	}
	got := mergeInstagramSettings(cur, models.InstagramSettings{AppID: " 222 ", AppSecret: "", WebhookVerifyToken: strings.Repeat("•", 10)})
	if got != (models.InstagramSettings{AppID: "222", AppSecret: "S1", WebhookVerifyToken: "V1"}) {
		t.Fatalf("%+v", got)
	}
	got = mergeInstagramSettings(cur, models.InstagramSettings{AppID: "222", AppSecret: "S2", WebhookVerifyToken: "V2-long-enough-token"})
	if got != (models.InstagramSettings{AppID: "222", AppSecret: "S2", WebhookVerifyToken: "V2-long-enough-token"}) {
		t.Fatalf("a new secret must replace the stored one: %+v", got)
	}
}

func TestValidateInstagramSettings(t *testing.T) {
	long := strings.Repeat("v", minInstagramVerifyTokenLen)
	for _, tc := range []struct {
		name  string
		req   models.InstagramSettings
		want  string
		appID string
	}{
		{"letters in app id", models.InstagramSettings{AppID: "abc"}, "admin.instagram.appID.invalid", ""},
		{"app id is trimmed", models.InstagramSettings{AppID: " 123 "}, "", "123"},
		{"short token", models.InstagramSettings{AppID: "123", WebhookVerifyToken: "short"}, "admin.instagram.verifyToken.tooShort", ""},
		{"masked token", models.InstagramSettings{AppID: "123", WebhookVerifyToken: strings.Repeat("•", 10)}, "", "123"},
		{"empty everything", models.InstagramSettings{}, "", ""},
		{"long token", models.InstagramSettings{AppID: "123", WebhookVerifyToken: long}, "", "123"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req
			if got := validateInstagramSettings(&req); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.want == "" && req.AppID != tc.appID {
				t.Fatalf("app id = %q, want %q", req.AppID, tc.appID)
			}
		})
	}
}

func TestInstagramSecretsEncryptedAtRest(t *testing.T) {
	db := testutil.NewDB(t, "cmd_instagram_settings")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	s, err := setting.New(setting.Opts{DB: db, Lo: &lo, EncryptionKey: "0123456789abcdef0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(models.InstagramSettings{AppID: "111", AppSecret: "S1", WebhookVerifyToken: "V1"}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"instagram.app_secret", "instagram.webhook_verify_token"} {
		var raw string
		if err := db.Get(&raw, `SELECT value #>> '{}' FROM settings WHERE key = $1`, key); err != nil {
			t.Fatal(err)
		}
		if raw == "S1" || raw == "V1" || !crypto.IsEncrypted(raw) {
			t.Fatalf("%s stored as %q", key, raw)
		}
	}
	app := &App{setting: s}
	got, err := loadInstagramSettings(app)
	if err != nil || got.AppSecret != "S1" || got.WebhookVerifyToken != "V1" {
		t.Fatalf("%+v %v", got, err)
	}
}
