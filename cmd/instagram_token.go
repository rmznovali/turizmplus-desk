package main

import (
	"context"
	"encoding/json"
	"time"

	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/instagram"
)

const (
	instagramTokenRefreshInterval = 24 * time.Hour
	instagramTokenRefreshDelay    = 2 * time.Minute
	instagramTokenRefreshWindow   = 10 * 24 * time.Hour
	instagramTokenRefreshTimeout  = 30 * time.Second
)

// instagramTokenRefreshWorker renews Instagram keys that are close to expiring, once a day.
func instagramTokenRefreshWorker(ctx context.Context, app *App) {
	initial := time.NewTimer(instagramTokenRefreshDelay)
	defer initial.Stop()
	reload := func(id int) error { return reloadInbox(app, id) }
	select {
	case <-ctx.Done():
		return
	case <-initial.C:
		refreshInstagramTokens(ctx, app, reload)
	}

	ticker := time.NewTicker(instagramTokenRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refreshInstagramTokens(ctx, app, reload)
		}
	}
}

// refreshInstagramTokens renews the key of every enabled Instagram inbox with 10 days or less left.
// Keys that old are always more than 24 hours old, which Meta requires before a refresh.
// An expired key or a key Meta rejects flags the inbox. Any other Meta error keeps the old key
// and retries tomorrow.
func refreshInstagramTokens(ctx context.Context, app *App, reload func(int) error) {
	err := forEachEnabledInstagramInbox(app, func(rec imodels.Inbox, cfg instagramChannel.Config) bool {
		if ctx.Err() != nil {
			return false
		}
		refreshInstagramToken(ctx, app, rec, cfg, reload)
		return true
	})
	if err != nil {
		app.lo.Error("error listing inboxes for instagram key renewal", "error", err)
	}
}

func refreshInstagramToken(ctx context.Context, app *App, rec imodels.Inbox, cfg instagramChannel.Config, reload func(int) error) {
	if time.Until(cfg.TokenExpiresAt) > instagramTokenRefreshWindow {
		return
	}
	if instagramKeyExpired(cfg) {
		flagInstagramInbox(app, rec.ID, cfg.AccessToken, "instagram key expired, the account must be reconnected")
		return
	}

	callCtx, cancel := context.WithTimeout(ctx, instagramTokenRefreshTimeout)
	token, err := app.instagramClient.RefreshToken(callCtx, cfg.AccessToken)
	cancel()
	if err != nil {
		if instagram.IsAuthError(err) {
			flagInstagramInbox(app, rec.ID, cfg.AccessToken, "instagram rejected the key, the account must be reconnected")
		} else {
			app.lo.Warn("instagram key renewal failed, will retry", "inbox_id", rec.ID, "error", err)
		}
		return
	}

	// A refresh answer without a usable expiry would make the inbox look expired. Keep the old key.
	if !token.ExpiresAt.After(time.Now()) {
		app.lo.Warn("instagram key renewal returned no usable expiry, keeping the old key", "inbox_id", rec.ID)
		return
	}

	// Read the record again: the admin may have reconnected while Meta was answering, and the new key must not be overwritten.
	fresh, err := app.inbox.GetDBRecord(rec.ID)
	if err != nil {
		app.lo.Error("error reloading instagram inbox for key renewal", "inbox_id", rec.ID, "error", err)
		return
	}
	freshCfg, err := decodeInstagramConfig(fresh)
	if err != nil {
		app.lo.Error("error parsing instagram config for key renewal", "inbox_id", rec.ID, "error", err)
		return
	}
	if freshCfg.AccessToken != cfg.AccessToken {
		app.lo.Info("instagram key was replaced while renewing, keeping the new one", "inbox_id", rec.ID)
		return
	}

	// Keep any other stored fields as they are.
	var stored map[string]any
	if err := json.Unmarshal(fresh.Config, &stored); err != nil {
		app.lo.Error("error parsing instagram config for key renewal", "inbox_id", rec.ID, "error", err)
		return
	}
	stored["access_token"] = token.AccessToken
	stored["token_expires_at"] = token.ExpiresAt
	updated, err := json.Marshal(stored)
	if err != nil {
		app.lo.Error("error encoding renewed instagram key", "inbox_id", rec.ID, "error", err)
		return
	}
	if err := app.inbox.UpdateConfig(rec.ID, updated); err != nil {
		app.lo.Error("error saving renewed instagram key, the old key works until it expires", "inbox_id", rec.ID, "error", err)
		return
	}
	if err := reload(rec.ID); err != nil {
		app.lo.Error("error reloading instagram inbox after key renewal, the new key is saved", "inbox_id", rec.ID, "error", err)
	}
}

func instagramKeyExpired(cfg instagramChannel.Config) bool {
	return time.Now().After(cfg.TokenExpiresAt)
}

// instagramAuthFlag is what an Instagram inbox's auth flag holds: when it was raised and for which key.
// A reload clears the flag only once the key has changed.
type instagramAuthFlag struct {
	at    time.Time
	token string
}

// flagExpiredInstagramInboxes flags the inboxes whose key ran out while Desk was off, so Reconnect shows at once.
func flagExpiredInstagramInboxes(app *App) {
	err := forEachEnabledInstagramInbox(app, func(rec imodels.Inbox, cfg instagramChannel.Config) bool {
		if instagramKeyExpired(cfg) {
			flagInstagramInbox(app, rec.ID, cfg.AccessToken, "instagram key expired, the account must be reconnected")
		}
		return true
	})
	if err != nil {
		app.lo.Error("error listing inboxes for expired instagram keys", "error", err)
	}
}

// keepInstagramAuthFlag reports whether a reload should leave the inbox's flag alone: it is an Instagram flag and the key is still the rejected one.
func keepInstagramAuthFlag(app *App, inboxID int) bool {
	v, ok := app.inboxAuthErrors.Load(inboxID)
	if !ok {
		return false
	}
	flag, ok := v.(instagramAuthFlag)
	if !ok {
		return false
	}
	rec, err := app.inbox.GetDBRecord(inboxID)
	if err != nil {
		return false
	}
	cfg, err := decodeInstagramConfig(rec)
	return err == nil && cfg.AccessToken == flag.token
}

func flagInstagramInbox(app *App, inboxID int, token, msg string) {
	if _, flagged := app.inboxAuthErrors.LoadOrStore(inboxID, instagramAuthFlag{at: time.Now(), token: token}); !flagged {
		app.lo.Error(msg, "inbox_id", inboxID)
	}
}

// makeInstagramAuthErrorHook flags the matching inbox when Meta rejects its key.
func makeInstagramAuthErrorHook(app *App) func(acc instagram.Account) {
	return func(acc instagram.Account) {
		_ = forEachInstagramInbox(app, true, func(rec imodels.Inbox, cfg instagramChannel.Config) bool {
			if cfg.InstagramID != acc.InstagramID {
				return true
			}
			flagInstagramInbox(app, rec.ID, cfg.AccessToken, "instagram key rejected by meta, sends will fail until the account is reconnected")
			return false
		})
	}
}
