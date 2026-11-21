package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_TP1 adds the instagram channel and the install-wide Instagram app settings.
func V2_10_0_RC3_TP1(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	// ADD VALUE cannot share a transaction with statements that use the value, so run it alone.
	if _, err := db.Exec(`ALTER TYPE channels ADD VALUE IF NOT EXISTS 'instagram';`); err != nil {
		return err
	}

	_, err := db.Exec(`
		INSERT INTO settings (key, value) VALUES
			('instagram.app_id', '""'::jsonb),
			('instagram.app_secret', '""'::jsonb),
			('instagram.webhook_verify_token', '""'::jsonb)
		ON CONFLICT (key) DO NOTHING;
	`)
	return err
}
