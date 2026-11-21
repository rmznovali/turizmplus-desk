// Package instagram talks to the Instagram API with Instagram Login (graph.instagram.com).
package instagram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/ssrf"
	"github.com/zerodha/logf"
)

const (
	defaultTimeout = 30 * time.Second
	mediaTimeout   = 5 * time.Minute
	maxRedirects   = 5
)

var mediaHostSuffixes = []string{"cdninstagram.com", "fbcdn.net", "fbsbx.com", "instagram.com", "facebook.com"}

type Client struct {
	httpClient      *http.Client
	mediaHTTPClient *http.Client
	lo              *logf.Logger
	graphURL        string
	oauthURL        string
	authorizeURL    string
	// baseURL is the test-only override, empty in production.
	baseURL     string
	onAuthError func(acc Account)
}

func New(lo *logf.Logger) *Client {
	c := &Client{
		httpClient:   &http.Client{Timeout: defaultTimeout},
		lo:           lo,
		graphURL:     defaultGraphURL,
		oauthURL:     defaultOAuthAPIURL,
		authorizeURL: defaultAuthorizeURL,
	}
	// The dial guard refuses private IPs, so a redirect cannot reach internal hosts.
	c.mediaHTTPClient = c.newMediaClient(ssrf.NewTransport(ssrf.NewControl(true, nil, lo), 10*time.Second))
	return c
}

// newMediaClient re-checks the host allowlist on every redirect hop.
func (c *Client) newMediaClient(rt http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   mediaTimeout,
		Transport: rt,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			return c.checkMediaHost(req.URL.String())
		},
	}
}

// SetBaseURL points the graph, OAuth API and authorize hosts at one test server.
func (c *Client) SetBaseURL(u string) {
	u = strings.TrimRight(u, "/")
	c.baseURL, c.graphURL, c.oauthURL, c.authorizeURL = u, u, u, u
	// Test servers listen on loopback, which the dial guard would block.
	c.mediaHTTPClient = c.newMediaClient(http.DefaultTransport)
}

func (c *Client) SetAuthErrorHook(fn func(acc Account)) { c.onAuthError = fn }

func (c *Client) notifyAuthError(acc Account, err error) {
	if c.onAuthError != nil && IsAuthError(err) {
		c.onAuthError(acc)
	}
}

func (c *Client) AuthorizeURL(appID, redirectURI, state string) string {
	q := url.Values{}
	q.Set("client_id", appID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(Scopes, ","))
	q.Set("state", state)
	q.Set("enable_fb_login", "0")
	q.Set("force_reauth", "true")
	return c.authorizeURL + "/oauth/authorize?" + q.Encode()
}

// ExchangeCode trades the OAuth code for a short-lived token.
func (c *Client) ExchangeCode(ctx context.Context, appID, appSecret, redirectURI, code string) (string, error) {
	form := url.Values{}
	form.Set("client_id", appID)
	form.Set("client_secret", appSecret)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", redirectURI)
	form.Set("code", code)
	body, err := c.do(ctx, http.MethodPost, c.oauthURL+"/oauth/access_token", "", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil)
	if err != nil {
		return "", err
	}
	// Meta documents both a flat answer and one wrapped in a data array.
	var resp struct {
		tokenResponse
		Data []tokenResponse `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", errors.New("decoding token response")
	}
	if resp.AccessToken == "" && len(resp.Data) > 0 {
		resp.AccessToken = resp.Data[0].AccessToken
	}
	if resp.AccessToken == "" {
		return "", errors.New("decoding token response")
	}
	return resp.AccessToken, nil
}

func (c *Client) ExchangeLongLived(ctx context.Context, appSecret, shortToken string) (Token, error) {
	q := url.Values{}
	q.Set("grant_type", "ig_exchange_token")
	q.Set("client_secret", appSecret)
	q.Set("access_token", shortToken)
	return c.tokenCall(ctx, c.graphURL+"/access_token?"+q.Encode())
}

func (c *Client) RefreshToken(ctx context.Context, token string) (Token, error) {
	q := url.Values{}
	q.Set("grant_type", "ig_refresh_token")
	q.Set("access_token", token)
	return c.tokenCall(ctx, c.graphURL+"/refresh_access_token?"+q.Encode())
}

func (c *Client) tokenCall(ctx context.Context, endpoint string) (Token, error) {
	body, err := c.do(ctx, http.MethodGet, endpoint, "", nil, "", nil)
	if err != nil {
		return Token{}, err
	}
	var resp tokenResponse
	if err := json.Unmarshal(body, &resp); err != nil || resp.AccessToken == "" {
		return Token{}, errors.New("decoding token response")
	}
	return Token{AccessToken: resp.AccessToken, ExpiresAt: time.Now().Add(time.Duration(resp.ExpiresIn) * time.Second)}, nil
}

func (c *Client) GetMe(ctx context.Context, token string) (Profile, error) {
	body, err := c.do(ctx, http.MethodGet, c.versioned("me?fields=user_id,username,name"), token, nil, "", nil)
	if err != nil {
		return Profile{}, err
	}
	var resp struct {
		UserID   string `json:"user_id"`
		Username string `json:"username"`
		Name     string `json:"name"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return Profile{}, errors.New("decoding profile response")
	}
	return Profile{UserID: resp.UserID, Username: resp.Username, Name: resp.Name}, nil
}

const subscribedApps = "/subscribed_apps?subscribed_fields=messages,messaging_seen"

func (c *Client) Subscribe(ctx context.Context, acc Account) error {
	return c.accountCall(ctx, acc, http.MethodPost, acc.InstagramID+subscribedApps, nil)
}

func (c *Client) Unsubscribe(ctx context.Context, acc Account) error {
	return c.accountCall(ctx, acc, http.MethodDelete, acc.InstagramID+subscribedApps, nil)
}

// SendText sends the text as given; the 1000 character limit is the caller's concern.
func (c *Client) SendText(ctx context.Context, acc Account, recipientID, text string) (string, error) {
	return c.sendMessage(ctx, acc, map[string]any{
		"recipient": map[string]string{"id": recipientID},
		"message":   map[string]string{"text": text},
	})
}

func (c *Client) SendImage(ctx context.Context, acc Account, recipientID, imageURL string) (string, error) {
	return c.sendMessage(ctx, acc, map[string]any{
		"recipient": map[string]string{"id": recipientID},
		"message": map[string]any{"attachment": map[string]any{
			"type":    "image",
			"payload": map[string]string{"url": imageURL},
		}},
	})
}

func (c *Client) MarkSeen(ctx context.Context, acc Account, recipientID string) error {
	return c.accountCall(ctx, acc, http.MethodPost, acc.InstagramID+"/messages", map[string]any{
		"recipient":     map[string]string{"id": recipientID},
		"sender_action": "mark_seen",
	})
}

func (c *Client) GetUserProfile(ctx context.Context, acc Account, igsid string) (UserProfile, error) {
	body, err := c.do(ctx, http.MethodGet, c.versioned(url.PathEscape(igsid)+"?fields=name,username"), acc.AccessToken, nil, "", &acc)
	if err != nil {
		return UserProfile{}, err
	}
	var raw struct {
		Name     string `json:"name"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return UserProfile{}, errors.New("decoding user profile response")
	}
	return UserProfile{Name: raw.Name, Username: raw.Username}, nil
}

// DownloadMedia fetches a message attachment. It sends no token and only talks to Meta CDN hosts.
func (c *Client) DownloadMedia(ctx context.Context, mediaURL string, maxBytes int64) ([]byte, string, error) {
	if err := c.checkMediaHost(mediaURL); err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mediaURL, nil)
	if err != nil {
		return nil, "", errors.New("building media request")
	}
	resp, err := c.mediaHTTPClient.Do(req)
	if err != nil {
		return nil, "", transportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", &APIError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("media download returned status %d", resp.StatusCode)}
	}
	if maxBytes > 0 && resp.ContentLength > maxBytes {
		return nil, "", ErrMediaTooLarge
	}
	var reader io.Reader = resp.Body
	if maxBytes > 0 {
		reader = io.LimitReader(resp.Body, maxBytes+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, "", transportError(err)
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, "", ErrMediaTooLarge
	}
	return data, resp.Header.Get("Content-Type"), nil
}

func (c *Client) checkMediaHost(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%w: malformed url", ErrMediaRefused)
	}
	host := strings.ToLower(u.Hostname())
	// The test override is trusted on its own scheme, everything else must be https.
	if c.baseURL != "" {
		if base, err := url.Parse(c.baseURL); err == nil && strings.EqualFold(base.Hostname(), host) && base.Scheme == u.Scheme {
			return nil
		}
	}
	if u.Scheme != "https" {
		return fmt.Errorf("%w: non-https url", ErrMediaRefused)
	}
	for _, suffix := range mediaHostSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return nil
		}
	}
	return fmt.Errorf("%w: unexpected host %q", ErrMediaRefused, host)
}

func (c *Client) versioned(path string) string {
	return c.graphURL + "/" + DefaultAPIVersion + "/" + path
}

func (c *Client) sendMessage(ctx context.Context, acc Account, payload any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encoding request body: %w", err)
	}
	body, err := c.do(ctx, http.MethodPost, c.versioned(acc.InstagramID+"/messages"), acc.AccessToken, bytes.NewReader(raw), "application/json", &acc)
	if err != nil {
		return "", err
	}
	var resp sendResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", errors.New("decoding send response")
	}
	if resp.MessageID == "" {
		return "", errors.New("no message id in send response")
	}
	return resp.MessageID, nil
}

// accountCall runs a versioned call whose answer body is not needed.
func (c *Client) accountCall(ctx context.Context, acc Account, method, path string, payload any) error {
	var reader io.Reader
	contentType := ""
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encoding request body: %w", err)
		}
		reader, contentType = bytes.NewReader(raw), "application/json"
	}
	_, err := c.do(ctx, method, c.versioned(path), acc.AccessToken, reader, contentType, &acc)
	return err
}

// do sends one request. A non-empty bearer adds the Authorization header; acc, when set, receives auth-error notifications.
func (c *Client) do(ctx context.Context, method, endpoint, bearer string, body io.Reader, contentType string, acc *Account) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("building request")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, transportError(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := parseAPIError(resp.StatusCode, respBody)
		if acc != nil {
			c.notifyAuthError(*acc, apiErr)
		}
		return respBody, apiErr
	}
	return respBody, nil
}

// transportError drops the *url.Error wrapper, whose text carries the request URL and so possibly a token.
func transportError(err error) error {
	// The refusal text carries no token or secret, and callers classify it as permanent.
	if errors.Is(err, ErrMediaRefused) {
		var ue *url.Error
		if errors.As(err, &ue) {
			return ue.Err
		}
		return err
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("calling instagram api: %w", err)
}

func parseAPIError(statusCode int, respBody []byte) error {
	var env apiErrorEnvelope
	if err := json.Unmarshal(respBody, &env); err == nil && env.Error.Message != "" {
		env.Error.StatusCode = statusCode
		return &env.Error
	}
	// api.instagram.com answers with a flat error instead of the Graph envelope.
	var flat struct {
		Type    string `json:"error_type"`
		Message string `json:"error_message"`
	}
	if err := json.Unmarshal(respBody, &flat); err == nil && flat.Message != "" {
		return &APIError{StatusCode: statusCode, Message: flat.Message, Type: flat.Type}
	}
	return &APIError{StatusCode: statusCode, Message: fmt.Sprintf("instagram api returned status %d", statusCode)}
}
