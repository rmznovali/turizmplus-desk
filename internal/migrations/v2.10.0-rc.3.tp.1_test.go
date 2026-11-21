package migrations

import (
	"reflect"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_TP1Instagram(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_tp1")
	db.MustExec(`DELETE FROM settings WHERE key LIKE 'instagram.%'`)
	if err := V2_10_0_RC3_TP1(db, nil, nil); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`UPDATE settings SET value = '"123"'::jsonb WHERE key = 'instagram.app_id'`)
	// A second run must keep values an admin already saved.
	if err := V2_10_0_RC3_TP1(db, nil, nil); err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Key, Value string }
	if err := db.Select(&rows, `SELECT key, value #>> '{}' AS value FROM settings WHERE key LIKE 'instagram.%' ORDER BY key`); err != nil {
		t.Fatal(err)
	}
	want := []struct{ Key, Value string }{{"instagram.app_id", "123"}, {"instagram.app_secret", ""}, {"instagram.webhook_verify_token", ""}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("settings = %+v, want %+v", rows, want)
	}
	var ch string
	if err := db.Get(&ch, `SELECT 'instagram'::channels::text`); err != nil || ch != "instagram" {
		t.Fatalf("channels enum lacks instagram: %q %v", ch, err)
	}
}
