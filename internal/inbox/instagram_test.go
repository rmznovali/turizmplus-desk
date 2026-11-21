package inbox

import (
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/crypto"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestInstagramTokenEncryptedAndKeptOnEdit(t *testing.T) {
	db := testutil.NewDB(t, "inbox_instagram")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	mgr, err := New(&lo, db, testutil.NewI18n(t), "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	cfg := `{"instagram_id":"17841400000000001","username":"villa_agency","access_token":"LONG1","token_expires_at":"2027-01-20T00:00:00Z"}`
	created, err := mgr.Create(imodels.Inbox{Name: "@villa_agency", Channel: ChannelInstagram, Enabled: true, Config: json.RawMessage(cfg)})
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	db.Get(&raw, `SELECT config->>'access_token' FROM inboxes WHERE id = $1`, created.ID)
	if raw == "LONG1" || !crypto.IsEncrypted(raw) {
		t.Fatalf("token stored as %q", raw)
	}
	if _, err := mgr.Update(created.ID, imodels.Inbox{Name: "Renamed", Channel: ChannelInstagram, Enabled: true, Config: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	rec, _ := mgr.GetDBRecord(created.ID)
	var got map[string]any
	json.Unmarshal(rec.Config, &got)
	if rec.Name != "Renamed" || got["access_token"] != "LONG1" || got["instagram_id"] != "17841400000000001" || got["username"] != "villa_agency" || got["token_expires_at"] != "2027-01-20T00:00:00Z" {
		t.Fatalf("edit lost config: %s %s", rec.Name, rec.Config)
	}
}
