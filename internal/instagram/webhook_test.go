package instagram

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"testing"
	"time"
)

func eventsOf(t *testing.T, msg string) []ParsedEvent {
	t.Helper()
	body := `{"object":"instagram","entry":[{"id":"IGACC","time":1,"messaging":[{"sender":{"id":"GUEST"},"recipient":{"id":"IGACC"},"timestamp":1763700000000,"message":` + msg + `}]}]}`
	p, err := ParsePayload([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return p.Events()
}

func TestEventsMessageEchoSeen(t *testing.T) {
	body := `{"object":"instagram","entry":[{"id":"IGACC","time":1,"messaging":[
	 {"sender":{"id":"GUEST"},"recipient":{"id":"IGACC"},"timestamp":1763700000000,"message":{"mid":"m1","text":"Merhaba"}},
	 {"sender":{"id":"IGACC"},"recipient":{"id":"GUEST"},"timestamp":1763700001000,"message":{"mid":"m2","text":"Hi","is_echo":true}},
	 {"sender":{"id":"GUEST"},"recipient":{"id":"IGACC"},"timestamp":1763700002000,"read":{"mid":"m2"}},
	 {"sender":{"id":"GUEST"},"recipient":{"id":"IGACC"},"timestamp":1763700003000,"reaction":{"mid":"m2","action":"react"}}]}]}`
	p, err := ParsePayload([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	got := p.Events()
	if len(got) != 3 {
		t.Fatalf("got %d events", len(got))
	}
	if got[0].Kind != EventMessage || got[0].GuestID != "GUEST" || got[0].AccountID != "IGACC" || got[0].Text != "Merhaba" || !got[0].Timestamp.Equal(time.UnixMilli(1763700000000)) {
		t.Fatalf("message = %+v", got[0])
	}
	if got[1].Kind != EventEcho || got[1].GuestID != "GUEST" || got[1].MID != "m2" {
		t.Fatalf("echo = %+v", got[1])
	}
	if got[2].Kind != EventSeen || got[2].MID != "m2" {
		t.Fatalf("seen = %+v", got[2])
	}
}

func TestEventsSharedPostOnce(t *testing.T) {
	got := eventsOf(t, `{"mid":"m1","attachments":[{"type":"share","payload":{"url":"https://x/p"}},{"type":"ig_post","payload":{"url":"https://cdn/p.jpg","title":"Villa"}}]}`)
	want := []ParsedMedia{{Kind: MediaPost, URL: "https://cdn/p.jpg"}}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Media, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestEventsStoryReplyAndMention(t *testing.T) {
	got := eventsOf(t, `{"mid":"m1","text":"Nice","reply_to":{"story":{"url":"https://cdn/s.mp4"}}}`)
	if len(got) != 1 || got[0].Text != "Nice" || !reflect.DeepEqual(got[0].Media, []ParsedMedia{{Kind: MediaStoryReply, URL: "https://cdn/s.mp4"}}) {
		t.Fatalf("reply = %+v", got)
	}
	got = eventsOf(t, `{"mid":"m2","attachments":[{"type":"story_mention","payload":{"url":"https://cdn/m.jpg"}}]}`)
	if len(got) != 1 || !reflect.DeepEqual(got[0].Media, []ParsedMedia{{Kind: MediaStoryMention, URL: "https://cdn/m.jpg"}}) {
		t.Fatalf("mention = %+v", got)
	}
}

func TestEventsUnsupported(t *testing.T) {
	got := eventsOf(t, `{"mid":"m9","is_unsupported":true}`)
	if len(got) != 1 || !got[0].Unsupported {
		t.Fatalf("got %+v", got)
	}
	got = eventsOf(t, `{"mid":"m10","attachments":[{"type":"fallback"}]}`)
	if len(got) != 1 || !got[0].Unsupported || len(got[0].Media) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestEventsSkipsDeleted(t *testing.T) {
	if got := eventsOf(t, `{"mid":"m3","is_deleted":true}`); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestParsePayloadRejectsOtherObjects(t *testing.T) {
	if _, err := ParsePayload([]byte(`{"object":"page","entry":[]}`)); !errors.Is(err, ErrNotInstagram) {
		t.Fatalf("got %v, want ErrNotInstagram", err)
	}
	if _, err := ParsePayload([]byte(`{"object":"instagram","entry":"x"}`)); err == nil || errors.Is(err, ErrNotInstagram) {
		t.Fatalf("got %v, want a parse error", err)
	}
	if _, err := ParsePayload([]byte(`{`)); err == nil {
		t.Fatal("expected error for invalid json")
	}
}

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"a":1}`)
	mac := hmac.New(sha256.New, []byte("S"))
	mac.Write(body)
	sum := hex.EncodeToString(mac.Sum(nil))
	if !VerifySignature(body, "sha256="+sum, "S") {
		t.Fatal("valid signature rejected")
	}
	if VerifySignature(body, "sha256="+sum, "other") {
		t.Fatal("wrong secret accepted")
	}
	if VerifySignature(body, "", "S") {
		t.Fatal("empty header accepted")
	}
	if VerifySignature(body, "sha1="+sum, "S") {
		t.Fatal("sha1 prefix accepted")
	}
}

func TestEventsAttachmentMapping(t *testing.T) {
	cases := []struct {
		typ  string
		want []ParsedMedia
	}{
		{"image", []ParsedMedia{{Kind: MediaImage, URL: "https://cdn/a"}}},
		{"video", []ParsedMedia{{Kind: MediaVideo, URL: "https://cdn/a"}}},
		{"audio", []ParsedMedia{{Kind: MediaAudio, URL: "https://cdn/a"}}},
		{"file", []ParsedMedia{{Kind: MediaFile, URL: "https://cdn/a"}}},
		{"share", []ParsedMedia{{Kind: MediaPost, URL: "https://cdn/a"}}},
		{"ig_post", []ParsedMedia{{Kind: MediaPost, URL: "https://cdn/a"}}},
		{"ig_reel", []ParsedMedia{{Kind: MediaReel, URL: "https://cdn/a"}}},
		{"reel", []ParsedMedia{{Kind: MediaReel, URL: "https://cdn/a"}}},
		{"story_mention", []ParsedMedia{{Kind: MediaStoryMention, URL: "https://cdn/a"}}},
		{"story", []ParsedMedia{{Kind: MediaStoryShare, URL: "https://cdn/a"}}},
		{"ig_story", []ParsedMedia{{Kind: MediaStoryShare, URL: "https://cdn/a"}}},
		{"media", nil},
	}
	for _, c := range cases {
		got := eventsOf(t, `{"mid":"m1","attachments":[{"type":"`+c.typ+`","payload":{"url":"https://cdn/a"}}]}`)
		if len(got) != 1 || !reflect.DeepEqual(got[0].Media, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.typ, got, c.want)
		}
	}
	got := eventsOf(t, `{"mid":"m2","attachments":[{"type":"story","payload":{}}]}`)
	if len(got) != 1 || len(got[0].Media) != 0 || !got[0].Unsupported {
		t.Errorf("story without url: %+v", got)
	}
}
