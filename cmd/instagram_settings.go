package main

import (
	"encoding/json"
	"strings"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const minInstagramVerifyTokenLen = 16

func instagramWebhookURL(root string) string {
	return strings.TrimRight(root, "/") + "/webhooks/instagram"
}

func instagramRedirectURL(root string) string {
	return strings.TrimRight(root, "/") + "/api/v1/inboxes/instagram/callback"
}

// loadInstagramSettings returns the install-wide Instagram app settings with secrets decrypted.
func loadInstagramSettings(app *App) (models.InstagramSettings, error) {
	var s models.InstagramSettings
	out, err := app.setting.GetByPrefix("instagram.")
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(out, &s); err != nil {
		return s, err
	}
	return s, nil
}

// maskInstagramSettings replaces non-empty secrets with the password dummy.
func maskInstagramSettings(s models.InstagramSettings) models.InstagramSettings {
	mask := strings.Repeat(stringutil.PasswordDummy, 10)
	if s.AppSecret != "" {
		s.AppSecret = mask
	}
	if s.WebhookVerifyToken != "" {
		s.WebhookVerifyToken = mask
	}
	return s
}

// mergeInstagramSettings keeps the current secret when the request sends it empty or masked.
func mergeInstagramSettings(cur, req models.InstagramSettings) models.InstagramSettings {
	req.AppID = strings.TrimSpace(req.AppID)
	if req.AppSecret == "" || strings.Contains(req.AppSecret, stringutil.PasswordDummy) {
		req.AppSecret = cur.AppSecret
	}
	if req.WebhookVerifyToken == "" || strings.Contains(req.WebhookVerifyToken, stringutil.PasswordDummy) {
		req.WebhookVerifyToken = cur.WebhookVerifyToken
	}
	return req
}

// validateInstagramSettings trims the app id and returns the i18n key of the first problem, or "".
func validateInstagramSettings(req *models.InstagramSettings) string {
	req.AppID = strings.TrimSpace(req.AppID)
	for _, c := range req.AppID {
		if c < '0' || c > '9' {
			return "admin.instagram.appID.invalid"
		}
	}
	if req.WebhookVerifyToken != "" && !strings.Contains(req.WebhookVerifyToken, stringutil.PasswordDummy) && len(req.WebhookVerifyToken) < minInstagramVerifyTokenLen {
		return "admin.instagram.verifyToken.tooShort"
	}
	return ""
}

func handleGetInstagramSettings(r *fastglue.Request) error {
	app := r.Context.(*App)
	s, err := loadInstagramSettings(app)
	if err != nil {
		app.lo.Error("error loading instagram settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	root := app.consts.Load().(*constants).AppBaseURL
	m := maskInstagramSettings(s)
	return r.SendEnvelope(map[string]any{
		"instagram.app_id":               m.AppID,
		"instagram.app_secret":           m.AppSecret,
		"instagram.webhook_verify_token": m.WebhookVerifyToken,
		"webhook_url":                    instagramWebhookURL(root),
		"redirect_url":                   instagramRedirectURL(root),
	})
}

func handleUpdateInstagramSettings(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req models.InstagramSettings
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	if key := validateInstagramSettings(&req); key != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T(key), nil, envelope.InputError)
	}
	cur, err := loadInstagramSettings(app)
	if err != nil {
		app.lo.Error("error loading instagram settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	if err := app.setting.Update(mergeInstagramSettings(cur, req)); err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.instagramCache.resetSettings()
	return r.SendEnvelope(true)
}
