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
}

func TestInstagramSecretsEncryptedAtRest(t *testing.T) {
	db := testutil.NewDB(t, "cmd_instagram_settings")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	s, _ := setting.New(setting.Opts{DB: db, Lo: &lo, EncryptionKey: "0123456789abcdef0123456789abcdef"})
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
