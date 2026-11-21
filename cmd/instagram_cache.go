package main

import (
	"sync"
	"time"

	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/setting/models"
)

// instagramCacheTTL bounds how long the webhook path trusts what it read. Saving the settings or reloading an inbox clears it at once.
const instagramCacheTTL = 30 * time.Second

type instagramInboxEntry struct {
	rec imodels.Inbox
	cfg instagramChannel.Config
}

// instagramCache keeps what every webhook post needs, so a delivery costs no database read and no decryption.
type instagramCache struct {
	mu         sync.Mutex
	settings   models.InstagramSettings
	settingsAt time.Time
	inboxes    []instagramInboxEntry
	inboxesAt  time.Time
}

// appSettings returns the decrypted install-wide Instagram app settings.
func (c *instagramCache) appSettings(app *App) (models.InstagramSettings, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.settingsAt.IsZero() && time.Since(c.settingsAt) < instagramCacheTTL {
		return c.settings, nil
	}
	s, err := loadInstagramSettings(app)
	if err != nil {
		return s, err
	}
	c.settings, c.settingsAt = s, time.Now()
	return s, nil
}

// enabledInboxes returns the enabled Instagram inboxes. An empty answer is not kept: an install without one must notice a new inbox at once.
func (c *instagramCache) enabledInboxes(app *App) ([]instagramInboxEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.inboxesAt.IsZero() && time.Since(c.inboxesAt) < instagramCacheTTL {
		return c.inboxes, nil
	}
	var entries []instagramInboxEntry
	if err := forEachEnabledInstagramInbox(app, func(rec imodels.Inbox, cfg instagramChannel.Config) bool {
		entries = append(entries, instagramInboxEntry{rec, cfg})
		return true
	}); err != nil {
		return nil, err
	}
	if len(entries) > 0 {
		c.inboxes, c.inboxesAt = entries, time.Now()
	}
	return entries, nil
}

func (c *instagramCache) resetSettings() {
	c.mu.Lock()
	c.settingsAt = time.Time{}
	c.mu.Unlock()
}

func (c *instagramCache) resetInboxes() {
	c.mu.Lock()
	c.inboxesAt = time.Time{}
	c.mu.Unlock()
}
