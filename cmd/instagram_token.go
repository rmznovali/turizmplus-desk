package main

import (
	"context"
	"encoding/json"
	"time"

	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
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
	inboxes, err := app.inbox.GetAll()
	if err != nil {
		app.lo.Error("error listing inboxes for instagram key renewal", "error", err)
		return
	}
	for _, rec := range inboxes {
		if rec.Channel != instagramChannel.ChannelInstagram || !rec.Enabled {
			continue
		}
		var cfg instagramChannel.Config
		if err := json.Unmarshal(rec.Config, &cfg); err != nil {
			app.lo.Error("error parsing instagram config for key renewal", "inbox_id", rec.ID, "error", err)
			continue
		}
		if time.Until(cfg.TokenExpiresAt) > instagramTokenRefreshWindow {
			continue
		}
		if time.Now().After(cfg.TokenExpiresAt) {
			flagInstagramInbox(app, rec.ID, "instagram key expired, the account must be reconnected")
			continue
		}

		callCtx, cancel := context.WithTimeout(ctx, instagramTokenRefreshTimeout)
		token, err := app.instagramClient.RefreshToken(callCtx, cfg.AccessToken)
		cancel()
		if err != nil {
			if instagram.IsAuthError(err) {
				flagInstagramInbox(app, rec.ID, "instagram rejected the key, the account must be reconnected")
			} else {
				app.lo.Warn("instagram key renewal failed, will retry", "inbox_id", rec.ID, "error", err)
			}
			continue
		}

		// A refresh answer without a usable expiry would make the inbox look expired. Keep the old key.
		if !token.ExpiresAt.After(time.Now()) {
			app.lo.Warn("instagram key renewal returned no usable expiry, keeping the old key", "inbox_id", rec.ID)
			continue
		}

		// Keep any other stored fields as they are.
		var stored map[string]any
		if err := json.Unmarshal(rec.Config, &stored); err != nil {
			app.lo.Error("error parsing instagram config for key renewal", "inbox_id", rec.ID, "error", err)
			continue
		}
		stored["access_token"] = token.AccessToken
		stored["token_expires_at"] = token.ExpiresAt
		updated, err := json.Marshal(stored)
		if err != nil {
			app.lo.Error("error encoding renewed instagram key", "inbox_id", rec.ID, "error", err)
			continue
		}
		if err := app.inbox.UpdateConfig(rec.ID, updated); err != nil {
			app.lo.Error("error saving renewed instagram key, the old key works until it expires", "inbox_id", rec.ID, "error", err)
			continue
		}
		if err := reload(rec.ID); err != nil {
			app.lo.Error("error reloading instagram inbox after key renewal, the new key is saved", "inbox_id", rec.ID, "error", err)
		}
	}
}

func flagInstagramInbox(app *App, inboxID int, msg string) {
	if _, flagged := app.inboxAuthErrors.LoadOrStore(inboxID, time.Now()); !flagged {
		app.lo.Error(msg, "inbox_id", inboxID)
	}
}

// makeInstagramAuthErrorHook flags the matching inbox when Meta rejects its key.
func makeInstagramAuthErrorHook(app *App) func(acc instagram.Account) {
	return func(acc instagram.Account) {
		inboxes, err := app.inbox.GetAll()
		if err != nil {
			return
		}
		for _, rec := range inboxes {
			if rec.Channel != instagramChannel.ChannelInstagram {
				continue
			}
			var cfg instagramChannel.Config
			if err := json.Unmarshal(rec.Config, &cfg); err != nil || cfg.InstagramID != acc.InstagramID {
				continue
			}
			flagInstagramInbox(app, rec.ID, "instagram key rejected by meta, sends will fail until the account is reconnected")
			return
		}
	}
}
