package main

import (
	"encoding/json"
	"strings"
	"testing"

	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	instagramapi "github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/knadh/koanf/v2"
)

func TestValidateQuickReplies(t *testing.T) {
	app := newValidatorTestApp(t)
	tests := []struct {
		name    string
		replies []string
		wantErr bool
	}{
		{name: "unicode limit", replies: []string{strings.Repeat("界", 120)}},
		{name: "unicode over limit", replies: []string{strings.Repeat("界", 121)}, wantErr: true},
		{name: "blank", replies: []string{"  "}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateQuickReplies(app, tc.replies)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got error %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateLiveChatSessionDuration(t *testing.T) {
	app := newValidatorTestApp(t)
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "legacy empty"},
		{name: "one hour", value: "1h"},
		{name: "one hour in minutes", value: "60m"},
		{name: "one hour in seconds", value: "3600s"},
		{name: "combined duration", value: "1h30m"},
		{name: "zero", value: "0", wantErr: true},
		{name: "below one hour", value: "59m59s", wantErr: true},
		{name: "below one hour in seconds", value: "3599s", wantErr: true},
		{name: "negative", value: "-1h", wantErr: true},
		{name: "invalid", value: "soon", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateLiveChatSessionDuration(app, tc.value)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got error %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateInboxRejectsManualInstagramInbox(t *testing.T) {
	app := testI18nApp(t)
	in := imodels.Inbox{Name: "x", Channel: "instagram", Config: json.RawMessage(`{}`)}
	err := validateInbox(app, in, false)
	if err == nil || err.Error() != app.i18n.T("admin.inbox.instagram.error.useConnect") {
		t.Fatalf("got %v", err)
	}
	if err := validateInbox(app, in, true); err != nil {
		t.Fatalf("edits must pass: %v", err)
	}
}

func TestInstagramInboxInitializer(t *testing.T) {
	app, db := testInboxApp(t)
	original := ko
	t.Cleanup(func() { ko = original })
	ko = koanf.New(".")
	ko.Set("app.log_level", "error")
	ko.Set("app.env", "dev")
	var id int
	db.Get(&id, `INSERT INTO inboxes (channel, name, "from", config) VALUES ('instagram','ig','', '{"instagram_id":"1","access_token":"T"}') RETURNING id`)
	rec, _ := app.inbox.GetDBRecord(id)
	inb, err := makeInboxInitializer(app.inbox, nil, nil, instagramapi.New(app.lo), nil, nil)(rec, nil, nil)
	if err != nil || inb.Channel() != "instagram" {
		t.Fatalf("got %v %v", inb, err)
	}
}
