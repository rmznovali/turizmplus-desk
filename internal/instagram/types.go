package instagram

import (
	"errors"
	"net/http"
	"time"
)

// DefaultAPIVersion is the Graph version the WhatsApp client also pins.
const DefaultAPIVersion = "v26.0"

const (
	defaultGraphURL     = "https://graph.instagram.com"
	defaultOAuthAPIURL  = "https://api.instagram.com"
	defaultAuthorizeURL = "https://www.instagram.com"
)

var Scopes = []string{"instagram_business_basic", "instagram_business_manage_messages"}

// ErrMediaTooLarge is permanent, a retry cannot help.
var ErrMediaTooLarge = errors.New("media exceeds the configured size limit")

// ErrMediaRefused means the client will not fetch that media URL (bad scheme or host, also on a redirect). Permanent.
var ErrMediaRefused = errors.New("refusing to download")

// Account is the pair needed to call the Graph API for one connected Instagram professional account.
type Account struct {
	InstagramID string
	AccessToken string
}

// APIError is a Graph API error answer.
type APIError struct {
	StatusCode int
	Message    string `json:"message"`
	Type       string `json:"type"`
	Code       int    `json:"code"`
	Subcode    int    `json:"error_subcode"`
	FBTraceID  string `json:"fbtrace_id"`
}

func (e *APIError) Error() string { return e.Message }

// IsAuthError reports whether err means the token is no longer valid.
func IsAuthError(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && (ae.StatusCode == http.StatusUnauthorized || ae.Code == 190)
}

type Token struct {
	AccessToken string
	ExpiresAt   time.Time
}

type Profile struct{ UserID, Username, Name string }

type UserProfile struct{ Name, Username string }

type apiErrorEnvelope struct {
	Error APIError `json:"error"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

type sendResponse struct {
	MessageID string `json:"message_id"`
}
