package main

import (
	"context"
	"encoding/json"
	"errors"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const (
	instagramOAuthTTL     = 15 * time.Minute
	instagramCallTimeout  = 30 * time.Second
	instagramInboxesPath  = "/admin/inboxes"
	instagramProviderName = "instagram"
)

// instagramConnectLocks serializes connects per Instagram account so two admins cannot create two inboxes for it.
var instagramConnectLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)}

var errInstagramNotConfigured = errors.New("instagram app is not configured")

func instagramRedirect(query string) string { return instagramInboxesPath + "?" + query }

func handleInstagramConnectStatus(r *fastglue.Request) error {
	app := r.Context.(*App)
	s, err := loadInstagramSettings(app)
	if err != nil {
		app.lo.Error("error loading instagram settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	return r.SendEnvelope(map[string]bool{"configured": s.AppID != "" && s.AppSecret != ""})
}

func handleInstagramAuthorize(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req struct {
			FlowType string `json:"flow_type"`
			InboxID  int    `json:"inbox_id"`
		}
	)
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if req.FlowType != FlowTypeNewInbox && req.FlowType != FlowTypeReconnect {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	authURL, err := startInstagramConnect(app, req.FlowType, req.InboxID)
	if err != nil {
		app.lo.Error("error starting instagram connect", "error", err)
		if errors.Is(err, errInstagramNotConfigured) {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("admin.inbox.instagram.error.notConfigured"), nil, envelope.InputError)
		}
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}
	return r.SendEnvelope(authURL)
}

// startInstagramConnect stores the one-time state and returns the Instagram authorize URL.
func startInstagramConnect(app *App, flowType string, inboxID int) (string, error) {
	s, err := loadInstagramSettings(app)
	if err != nil {
		return "", err
	}
	if s.AppID == "" || s.AppSecret == "" {
		return "", errInstagramNotConfigured
	}
	state, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		return "", err
	}
	redirectURI := instagramRedirectURL(app.consts.Load().(*constants).AppBaseURL)
	key := "inbox_oauth:" + state
	pipe := app.redis.TxPipeline()
	pipe.HSet(ctx, key, map[string]any{
		"provider":     instagramProviderName,
		"redirect_uri": redirectURI,
		"flow_type":    flowType,
		"inbox_id":     inboxID,
	})
	pipe.Expire(ctx, key, instagramOAuthTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", err
	}
	return app.instagramClient.AuthorizeURL(s.AppID, redirectURI, state), nil
}

func handleInstagramCallback(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		code  = string(r.RequestCtx.QueryArgs().Peek("code"))
		state = string(r.RequestCtx.QueryArgs().Peek("state"))
	)
	if state == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if code == "" {
		app.lo.Warn("instagram authorization failed",
			"error", string(r.RequestCtx.QueryArgs().Peek("error")),
			"description", string(r.RequestCtx.QueryArgs().Peek("error_description")))
	}
	path, err := connectInstagramAccount(r.RequestCtx, app, state, code, func(id int) error { return reloadInbox(app, id) })
	if err != nil {
		app.lo.Warn("instagram callback rejected", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	return r.Redirect(path, fasthttp.StatusFound, nil, "")
}

// connectInstagramAccount finishes the connect flow and returns the path to redirect to.
// A non-nil error means the state was invalid or expired.
func connectInstagramAccount(ctx context.Context, app *App, state, code string, reload func(int) error) (string, error) {
	key := "inbox_oauth:" + state
	data, err := app.redis.HGetAll(ctx, key).Result()
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("state is invalid or expired")
	}
	// Del reports how many keys it removed: a second callback with the same state removes none and is rejected.
	if n, err := app.redis.Del(ctx, key).Result(); err != nil {
		return "", err
	} else if n == 0 {
		return "", errors.New("state is invalid or expired")
	}
	if data["provider"] != instagramProviderName {
		return "", errors.New("state belongs to another provider")
	}
	if code == "" {
		return instagramRedirect("error=oauth_denied"), nil
	}

	s, err := loadInstagramSettings(app)
	if err != nil {
		app.lo.Error("error loading instagram settings", "error", err)
		return instagramRedirect("error=token_exchange_failed"), nil
	}
	ctx, cancel := context.WithTimeout(ctx, instagramCallTimeout)
	defer cancel()
	short, err := app.instagramClient.ExchangeCode(ctx, s.AppID, s.AppSecret, data["redirect_uri"], code)
	if err != nil {
		app.lo.Error("error exchanging instagram code", "error", err)
		return instagramRedirect("error=token_exchange_failed"), nil
	}
	long, err := app.instagramClient.ExchangeLongLived(ctx, s.AppSecret, short)
	if err != nil {
		app.lo.Error("error exchanging instagram token", "error", err)
		return instagramRedirect("error=token_exchange_failed"), nil
	}
	profile, err := app.instagramClient.GetMe(ctx, long.AccessToken)
	if err != nil || profile.UserID == "" {
		app.lo.Error("error loading instagram profile", "error", err)
		return instagramRedirect("error=token_exchange_failed"), nil
	}

	defer instagramConnectLocks.lock(profile.UserID)()

	existing, err := app.inbox.GetAll()
	if err != nil {
		app.lo.Error("error listing inboxes", "error", err)
		return instagramRedirect("error=inbox_creation_failed"), nil
	}
	var sameAccount, target *imodels.Inbox
	for i, in := range existing {
		if in.Channel != instagramChannel.ChannelInstagram {
			continue
		}
		if instagramIDOf(in) == profile.UserID {
			sameAccount = &existing[i]
		}
	}
	flowType := data["flow_type"]
	if flowType == FlowTypeReconnect {
		for i, in := range existing {
			if strconv.Itoa(in.ID) == data["inbox_id"] {
				target = &existing[i]
				break
			}
		}
		if target == nil {
			return instagramRedirect("error=inbox_not_found"), nil
		}
		if target.Channel != instagramChannel.ChannelInstagram || instagramIDOf(*target) != profile.UserID {
			return instagramRedirect("error=instagram_account_mismatch"), nil
		}
	} else if sameAccount != nil {
		return instagramRedirect("error=instagram_already_connected"), nil
	}

	cfg, err := json.Marshal(map[string]any{
		"instagram_id":     profile.UserID,
		"username":         profile.Username,
		"access_token":     long.AccessToken,
		"token_expires_at": long.ExpiresAt,
	})
	if err != nil {
		return instagramRedirect("error=inbox_creation_failed"), nil
	}

	acc := instagram.Account{InstagramID: profile.UserID, AccessToken: long.AccessToken}
	if err := app.instagramClient.Subscribe(ctx, acc); err != nil {
		app.lo.Error("error subscribing instagram account", "instagram_id", profile.UserID, "error", err)
		return instagramRedirect("error=instagram_subscribe_failed"), nil
	}
	unsubscribe := func() {
		uctx, ucancel := context.WithTimeout(context.Background(), instagramCallTimeout)
		defer ucancel()
		if err := app.instagramClient.Unsubscribe(uctx, acc); err != nil {
			app.lo.Error("error unsubscribing instagram account after failed save", "instagram_id", profile.UserID, "error", err)
		}
	}

	if target != nil {
		if err := app.inbox.UpdateConfig(target.ID, cfg); err != nil {
			app.lo.Error("error saving reconnected instagram inbox", "inbox_id", target.ID, "error", err)
			return instagramRedirect("error=inbox_creation_failed"), nil
		}
		if err := reload(target.ID); err != nil {
			app.lo.Error("error reloading instagram inbox", "inbox_id", target.ID, "error", err)
		}
		return instagramRedirect("success=instagram_reconnected"), nil
	}

	created, err := app.inbox.Create(imodels.Inbox{
		Name:    "@" + profile.Username,
		Channel: instagramChannel.ChannelInstagram,
		Enabled: true,
		From:    "",
		Config:  cfg,
	})
	if err != nil {
		app.lo.Error("error creating instagram inbox", "error", err)
		unsubscribe()
		return instagramRedirect("error=inbox_creation_failed"), nil
	}
	if err := reload(created.ID); err != nil {
		app.lo.Error("error reloading instagram inbox", "inbox_id", created.ID, "error", err)
	}
	return instagramRedirect("success=instagram_connected"), nil
}

func instagramIDOf(in imodels.Inbox) string {
	var c struct {
		InstagramID string `json:"instagram_id"`
	}
	_ = json.Unmarshal(in.Config, &c)
	return c.InstagramID
}

// unsubscribeInstagramAfterDelete stops message delivery for a deleted inbox's account. Best effort.
func unsubscribeInstagramAfterDelete(app *App, deleted imodels.Inbox) {
	defer func() {
		if r := recover(); r != nil {
			app.lo.Error("recovered from panic in instagram unsubscribe", "inbox_id", deleted.ID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	var c instagramChannel.Config
	if err := json.Unmarshal(deleted.Config, &c); err != nil || c.InstagramID == "" || c.AccessToken == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), instagramCallTimeout)
	defer cancel()
	if err := app.instagramClient.Unsubscribe(ctx, c.Account()); err != nil {
		app.lo.Error("error unsubscribing instagram account after delete", "inbox_id", deleted.ID, "error", err)
	}
}
