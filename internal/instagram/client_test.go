package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zerodha/logf"
)

const tok = "LONG1"

var acc = Account{InstagramID: "17841400000000001", AccessToken: tok}

func testLogger() *logf.Logger {
	l := logf.New(logf.Opts{Level: logf.FatalLevel})
	return &l
}

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(testLogger())
	c.SetBaseURL(srv.URL)
	return c
}

func writeJSON(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(body))
}

func expect(t *testing.T, r *http.Request, method, path string) {
	t.Helper()
	if r.Method != method || r.URL.Path != path {
		t.Errorf("got %s %s, want %s %s", r.Method, r.URL.Path, method, path)
	}
}

func expectBearer(t *testing.T, r *http.Request) {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != "Bearer "+tok {
		t.Errorf("Authorization = %q", got)
	}
}

func expectJSONBody(t *testing.T, r *http.Request, want string) {
	t.Helper()
	raw, _ := io.ReadAll(r.Body)
	var got, exp any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Errorf("body not JSON: %s", raw)
		return
	}
	_ = json.Unmarshal([]byte(want), &exp)
	g, _ := json.Marshal(got)
	e, _ := json.Marshal(exp)
	if string(g) != string(e) {
		t.Errorf("body = %s, want %s", g, e)
	}
}

func TestAuthorizeURL(t *testing.T) {
	got := New(testLogger()).AuthorizeURL("APP1", "https://desk.example.com/api/v1/inboxes/instagram/callback", "STATE1")
	want := "https://www.instagram.com/oauth/authorize?client_id=APP1&enable_fb_login=0&force_reauth=true&redirect_uri=https%3A%2F%2Fdesk.example.com%2Fapi%2Fv1%2Finboxes%2Finstagram%2Fcallback&response_type=code&scope=instagram_business_basic%2Cinstagram_business_manage_messages&state=STATE1"
	if got != want {
		t.Fatalf("got %s", got)
	}
}

func TestExchangeCode(t *testing.T) {
	cb := "https://desk.example.com/cb"
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodPost, "/oauth/access_token")
		_ = r.ParseForm()
		for k, v := range map[string]string{"client_id": "APP1", "client_secret": "SECRET1", "grant_type": "authorization_code", "redirect_uri": cb, "code": "CODE1"} {
			if r.PostForm.Get(k) != v {
				t.Errorf("form %s = %q, want %q", k, r.PostForm.Get(k), v)
			}
		}
		writeJSON(w, 200, `{"access_token":"SHORT1","user_id":17841400000000001}`)
	})
	got, err := c.ExchangeCode(context.Background(), "APP1", "SECRET1", cb, "CODE1")
	if err != nil || got != "SHORT1" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestExchangeCodeDataArrayShape(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, `{"data":[{"access_token":"SHORT2","user_id":"17841400000000001","permissions":"instagram_business_basic"}]}`)
	})
	got, err := c.ExchangeCode(context.Background(), "APP1", "SECRET1", "https://x/cb", "CODE1")
	if err != nil || got != "SHORT2" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestExchangeLongLived(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodGet, "/access_token")
		q := r.URL.Query()
		if q.Get("grant_type") != "ig_exchange_token" || q.Get("client_secret") != "SECRET1" || q.Get("access_token") != "SHORT1" {
			t.Errorf("query = %v", q)
		}
		writeJSON(w, 200, `{"access_token":"LONG1","token_type":"bearer","expires_in":5184000}`)
	})
	got, err := c.ExchangeLongLived(context.Background(), "SECRET1", "SHORT1")
	if err != nil || got.AccessToken != "LONG1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if d := time.Until(got.ExpiresAt) - 60*24*time.Hour; d < -time.Minute || d > time.Minute {
		t.Fatalf("ExpiresAt off: %v", got.ExpiresAt)
	}
}

func TestRefreshToken(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodGet, "/refresh_access_token")
		q := r.URL.Query()
		if q.Get("grant_type") != "ig_refresh_token" || q.Get("access_token") != "LONG1" {
			t.Errorf("query = %v", q)
		}
		writeJSON(w, 200, `{"access_token":"LONG2","token_type":"bearer","expires_in":5184000}`)
	})
	got, err := c.RefreshToken(context.Background(), "LONG1")
	if err != nil || got.AccessToken != "LONG2" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestGetMe(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodGet, "/v26.0/me")
		expectBearer(t, r)
		if r.URL.Query().Get("fields") != "user_id,username,name" {
			t.Errorf("fields = %q", r.URL.Query().Get("fields"))
		}
		writeJSON(w, 200, `{"user_id":"17841400000000001","username":"villa_agency","name":"Villa Agency","id":"9"}`)
	})
	got, err := c.GetMe(context.Background(), tok)
	want := Profile{UserID: "17841400000000001", Username: "villa_agency", Name: "Villa Agency"}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSubscribeAndUnsubscribe(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		expect(t, r, r.Method, "/v26.0/17841400000000001/subscribed_apps")
		expectBearer(t, r)
		if r.URL.Query().Get("subscribed_fields") != "messages,messaging_seen" {
			t.Errorf("subscribed_fields = %q", r.URL.Query().Get("subscribed_fields"))
		}
		writeJSON(w, 200, `{"success":true}`)
	})
	if err := c.Subscribe(context.Background(), acc); err != nil {
		t.Fatal(err)
	}
	if err := c.Unsubscribe(context.Background(), acc); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(methods, ",") != "POST,DELETE" {
		t.Fatalf("methods = %v", methods)
	}
}

func TestSendText(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodPost, "/v26.0/17841400000000001/messages")
		expectBearer(t, r)
		expectJSONBody(t, r, `{"recipient":{"id":"IGSID1"},"message":{"text":"Hello"}}`)
		writeJSON(w, 200, `{"recipient_id":"IGSID1","message_id":"mid.out.1"}`)
	})
	got, err := c.SendText(context.Background(), acc, "IGSID1", "Hello")
	if err != nil || got != "mid.out.1" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSendImage(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodPost, "/v26.0/17841400000000001/messages")
		expectBearer(t, r)
		expectJSONBody(t, r, `{"recipient":{"id":"IGSID1"},"message":{"attachment":{"type":"image","payload":{"url":"https://desk.example.com/uploads/a.png?sig=x"}}}}`)
		writeJSON(w, 200, `{"recipient_id":"IGSID1","message_id":"mid.out.1"}`)
	})
	got, err := c.SendImage(context.Background(), acc, "IGSID1", "https://desk.example.com/uploads/a.png?sig=x")
	if err != nil || got != "mid.out.1" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestMarkSeen(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodPost, "/v26.0/17841400000000001/messages")
		expectBearer(t, r)
		expectJSONBody(t, r, `{"recipient":{"id":"IGSID1"},"sender_action":"mark_seen"}`)
		writeJSON(w, 200, `{"recipient_id":"IGSID1"}`)
	})
	if err := c.MarkSeen(context.Background(), acc, "IGSID1"); err != nil {
		t.Fatal(err)
	}
}

func TestGetUserProfile(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		expect(t, r, http.MethodGet, "/v26.0/IGSID1")
		expectBearer(t, r)
		if r.URL.Query().Get("fields") != "name,username" {
			t.Errorf("fields = %q", r.URL.Query().Get("fields"))
		}
		writeJSON(w, 200, `{"name":"Ayşe Yılmaz","username":"ayse.y","id":"IGSID1"}`)
	})
	got, err := c.GetUserProfile(context.Background(), acc, "IGSID1")
	if err != nil || got != (UserProfile{Name: "Ayşe Yılmaz", Username: "ayse.y"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestAuthErrorCallsHook(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 400, `{"error":{"message":"Invalid OAuth access token","type":"OAuthException","code":190,"fbtrace_id":"T1"}}`)
	})
	var calls []Account
	c.SetAuthErrorHook(func(a Account) { calls = append(calls, a) })
	_, err := c.SendText(context.Background(), acc, "IGSID1", "Hello")
	if !IsAuthError(err) {
		t.Fatalf("expected auth error, got %v", err)
	}
	if len(calls) != 1 || calls[0] != acc {
		t.Fatalf("hook calls = %v", calls)
	}
	if err.Error() != "Invalid OAuth access token" {
		t.Fatalf("err = %q", err.Error())
	}
}

func TestStatusOnlyErrorFallback(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 500, `not json`)
	})
	err := c.MarkSeen(context.Background(), acc, "IGSID1")
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != 500 || IsAuthError(err) {
		t.Fatalf("got %v", err)
	}
}

func TestTransportErrorHidesToken(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	c := New(testLogger())
	c.SetBaseURL(base)
	_, err := c.RefreshToken(context.Background(), "SECRETTOKEN")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatalf("token leaked: %v", err)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		t.Fatalf("url.Error leaked in chain: %v", err)
	}
}

func TestDownloadMedia(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("token sent to media host")
		}
		switch r.URL.Path {
		case "/media/a.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("0123456789"))
		default:
			w.WriteHeader(403)
		}
	})
	base := c.baseURL
	body, ct, err := c.DownloadMedia(context.Background(), base+"/media/a.jpg", 100)
	if err != nil || len(body) != 10 || ct != "image/jpeg" {
		t.Fatalf("got %d bytes, %q, %v", len(body), ct, err)
	}
	if _, _, err := c.DownloadMedia(context.Background(), base+"/media/a.jpg", 5); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("expected ErrMediaTooLarge, got %v", err)
	}
	_, _, err = c.DownloadMedia(context.Background(), base+"/media/denied.jpg", 100)
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != 403 {
		t.Fatalf("expected 403 APIError, got %v", err)
	}
}

func TestDownloadMediaRefusesUnknownHost(t *testing.T) {
	hit := false
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { hit = true })
	for _, u := range []string{"http://evil.example.com/x", "https://evil.example.com/x", "https://cdninstagram.com.evil.com/x", "ftp://x.cdninstagram.com/x"} {
		if _, _, err := c.DownloadMedia(context.Background(), u, 100); !errors.Is(err, ErrMediaRefused) {
			t.Errorf("%s: expected ErrMediaRefused, got %v", u, err)
		}
	}
	if hit {
		t.Fatal("request reached the test server")
	}
}

func TestDownloadMediaRefusesRedirectToDisallowedHost(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	// localhost and 127.0.0.1 are different host names to the allowlist.
	target := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+"/secret", http.StatusFound)
	})
	if _, _, err := c.DownloadMedia(context.Background(), c.baseURL+"/media/a.jpg", 100); !errors.Is(err, ErrMediaRefused) {
		t.Fatalf("expected ErrMediaRefused through the redirect, got %v", err)
	}
	if hit {
		t.Fatal("request reached the redirect target")
	}
}

func TestDownloadMediaStopsAfterTooManyRedirects(t *testing.T) {
	n := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	if _, _, err := c.DownloadMedia(context.Background(), c.baseURL+"/loop", 100); err == nil {
		t.Fatal("expected too many redirects error")
	}
	if n > maxRedirects+1 {
		t.Fatalf("followed %d requests", n)
	}
}

func TestExchangeCodeKeepsFlatErrorReason(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 400, `{"error_type":"OAuthException","code":400,"error_message":"Matching code was not found or was already used"}`)
	})
	_, err := c.ExchangeCode(context.Background(), "APP1", "SECRET1", "https://desk.example.com/cb", "CODE1")
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != 400 {
		t.Fatalf("got %v", err)
	}
	if err.Error() != "Matching code was not found or was already used" || ae.Type != "OAuthException" {
		t.Fatalf("err = %q, type = %q", err.Error(), ae.Type)
	}
}

func TestTransportErrorKeepsChain(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.RefreshToken(ctx, "SECRETTOKEN"); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatalf("canceled: %v", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := c.RefreshToken(ctx, "SECRETTOKEN"); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatalf("deadline: %v", err)
	}
}

func TestDownloadMediaLimitsAChunkedBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		// Flushing before the end sends the body chunked, with no Content-Length.
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("0123456789"))
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("0123456789"))
	})
	if _, _, err := c.DownloadMedia(context.Background(), c.baseURL+"/media/a.jpg", 15); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("expected ErrMediaTooLarge, got %v", err)
	}
	body, _, err := c.DownloadMedia(context.Background(), c.baseURL+"/media/a.jpg", 20)
	if err != nil || len(body) != 20 {
		t.Fatalf("got %d bytes, %v", len(body), err)
	}
}
