package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClearPasswordsInstagram(t *testing.T) {
	in := Inbox{Channel: "instagram", Config: json.RawMessage(`{"access_token":"LONG1","username":"villa_agency"}`)}
	if err := in.ClearPasswords(); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(in.Config, &got); err != nil {
		t.Fatal(err)
	}
	if got["access_token"] != strings.Repeat("•", 10) || got["username"] != "villa_agency" {
		t.Fatalf("got %v", got)
	}
}

func TestConfigUsesXOAUTH2(t *testing.T) {
	oauth := &OAuthConfig{Provider: "microsoft"}
	for _, tt := range []struct {
		name    string
		cfg     Config
		want    bool
		appOnly bool
	}{
		{"unset", Config{}, false, false},
		{"password", Config{AuthType: AuthTypePassword, OAuth: oauth}, false, false},
		{"delegated", Config{AuthType: AuthTypeOAuth2, OAuth: oauth}, true, false},
		{"delegated without oauth", Config{AuthType: AuthTypeOAuth2}, false, false},
		{"app-only", Config{AuthType: AuthTypeOAuth2App, OAuth: oauth}, true, true},
		{"app-only without oauth", Config{AuthType: AuthTypeOAuth2App}, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.UsesXOAUTH2(); got != tt.want {
				t.Fatalf("UsesXOAUTH2() = %v, want %v", got, tt.want)
			}
			if got := tt.cfg.IsAppOnly(); got != tt.appOnly {
				t.Fatalf("IsAppOnly() = %v, want %v", got, tt.appOnly)
			}
		})
	}
}
