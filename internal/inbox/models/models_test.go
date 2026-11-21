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
