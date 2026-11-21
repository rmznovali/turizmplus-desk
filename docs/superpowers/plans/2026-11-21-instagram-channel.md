# Instagram DM Channel Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an `instagram` inbox channel to TurizmPlus Desk. Staff connect an Instagram professional account with one button, then read and answer its DMs (text, media, story replies and mentions, shared posts) in the normal inbox. Replies sent from the Instagram phone app show up once, as team replies.

**Architecture:** A raw Graph API package `internal/instagram` (client, OAuth, webhook parsing) and a thin inbox adapter `internal/inbox/channel/instagram`, wired the way WhatsApp is: a factory `case` in `cmd/init.go`, a webhook that only verifies and enqueues on a Redis stream, and a stream ingester in `cmd/` that stores messages through the existing conversation manager. Install-wide Meta app settings live in the `settings` table. A daily worker renews tokens and flags inboxes that need a reconnect.

**Tech Stack:** Go 1.27 (fastglue/fasthttp, sqlx, go-redis, miniredis in tests), PostgreSQL, Vue 3 + vee-validate + zod, vitest.

**Spec:** docs/superpowers/specs/2026-11-21-instagram-channel-design.md

## Global Constraints

- The code follows Libredesk's own conventions, modelled on how WhatsApp was added. If Chatwoot and Libredesk disagree on *how*, Libredesk wins.
- Upstream merges: prefer new files. Keep edits to shared files to small, additive `case` branches.
- Migration name: `v2.10.0-rc.3.tp.1` (`V2_10_0_RC3_TP1`), registered in `migList` right after `v2.10.0-rc.3`. Fork rule: when building on an upstream pre-release, add `.tp.N` to it; when building on an upstream release `vX.Y.Z`, use `vX.Y.(Z+1)-tp.N`.
- Translations: new keys in `i18n/en-US.json` only (other languages come through Crowdin). Insert each key at its alphabetical position.
- AGPL: everything we add is published in the fork. If code is ported closely from Chatwoot rather than just its behaviour, keep Chatwoot's MIT notice in that file's header.
- The webhook only checks the signature and queues the event. All work happens in the Redis stream queue.
- No TourX integration of any kind.
- Internal names stay `libredesk` (Go module `github.com/abhinavxd/libredesk`, `LIBREDESK_*` env vars, the `libredesk` binary, Redis key prefixes).
- Run every build, test and type check through `calm`, one at a time, e.g. `calm go test ./internal/instagram/...`.
- Go integration tests need Postgres: run `docker start tpdesk_db tpdesk_redis` once, then `export LIBREDESK_TEST_DB_DSN='postgres://tpdesk:tpdesk@127.0.0.1:5452/tpdesk?sslmode=disable'` in the shell. Every Go test command below assumes that export. Run DB tests with `-v` and check no test you rely on prints `SKIP` (a skipped test is not a pass).
- Vitest commands run from `frontend/`.
- Known pre-existing failures, not ours: `TestNormalizeTimezoneFallsBackToUTC` on macOS, and 16 vitest tests in `useClearBlockedSelfAssignee`, `useNewConversationDraft` and `ConversationDetailView` on Node 26.
- Meta values this plan could not verify are marked **Confirm against Meta docs** in the task that uses them. Keep the pinned value unless the docs say otherwise, and note any change in the commit message.

## Review Focus

The spec implies these five cases but its test list does not cover them. Each now has a named test in the owning task.

1. **Meta retries the same delivery, also on two workers at once.** The same `mid` must give one row and one media download. Test `TestInstagramRedeliveryStoresOnce` (Task 7).
2. **The echo of our own send arrives before the send stored its `mid`.** It must not show up as a second, phone-app reply. Test `TestInstagramEchoWaitsForInFlightSend` (Task 8).
3. **A webhook entry for a disconnected or disabled account.** Drop it without creating a contact, calling Meta or retrying. Test `TestInstagramEventForUnknownAccountIsDropped` (Task 7).
4. **Token refresh fails mid-way.** If Meta errors, the stored token stays and the inbox is not flagged. If Meta succeeds but the reload fails, the new token is still saved. Test `TestRefreshInstagramTokensPartialFailures` (Task 12).
5. **Two admins connect the same account at the same moment.** Exactly one inbox may result. Test `TestConnectInstagramConcurrentSameAccount` (Task 6).

---

## File Structure

**Backend, created**

| File | Responsibility |
|---|---|
| `internal/migrations/v2.10.0-rc.3.tp.1.go` (+ `_test.go`) | Adds the `instagram` enum value and seeds the three `instagram.*` settings |
| `cmd/upgrade_test.go` | Checks `migList` order and the fork version's position |
| `internal/instagram/types.go` | `Account`, `APIError`, token/profile types, constants |
| `internal/instagram/client.go` (+ `client_test.go`) | Graph/OAuth HTTP client: authorize URL, code and token exchange, refresh, profile, subscribe, send, mark seen, media download |
| `internal/instagram/webhook.go` (+ `webhook_test.go`) | Webhook payload types, `ParsePayload`, `Events()`, `VerifySignature` |
| `internal/inbox/channel/instagram/instagram.go` (+ `_test.go`) | Inbox adapter: `Config`, `SendMeta`, `New`, `Send` with 429/5xx retry, source-id update |
| `internal/inbox/instagram_test.go` | Token encrypted at rest, config kept on edit |
| `internal/inbox/models/models_test.go` | `ClearPasswords` masks the Instagram token |
| `internal/conversation/instagram.go` (+ `instagram_test.go`) | Outbound prep (24h window, recipient, limits), app-reply recording, seen receipts, in-flight check, seen target, CSAT |
| `cmd/instagram_settings.go` (+ `_test.go`) | GET/PUT `/api/v1/settings/instagram`, webhook and redirect URL helpers |
| `cmd/instagram_harness_test.go` | Shared test harness (DB, miniredis, settings, fake Instagram server) |
| `cmd/instagram_oauth.go` (+ `_test.go`) | Connect status, authorize, callback, duplicate and reconnect checks, unsubscribe on delete |
| `cmd/instagram_webhook.go` (+ `_test.go`) | Webhook handlers, event processing: inbox lookup, contacts, dedupe, media, echoes, seen, mark seen |
| `cmd/instagram_ingester.go` (+ `_test.go`) | Redis stream ingester, lazy start, shutdown |
| `cmd/instagram_token.go` (+ `_test.go`) | Daily token refresh worker and auth-error hook |

**Backend, modified**

| File | Change |
|---|---|
| `schema.sql` | Enum value (l.3), three settings seeds (l.1117-1147) |
| `cmd/upgrade.go` | `migList` entry after l.55 |
| `CONTRIBUTING.md` | "Fork rules" section |
| `internal/inbox/inbox.go` | `ChannelInstagram` const (l.31-35); `Update` case keeps the stored config (l.500-505) |
| `internal/inbox/models/models.go` | `ClearPasswords` `instagram` case (l.191-206) |
| `cmd/init.go` | `initInstagramInbox`, factory case, `initInstagramClient`, new initializer parameter (l.813-886) |
| `cmd/main.go` | App fields (l.146-151), client and ingester wiring (l.292-386), shutdown (l.435-438) |
| `cmd/inboxes.go` | Block manual create (`validateInbox` l.470); unsubscribe on delete (l.340-342) |
| `cmd/handlers.go` | Settings routes (after l.47), connect routes (after l.203), webhook routes (after l.403) |
| `internal/setting/setting.go`, `internal/setting/models/models.go` | Encrypted fields (l.55-58), `InstagramSettings` struct |
| `internal/conversation/message.go` | Extract `recordAgentReply` (l.251-293); failure record (l.237); render case (l.336); `QueueReply` case (l.684-704) |
| `internal/conversation/conversation.go` | Query bindings (l.344-412 block); CSAT branch (l.1976-1982) |
| `internal/conversation/queries.sql` | Retry clears Instagram source ids (l.1127); three new queries at the end |
| `cmd/conversation.go` | Seen on open (l.470-488) |
| `i18n/en-US.json` | New keys, listed per task |
| `FOLLOWUPS.md` | Open items (avatars, live Meta check) |

**Frontend (`frontend/apps/main/src`), created**

| File | Responsibility |
|---|---|
| `components/icons/InstagramIcon.vue` | Brand icon |
| `views/admin/instagram/InstagramSettings.vue` | Settings page shell |
| `features/admin/instagram/InstagramSettingsForm.vue` | App ID, secret, verify token (generate), read-only URLs |
| `features/admin/instagram/instagramSettingsSchema.js` (+ `.test.js`) | zod schema |
| `features/admin/inbox/InstagramInboxForm.vue` | New mode: connect button plus a note when settings are missing. Edit mode: name and switches, @username, key expiry, Reconnect |
| `features/admin/inbox/instagramFormSchema.js` (+ `.test.js`) | Edit-form zod schema |
| `features/conversation/instagramWindow.js` (+ `.test.js`) | 24h window helpers, image rules, reply-part split |
| `features/conversation/InstagramComposer.vue` | Window banners around `ReplyBox` |

**Frontend, modified:** `api/index.js`, `router/index.js`, `constants/navigation.js`, `constants/navIcons.js`, `constants/channelIcons.js`, `views/admin/inbox/{NewInbox,EditInbox,InboxList}.vue`, `features/conversation/{Conversation,ReplyBox,ReplyBoxContent,ReplyBoxMenuBar}.vue`, `features/conversation/message/{messageDeliveryStatus.js,messageDeliveryStatus.test.js,MessageBubble.vue}`, `composables/useConversationFilters.js`.

---

### Task 1: Channel enum, settings keys, fork migration, fork rule

**Files:**
- Create: `internal/migrations/v2.10.0-rc.3.tp.1.go`, `internal/migrations/v2.10.0-rc.3.tp.1_test.go`, `cmd/upgrade_test.go`
- Modify: `schema.sql:3` (enum), `schema.sql:1146-1147` (settings seeds), `cmd/upgrade.go:55` (append entry), `CONTRIBUTING.md` (new section at the end)

**Interfaces:**
- Produces: `func V2_10_0_RC3_TP1(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error`. The DB enum value `'instagram'`. Settings keys `instagram.app_id`, `instagram.app_secret`, `instagram.webhook_verify_token`, each seeded as `""`.

- [ ] **Step 1: Write the failing tests**

`internal/migrations/v2.10.0-rc.3.tp.1_test.go`:
```go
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
```
`cmd/upgrade_test.go`:
```go
func TestMigListIsOrdered(t *testing.T) {
	for i := 1; i < len(migList); i++ {
		if semver.Compare(migList[i-1].version, migList[i].version) >= 0 {
			t.Fatalf("%s must sort before %s", migList[i-1].version, migList[i].version)
		}
	}
}

func TestForkMigrationSortsBetweenUpstreamReleases(t *testing.T) {
	if semver.Compare("v2.10.0-rc.3.tp.1", "v2.10.0-rc.3") != 1 || semver.Compare("v2.10.0-rc.3.tp.1", "v2.10.0-rc.4") != -1 {
		t.Fatal("v2.10.0-rc.3.tp.1 must sort after upstream rc.3 and before rc.4")
	}
	if last := migList[len(migList)-1].version; last != "v2.10.0-rc.3.tp.1" {
		t.Fatalf("last migration = %s", last)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

`calm go test ./internal/migrations -run TestV2_10_0_RC3_TP1 -count=1 -v` gives `undefined: V2_10_0_RC3_TP1`. `calm go test ./cmd -run 'TestMigListIsOrdered|TestForkMigration' -count=1 -v` gives `last migration = v2.10.0-rc.3`.

- [ ] **Step 3: Implement**
- `internal/migrations/v2.10.0-rc.3.tp.1.go`: two separate `db.Exec` calls, as `v2.9.0-rc.8.go` does. `ALTER TYPE ... ADD VALUE` cannot share a transaction with statements that use the value.
  1. `ALTER TYPE channels ADD VALUE IF NOT EXISTS 'instagram';`
  2. `INSERT INTO settings (key, value) VALUES ('instagram.app_id', '""'::jsonb), ('instagram.app_secret', '""'::jsonb), ('instagram.webhook_verify_token', '""'::jsonb) ON CONFLICT (key) DO NOTHING;`
- `schema.sql:3`: `CREATE TYPE "channels" AS ENUM ('email', 'livechat', 'whatsapp', 'instagram');`. In the default settings insert, add after the `vapid_public_key` line (and move the closing `;` to the new last row):
  `('instagram.app_id', '""'::jsonb), ('instagram.app_secret', '""'::jsonb), ('instagram.webhook_verify_token', '""'::jsonb)`.
- `cmd/upgrade.go`: append `{"v2.10.0-rc.3.tp.1", migrations.V2_10_0_RC3_TP1},` after the rc.3 line.
- `CONTRIBUTING.md`, append:
  ```
  ## Fork rules (TurizmPlus Desk)

  Database migrations run in semver order after the last recorded one, so a fork migration must never take a name upstream will use later.

  * Building on an upstream pre-release such as `v2.10.0-rc.3`: name the migration `v2.10.0-rc.3.tp.1`, then `.tp.2`, and so on.
  * Building on an upstream release `vX.Y.Z`: use `vX.Y.(Z+1)-tp.N`.
  ```

- [ ] **Step 4: Run, expect PASS** (both commands from Step 2).

- [ ] **Step 5: Commit**
```
git add internal/migrations/v2.10.0-rc.3.tp.1.go internal/migrations/v2.10.0-rc.3.tp.1_test.go cmd/upgrade.go cmd/upgrade_test.go schema.sql CONTRIBUTING.md
git commit -m "feat(instagram): add instagram channel enum and app settings keys

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: `internal/instagram` Graph and OAuth client

**Files:**
- Create: `internal/instagram/types.go`, `internal/instagram/client.go`, `internal/instagram/client_test.go`

**Interfaces (Produces, used by Tasks 4, 6, 7, 8, 10, 12):**
```go
package instagram

const DefaultAPIVersion = "v26.0" // same Graph version the WhatsApp client pins
const (
	defaultGraphURL     = "https://graph.instagram.com"
	defaultOAuthAPIURL  = "https://api.instagram.com"
	defaultAuthorizeURL = "https://www.instagram.com"
)
var Scopes = []string{"instagram_business_basic", "instagram_business_manage_messages"}
var ErrMediaTooLarge = errors.New("media exceeds the configured size limit")

type Account struct {
	InstagramID string
	AccessToken string
}
type APIError struct {
	StatusCode int
	Message    string `json:"message"`
	Type       string `json:"type"`
	Code       int    `json:"code"`
	Subcode    int    `json:"error_subcode"`
	FBTraceID  string `json:"fbtrace_id"`
}
func (e *APIError) Error() string            // returns Message
func IsAuthError(err error) bool             // *APIError with StatusCode 401 or Code 190
type Token struct {
	AccessToken string
	ExpiresAt   time.Time // time.Now() + expires_in seconds
}
type Profile struct{ UserID, Username, Name string }
type UserProfile struct{ Name, Username string }

func New(lo *logf.Logger) *Client
func (c *Client) SetBaseURL(u string)                 // overrides graph, OAuth API and authorize hosts at once (test-only instagram.api_url)
func (c *Client) SetAuthErrorHook(fn func(acc Account))
func (c *Client) AuthorizeURL(appID, redirectURI, state string) string
func (c *Client) ExchangeCode(ctx context.Context, appID, appSecret, redirectURI, code string) (string, error) // short-lived token
func (c *Client) ExchangeLongLived(ctx context.Context, appSecret, shortToken string) (Token, error)
func (c *Client) RefreshToken(ctx context.Context, token string) (Token, error)
func (c *Client) GetMe(ctx context.Context, token string) (Profile, error)
func (c *Client) Subscribe(ctx context.Context, acc Account) error
func (c *Client) Unsubscribe(ctx context.Context, acc Account) error
func (c *Client) SendText(ctx context.Context, acc Account, recipientID, text string) (string, error)       // returns message_id
func (c *Client) SendImage(ctx context.Context, acc Account, recipientID, imageURL string) (string, error)
func (c *Client) MarkSeen(ctx context.Context, acc Account, recipientID string) error
func (c *Client) GetUserProfile(ctx context.Context, acc Account, igsid string) (UserProfile, error)
func (c *Client) DownloadMedia(ctx context.Context, mediaURL string, maxBytes int64) ([]byte, string, error) // body, Content-Type
```
Pinned behaviour:
- Versioned graph calls (`/<version>/...`) send `Authorization: Bearer <token>`. The token endpoints (`/oauth/access_token`, `/access_token`, `/refresh_access_token`) take the token or secret as form or query values, as Meta documents.
- Every transport error is rewrapped so its text never holds the request URL. `*url.Error` carries the query string, which can include tokens.
- `notifyAuthError(acc, err)` calls the hook when `IsAuthError(err)` is true, for calls that carry an `Account`.
- `DownloadMedia` sends no token. It accepts `https` URLs whose host ends in `cdninstagram.com`, `fbcdn.net`, `fbsbx.com`, `instagram.com` or `facebook.com`, plus the configured base host on its own scheme (for tests). It caps the body at `maxBytes` and returns `ErrMediaTooLarge` above it. A non-200 answer returns `*APIError{StatusCode}`. **Confirm against Meta docs:** the CDN host list. Also confirm that Bearer headers work on `graph.instagram.com` (Meta's Instagram messaging examples use it).

- [ ] **Step 1: Write the failing tests** (`client_test.go`, one `httptest.Server` per test with `c.SetBaseURL(srv.URL)`)
```go
const tok = "LONG1"
var acc = Account{InstagramID: "17841400000000001", AccessToken: tok}

func TestAuthorizeURL(t *testing.T) {
	got := New(testLogger()).AuthorizeURL("APP1", "https://desk.example.com/api/v1/inboxes/instagram/callback", "STATE1")
	want := "https://www.instagram.com/oauth/authorize?client_id=APP1&enable_fb_login=0&force_reauth=true&redirect_uri=https%3A%2F%2Fdesk.example.com%2Fapi%2Fv1%2Finboxes%2Finstagram%2Fcallback&response_type=code&scope=instagram_business_basic%2Cinstagram_business_manage_messages&state=STATE1"
	if got != want {
		t.Fatalf("got %s", got)
	}
}
```
Table of server expectations. Each test asserts method, path, query/form and auth header, then the returned value:

| Test | Request the fake must see | Fake answer | Assert |
|---|---|---|---|
| `TestExchangeCode` | `POST /oauth/access_token`, form `client_id=APP1 client_secret=SECRET1 grant_type=authorization_code redirect_uri=<cb> code=CODE1` | `{"access_token":"SHORT1","user_id":17841400000000001}` | returns `"SHORT1"` |
| `TestExchangeLongLived` | `GET /access_token?grant_type=ig_exchange_token&client_secret=SECRET1&access_token=SHORT1` | `{"access_token":"LONG1","token_type":"bearer","expires_in":5184000}` | `AccessToken=="LONG1"`, `ExpiresAt` within 1 min of `now+60 days` |
| `TestRefreshToken` | `GET /refresh_access_token?grant_type=ig_refresh_token&access_token=LONG1` | `{"access_token":"LONG2","token_type":"bearer","expires_in":5184000}` | `AccessToken=="LONG2"` |
| `TestGetMe` | `GET /v26.0/me?fields=user_id,username,name`, `Authorization: Bearer LONG1` | `{"user_id":"17841400000000001","username":"villa_agency","name":"Villa Agency","id":"9"}` | `Profile{UserID:"17841400000000001",Username:"villa_agency",Name:"Villa Agency"}` |
| `TestSubscribeAndUnsubscribe` | `POST` then `DELETE /v26.0/17841400000000001/subscribed_apps?subscribed_fields=messages,messaging_seen` | `{"success":true}` | both nil |
| `TestSendText` | `POST /v26.0/17841400000000001/messages` JSON `{"recipient":{"id":"IGSID1"},"message":{"text":"Hello"}}` | `{"recipient_id":"IGSID1","message_id":"mid.out.1"}` | returns `"mid.out.1"` |
| `TestSendImage` | same path, JSON `{"recipient":{"id":"IGSID1"},"message":{"attachment":{"type":"image","payload":{"url":"https://desk.example.com/uploads/a.png?sig=x"}}}}` | same | `"mid.out.1"` |
| `TestMarkSeen` | same path, JSON `{"recipient":{"id":"IGSID1"},"sender_action":"mark_seen"}` | `{"recipient_id":"IGSID1"}` | nil |
| `TestGetUserProfile` | `GET /v26.0/IGSID1?fields=name,username` | `{"name":"Ayşe Yılmaz","username":"ayse.y","id":"IGSID1"}` | `UserProfile{Name:"Ayşe Yılmaz",Username:"ayse.y"}` |
| `TestAuthErrorCallsHook` | any send | status 400, `{"error":{"message":"Invalid OAuth access token","type":"OAuthException","code":190,"fbtrace_id":"T1"}}` | `IsAuthError(err)`, hook got `acc` once, `err.Error()=="Invalid OAuth access token"` |
| `TestTransportErrorHidesToken` | base URL of a closed server | none | `RefreshToken(ctx,"SECRETTOKEN")` error text lacks `SECRETTOKEN` |
| `TestDownloadMedia` | `GET /media/a.jpg`, no `Authorization` header | 200, `Content-Type: image/jpeg`, 10 bytes | body length 10, type `"image/jpeg"`. With `maxBytes=5`: `errors.Is(err, ErrMediaTooLarge)`. 403: `*APIError{StatusCode:403}`. URL `http://evil.example.com/x`: refused, no request made |

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./internal/instagram/... -count=1` fails to compile (`undefined: New`).

- [ ] **Step 3: Implement** `types.go` and `client.go` with the signatures and pinned behaviour above. Parse error bodies as in `internal/whatsapp/client.go:394-412` (`{"error":{...}}`, falling back to a status-only message). Use the 30 s client for API calls and a separate 5 min client for media, as WhatsApp does.

- [ ] **Step 4: Run, expect PASS.** `calm go test ./internal/instagram/... -count=1 -v`

- [ ] **Step 5: Commit**
```
git add internal/instagram/types.go internal/instagram/client.go internal/instagram/client_test.go
git commit -m "feat(instagram): add Instagram Graph and OAuth client

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: Webhook parsing and signature check

**Files:**
- Create: `internal/instagram/webhook.go`, `internal/instagram/webhook_test.go`

**Interfaces (Produces, used by Tasks 7, 8, 9):**
```go
type EventKind string
const (
	EventMessage EventKind = "message"
	EventEcho    EventKind = "echo"
	EventSeen    EventKind = "seen"
)
const (
	MediaImage        = "image"
	MediaVideo        = "video"
	MediaAudio        = "audio"
	MediaFile         = "file"
	MediaStoryMention = "story_mention"
	MediaStoryReply   = "story_reply"
	MediaPost         = "post"
	MediaReel         = "reel"
)
type ParsedMedia struct{ Kind, URL, Title string }
type ParsedEvent struct {
	Kind        EventKind
	AccountID   string    // entry.id: our professional account
	GuestID     string    // guest's Instagram-scoped id: sender.id, or recipient.id for echoes
	MID         string    // message id; for EventSeen the id of the newest message read
	Text        string
	Media       []ParsedMedia
	Unsupported bool
	Timestamp   time.Time // messaging.timestamp (milliseconds); zero if absent
}
type WebhookPayload struct { Object string `json:"object"`; Entry []Entry `json:"entry"` }
// Entry, Messaging, Message, Attachment, ReplyTo and Read mirror Meta's JSON (see the Instagram facts in the spec).
func ParsePayload(body []byte) (*WebhookPayload, error) // error when JSON is invalid or object != "instagram"
func (p *WebhookPayload) Events() []ParsedEvent
func VerifySignature(body []byte, signatureHeader, appSecret string) bool // same algorithm as internal/whatsapp/webhook.go:297
```
Pinned `Events()` rules:
- A `messaging` item with `read` gives `EventSeen` (`MID=read.mid`, `GuestID=sender.id`).
- A `message` with `is_echo` gives `EventEcho`. Any other `message` gives `EventMessage`.
- Skip items with neither `message` nor `read` (reactions, postbacks). Skip messages with `is_deleted` or an empty `mid`.
- Attachment types map as follows: `image`, `video`, `audio`, `file` to the same kind; `story_mention` to `MediaStoryMention`; `ig_reel` and `reel` to `MediaReel`; `ig_post` to `MediaPost` (with `Title`); `share` to `MediaPost`.
- **If any `ig_post` attachment is present, drop every `share` attachment of that message** (one shared post shows once).
- `reply_to.story.url` adds `ParsedMedia{Kind: MediaStoryReply, URL}`.
- Unknown attachment types are dropped. `Unsupported = message.is_unsupported || (Text == "" && len(Media) == 0)`.
- **Confirm against Meta docs:** the attachment type names, and that `share` and `ig_post` can arrive together. The owner's live check should confirm the dedupe with a real shared post.

- [ ] **Step 1: Write the failing tests**
```go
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
```
Also add:
- `TestEventsSharedPostOnce`: attachments `[{"type":"share","payload":{"url":"https://x/p"}},{"type":"ig_post","payload":{"url":"https://cdn/p.jpg","title":"Villa"}}]` give exactly `[]ParsedMedia{{Kind:"post",URL:"https://cdn/p.jpg",Title:"Villa"}}`.
- `TestEventsStoryReplyAndMention`: `reply_to.story.url="https://cdn/s.mp4"` with text "Nice" gives media `[{story_reply https://cdn/s.mp4}]` and text "Nice". A `story_mention` attachment gives `[{story_mention <url>}]`.
- `TestEventsUnsupported`: `{"mid":"m9","is_unsupported":true}` gives `Unsupported==true`. An unknown attachment `{"type":"fallback"}` with no text gives `Unsupported==true`, `len(Media)==0`.
- `TestEventsSkipsDeleted`: `{"mid":"m3","is_deleted":true}` gives no event.
- `TestParsePayloadRejectsOtherObjects`: `{"object":"page","entry":[]}` gives an error.
- `TestVerifySignature`: body `{"a":1}`, secret `S` → header `"sha256="+hex(hmacSHA256("S",body))` is true. A wrong secret, an empty header and the `sha1=` prefix are false.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./internal/instagram/... -run 'TestEvents|TestParsePayload|TestVerifySignature' -count=1` fails to compile.
- [ ] **Step 3: Implement** `webhook.go` per the pinned rules.
- [ ] **Step 4: Run, expect PASS.** Same command with `-v`.
- [ ] **Step 5: Commit**
```
git add internal/instagram/webhook.go internal/instagram/webhook_test.go
git commit -m "feat(instagram): parse Instagram webhook events and verify signatures

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: Inbox adapter, factory case, secrets, manual-create block

**Files:**
- Create: `internal/inbox/channel/instagram/instagram.go`, `internal/inbox/channel/instagram/instagram_test.go`, `internal/inbox/instagram_test.go`, `internal/inbox/models/models_test.go`
- Modify: `internal/inbox/inbox.go:31-35` (const), `internal/inbox/inbox.go:500-505` (`Update` case); `internal/inbox/models/models.go:191-206` (`ClearPasswords` case); `cmd/init.go:813-886`; `cmd/main.go:146-151,292,367,381`; `cmd/inboxes.go:491` (inside `validateInbox`); `i18n/en-US.json`
- Test: `cmd/inboxes_test.go` (append)

**Interfaces:**
- Consumes: `instagram.Client.SendText/SendImage`, `instagram.APIError`, `instagram.Account` (Task 2).
- Produces:
```go
// internal/inbox/inbox.go
const ChannelInstagram = "instagram"

// internal/inbox/channel/instagram
const ChannelInstagram = "instagram"
const MetaCallTimeout = 30 * time.Second
type Config struct {
	InstagramID    string    `json:"instagram_id"`
	Username       string    `json:"username"`
	AccessToken    string    `json:"access_token"`
	TokenExpiresAt time.Time `json:"token_expires_at"`
}
func (c Config) Account() instagram.Account
type SendMeta struct{ RecipientID string `json:"recipient_id"` } // stored under message.meta["instagram"]
type SourceIDUpdater interface{ UpdateMessageSourceID(messageUUID, sourceID string) error }
type Opts struct { ID int; Name string; Config Config; Client *instagram.Client; Lo *logf.Logger; SourceUpdater SourceIDUpdater }
func New(store inbox.MessageStore, opts Opts) (*Instagram, error) // errors when Client, Lo, Config.InstagramID or Config.AccessToken is missing
func (i *Instagram) Config() Config
// Identifier, Channel ("instagram"), Name, FromAddress "", ReplyToAddress "", FromNameTemplate "", Close nil, Receive no-op
func (i *Instagram) Send(message models.OutboundMessage) error

// cmd/init.go
func initInstagramClient() *instagramapi.Client // reads ko "instagram.api_url"; logs a WARNING when set, as initWhatsAppClient does
func initInstagramInbox(inboxRecord imodels.Inbox, msgStore inbox.MessageStore, client *instagramapi.Client, sourceUpdater instagramChannel.SourceIDUpdater) (inbox.Inbox, error)
func makeInboxInitializer(mgr *inbox.Manager, signAvatarURL func(*null.String), waClient *whatsappapi.Client, igClient *instagramapi.Client, sourceUpdater whatsappChannel.SourceIDUpdater, authStatusHook email.AuthStatusCallback) func(imodels.Inbox, inbox.MessageStore, inbox.UserStore) (inbox.Inbox, error)
func startInboxes(ctx context.Context, mgr *inbox.Manager, msgStore inbox.MessageStore, usrStore inbox.UserStore, signAvatarURL func(*null.String), waClient *whatsappapi.Client, igClient *instagramapi.Client, sourceUpdater whatsappChannel.SourceIDUpdater, authStatusHook email.AuthStatusCallback)
// App gains: instagramClient *instagramapi.Client
```
`*conversation.Manager` satisfies both `SourceIDUpdater` interfaces, so one `sourceUpdater` value serves WhatsApp and Instagram. In the factory case, pass `sourceUpdater` (its type has the same method set) to `initInstagramInbox`.

`Send` rules:
- Parse `meta["instagram"]` into `SendMeta`. An empty `RecipientID` is an error.
- An attachment sends `SendImage(att.URL)`. `QueueReply` (Task 10) guarantees a message holds either text or exactly one image.
- Otherwise send the text: `stringutil.HTML2Text(Content)` for HTML, else `TextContent`, else `Content`.
- Retry only on 429 or 5xx: 3 attempts, backoff `retryBackoff * attempt` with a 2 s default (an unexported field, so tests can set 0).
- Store the returned `message_id` through `SourceUpdater`.

Existing code already encrypts and decrypts the top-level `access_token` key for every channel (`internal/inbox/inbox.go:912,988`), so the encrypt/decrypt lists do **not** change. The `Update` case below is the only merge rule needed.

- [ ] **Step 1: Write the failing tests**

`internal/inbox/channel/instagram/instagram_test.go`:
- `TestNewValidates`: a missing client, logger, `instagram_id` or `access_token` each gives an error.
- `TestSendText`: the fake receives `message.text == "Hello there"` for `Content "<p>Hello <b>there</b></p>"`, `ContentType "html"`, `Meta {"instagram":{"recipient_id":"IGSID1"}}`. The updater records `("uuid-1","mid.out.1")`.
- `TestSendImage`: the attachment `URL "https://desk.example.com/uploads/a.png?sig=x"` reaches `payload.url`.
- `TestSendRetriesOnlyOnThrottleOrServerError`: answers 500, 500, 200 give 3 calls and a nil error. Answer 400 gives 1 call and an error.
- `TestSendRequiresRecipient`: meta `{}` gives an error and no request.

`internal/inbox/instagram_test.go`:
```go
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
```
`internal/inbox/models/models_test.go`: `TestClearPasswordsInstagram`. For `Channel "instagram"`, config `{"access_token":"LONG1","username":"villa_agency"}` becomes `access_token == strings.Repeat("•",10)` with `username` unchanged.

`cmd/inboxes_test.go` (append):
```go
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
	var id int
	db.Get(&id, `INSERT INTO inboxes (channel, name, "from", config) VALUES ('instagram','ig','', '{"instagram_id":"1","access_token":"T"}') RETURNING id`)
	rec, _ := app.inbox.GetDBRecord(id)
	inb, err := makeInboxInitializer(app.inbox, nil, nil, instagramapi.New(app.lo), nil, nil)(rec, nil, nil)
	if err != nil || inb.Channel() != "instagram" {
		t.Fatalf("got %v %v", inb, err)
	}
}
```

- [ ] **Step 2: Run, expect FAIL.**
  - `calm go test ./internal/inbox/... -count=1 -v`: compile error, package `instagram` missing.
  - `calm go test ./cmd -run 'TestValidateInboxRejectsManualInstagramInbox|TestInstagramInboxInitializer' -count=1 -v`: compile error.

- [ ] **Step 3: Implement**
  - Adapter as specified.
  - `inbox.go`: add the `ChannelInstagram` const. In `Update`'s switch add `case ChannelInstagram: inbox.Config = current.Config`. Staff cannot edit the account or token; reconnect replaces them through `UpdateConfig`.
  - `models.go`: add `case "instagram":` masking `access_token` like the WhatsApp case.
  - `cmd/inboxes.go`: in `validateInbox`, after the WhatsApp block, add `if inbox.Channel == instagramChannel.ChannelInstagram && !isUpdate { return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.instagram.error.useConnect"), nil) }`.
  - `cmd/init.go`: add `initInstagramInbox`, `initInstagramClient`, a `case inbox.ChannelInstagram:` in the factory, and the new `igClient` parameter. Update `reloadInbox` (pass `app.instagramClient`) and `startInboxes`.
  - `cmd/main.go`: add `igClient := initInstagramClient()` after l.292, `instagramClient: igClient` in the App literal, and `igClient` in the `startInboxes` call.
  - i18n: `"admin.inbox.instagram.error.useConnect": "Instagram inboxes are added with the Continue with Instagram button."`

- [ ] **Step 4: Run, expect PASS** (both Step 2 commands).
- [ ] **Step 5: Commit**
```
git add internal/inbox/channel/instagram internal/inbox/inbox.go internal/inbox/instagram_test.go internal/inbox/models/models.go internal/inbox/models/models_test.go cmd/init.go cmd/main.go cmd/inboxes.go cmd/inboxes_test.go i18n/en-US.json
git commit -m "feat(instagram): add Instagram inbox adapter and factory case

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: Install-wide Instagram app settings (API + admin page)

**Files:**
- Create: `cmd/instagram_settings.go`, `cmd/instagram_settings_test.go`, `frontend/apps/main/src/components/icons/InstagramIcon.vue`, `.../views/admin/instagram/InstagramSettings.vue`, `.../features/admin/instagram/InstagramSettingsForm.vue`, `.../features/admin/instagram/instagramSettingsSchema.js`, `.../features/admin/instagram/instagramSettingsSchema.test.js`
- Modify: `internal/setting/setting.go:55-58`, `internal/setting/models/models.go` (append struct), `cmd/handlers.go` (after l.47), `frontend/apps/main/src/api/index.js` (near l.147-153 and the export list), `router/index.js` (admin children, next to `general` l.194-199), `constants/navigation.js:101-118` (Channel group), `constants/navIcons.js:33,67`, `i18n/en-US.json`

**Interfaces:**
```go
// internal/setting/models
type InstagramSettings struct {
	AppID              string `json:"instagram.app_id"`
	AppSecret          string `json:"instagram.app_secret"`
	WebhookVerifyToken string `json:"instagram.webhook_verify_token"`
}
// cmd/instagram_settings.go
func instagramWebhookURL(root string) string  // strings.TrimRight(root,"/") + "/webhooks/instagram"
func instagramRedirectURL(root string) string // strings.TrimRight(root,"/") + "/api/v1/inboxes/instagram/callback"
func loadInstagramSettings(app *App) (models.InstagramSettings, error) // GetByPrefix("instagram.")
func maskInstagramSettings(s models.InstagramSettings) models.InstagramSettings      // non-empty secrets become strings.Repeat(PasswordDummy,10)
func mergeInstagramSettings(cur, req models.InstagramSettings) models.InstagramSettings // empty or dummy-containing secret keeps cur; AppID trimmed
func handleGetInstagramSettings(r *fastglue.Request) error    // masked settings + "webhook_url" + "redirect_url", both from consts AppBaseURL
func handleUpdateInstagramSettings(r *fastglue.Request) error // 400 admin.instagram.appID.invalid unless AppID is empty or all digits; 400 admin.instagram.verifyToken.tooShort when a new token is under 16 chars
```
Routes: `g.GET("/api/v1/settings/instagram", perm(handleGetInstagramSettings, "general_settings:manage"))` and the same path with `PUT` for `handleUpdateInstagramSettings`. `encryptedFields` gains `"instagram.app_secret": true` and `"instagram.webhook_verify_token": true`.

Frontend: `getInstagramSettings()` and `updateInstagramSettings(data)` in `api/index.js`. Route `/admin/instagram`, name `instagram-settings`, `meta.titleKey 'admin.instagram.title'`. Nav child in the Channel group `{ titleKey: 'admin.instagram.title', href: '/admin/instagram', permission: 'general_settings:manage', icon: 'Instagram' }`; `navIcons` maps `Instagram: InstagramIcon`. The page follows `views/admin/general/General.vue` (`AdminSplitLayout`, form plus help text). The form maps `app_id`, `app_secret`, `webhook_verify_token` to and from the `instagram.`-prefixed keys. Before submit, a secret that still contains `•` is sent as `''`. The generate button fills 48 hex characters from `crypto.getRandomValues(new Uint8Array(24))`. `webhook_url` and `redirect_url` are read-only inputs with `CopyButton`.

- [ ] **Step 1: Write the failing tests**

`cmd/instagram_settings_test.go`:
```go
func TestInstagramURLs(t *testing.T) {
	if got := instagramWebhookURL("https://desk.example.com/"); got != "https://desk.example.com/webhooks/instagram" {
		t.Fatal(got)
	}
	if got := instagramRedirectURL("https://desk.example.com"); got != "https://desk.example.com/api/v1/inboxes/instagram/callback" {
		t.Fatal(got)
	}
}

func TestMaskAndMergeInstagramSettings(t *testing.T) {
	cur := models.InstagramSettings{AppID: "111", AppSecret: "S1", WebhookVerifyToken: "V1"}
	m := maskInstagramSettings(cur)
	if m.AppID != "111" || m.AppSecret != strings.Repeat("•", 10) || m.WebhookVerifyToken != strings.Repeat("•", 10) {
		t.Fatalf("%+v", m)
	}
	if got := maskInstagramSettings(models.InstagramSettings{}); got.AppSecret != "" {
		t.Fatal("empty secret must stay empty")
	}
	got := mergeInstagramSettings(cur, models.InstagramSettings{AppID: " 222 ", AppSecret: "", WebhookVerifyToken: strings.Repeat("•", 10)})
	if got != (models.InstagramSettings{AppID: "222", AppSecret: "S1", WebhookVerifyToken: "V1"}) {
		t.Fatalf("%+v", got)
	}
}

func TestInstagramSecretsEncryptedAtRest(t *testing.T) {
	db := testutil.NewDB(t, "cmd_instagram_settings")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	s, _ := setting.New(setting.Opts{DB: db, Lo: &lo, EncryptionKey: "0123456789abcdef0123456789abcdef"})
	if err := s.Update(models.InstagramSettings{AppID: "111", AppSecret: "S1", WebhookVerifyToken: "V1"}); err != nil {
		t.Fatal(err)
	}
	var raw string
	db.Get(&raw, `SELECT value #>> '{}' FROM settings WHERE key = 'instagram.app_secret'`)
	if raw == "S1" || !crypto.IsEncrypted(raw) {
		t.Fatalf("secret stored as %q", raw)
	}
	app := &App{setting: s}
	got, err := loadInstagramSettings(app)
	if err != nil || got.AppSecret != "S1" || got.WebhookVerifyToken != "V1" {
		t.Fatalf("%+v %v", got, err)
	}
}
```
`instagramSettingsSchema.test.js` (with `mockT` as in `features/admin/general/formSchema.test.js`):
```js
const valid = { app_id: '1234567890', app_secret: '', webhook_verify_token: 'a'.repeat(32) }
test('valid', () => expect(() => schema.parse(valid)).not.toThrow())
test('app id digits only', () => expect(() => schema.parse({ ...valid, app_id: 'abc' })).toThrow())
test('short verify token', () => expect(() => schema.parse({ ...valid, webhook_verify_token: 'short' })).toThrow())
test('masked token kept', () => expect(() => schema.parse({ ...valid, webhook_verify_token: '••••••••••' })).not.toThrow())
test('empty token allowed', () => expect(() => schema.parse({ ...valid, webhook_verify_token: '' })).not.toThrow())
```
The schema: `app_id: z.string().regex(/^\d*$/, t('admin.instagram.appID.invalid'))`, `app_secret: z.string().optional()`, `webhook_verify_token: z.string().refine(v => v === '' || v.includes('•') || v.length >= 16, t('admin.instagram.verifyToken.tooShort'))`.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./cmd -run 'TestInstagramURLs|TestMaskAndMergeInstagramSettings|TestInstagramSecretsEncryptedAtRest' -count=1 -v` fails to compile. `cd frontend && calm pnpm exec vitest run apps/main/src/features/admin/instagram/instagramSettingsSchema.test.js` fails: file not found.
- [ ] **Step 3: Implement** the signatures above and the frontend files. `InstagramIcon.vue` follows `WhatsAppIcon.vue` (`viewBox 0 0 24 24`, `fill="currentColor"`, `aria-label="Instagram"`, the Simple Icons Instagram path, which is CC0).

  i18n keys:
  - `"admin.instagram.title": "Instagram app"`
  - `"admin.instagram.help": "Paste the details of your Meta app (Instagram API with Instagram Login). Copy the two links below into the Meta app so Instagram can send messages here."`
  - `"admin.instagram.appID": "App ID"`
  - `"admin.instagram.appID.invalid": "The App ID is a number. Copy it from your Meta app."`
  - `"admin.instagram.appSecret": "App secret"`
  - `"admin.instagram.verifyToken": "Verify token"`
  - `"admin.instagram.verifyToken.generate": "Generate"`
  - `"admin.instagram.verifyToken.tooShort": "Use at least 16 characters, or press Generate."`
  - `"admin.instagram.webhookURL": "Webhook URL"`
  - `"admin.instagram.redirectURL": "Redirect URL"`
  - `"globals.terms.instagram": "Instagram"`
- [ ] **Step 4: Run, expect PASS** (both Step 2 commands).
- [ ] **Step 5: Commit**
```
git add cmd/instagram_settings.go cmd/instagram_settings_test.go cmd/handlers.go internal/setting/setting.go internal/setting/models/models.go i18n/en-US.json frontend/apps/main/src/components/icons/InstagramIcon.vue frontend/apps/main/src/views/admin/instagram frontend/apps/main/src/features/admin/instagram frontend/apps/main/src/api/index.js frontend/apps/main/src/router/index.js frontend/apps/main/src/constants/navigation.js frontend/apps/main/src/constants/navIcons.js
git commit -m "feat(instagram): add Instagram app settings page

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: Connect flow (authorize, callback, duplicate, reconnect) and New inbox tile

**Files:**
- Create: `cmd/instagram_oauth.go`, `cmd/instagram_oauth_test.go`, `cmd/instagram_harness_test.go`, `frontend/apps/main/src/features/admin/inbox/InstagramInboxForm.vue`
- Modify: `cmd/handlers.go` (after l.203), `cmd/inboxes.go:340-342` (`handleDeleteInbox`), `frontend/apps/main/src/api/index.js` (next to `initiateOAuthFlow` l.648), `views/admin/inbox/NewInbox.vue` (l.40-47 template, l.53-68 imports, l.99-119 `channels`), `views/admin/inbox/InboxList.vue:56-84`, `i18n/en-US.json`

**Interfaces:**
- Consumes: Task 2 client, Task 5 `loadInstagramSettings`, `instagramRedirectURL`, `FlowTypeNewInbox` and `FlowTypeReconnect` (`cmd/oauth.go:22-25`).
- Produces:
```go
var instagramConnectLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)} // keyed by instagram_id

func handleInstagramConnectStatus(r *fastglue.Request) error // {"configured": bool} = app id and secret both set
func handleInstagramAuthorize(r *fastglue.Request) error     // body {flow_type, inbox_id}; returns the authorize URL
func handleInstagramCallback(r *fastglue.Request) error      // wraps connectInstagramAccount, then r.Redirect(path, 302)
func startInstagramConnect(app *App, flowType string, inboxID int) (string, error) // stores Redis inbox_oauth:<state> (provider=instagram, redirect_uri, flow_type, inbox_id), 15 min TTL; error admin.inbox.instagram.error.notConfigured when settings are missing
func connectInstagramAccount(ctx context.Context, app *App, state, code string, reload func(int) error) (string, error) // returns the redirect path; a non-nil error means an invalid or expired state (handler answers 400 like cmd/oauth.go:141-151)
func unsubscribeInstagramAfterDelete(app *App, deleted imodels.Inbox) // best effort, recovers panics
```
Routes, all `perm(..., "inboxes:manage")`:
- `GET /api/v1/inboxes/instagram/status`
- `POST /api/v1/inboxes/instagram/authorize`
- `GET /api/v1/inboxes/instagram/callback`

The existing `/api/v1/inboxes/oauth/{provider}/*` handler rejects any provider other than google and microsoft, so Instagram gets its own routes with the same shape.

`connectInstagramAccount` order (pinned):
1. Read and delete the state (`HGetAll` then `Del`). An empty result is an error. `provider` must be `instagram`.
2. If the code is empty, return `/admin/inboxes?error=oauth_denied` (the handler checks `code` and `error` like `cmd/oauth.go:128-134`).
3. `ExchangeCode`, then `ExchangeLongLived`, then `GetMe(long.AccessToken)`. Any failure returns `/admin/inboxes?error=token_exchange_failed`.
4. `defer instagramConnectLocks.lock(profile.UserID)()`.
5. Scan `app.inbox.GetAll()` for Instagram inboxes with the same `instagram_id`.
   - `new_inbox` with a match returns `/admin/inboxes?error=instagram_already_connected`.
   - `reconnect`: a missing target returns `/admin/inboxes?error=inbox_not_found`. A target that is not Instagram or has another `instagram_id` returns `/admin/inboxes?error=instagram_account_mismatch`.
6. `Subscribe(Account{profile.UserID, long.AccessToken})` comes **before** any write. A failure returns `/admin/inboxes?error=instagram_subscribe_failed` and nothing is stored.
7. Write the config `{instagram_id, username, access_token, token_expires_at}`.
   - Reconnect: `app.inbox.UpdateConfig(target.ID, cfg)`, then `reload(target.ID)`, then `/admin/inboxes?success=instagram_reconnected`.
   - New: `app.inbox.Create(imodels.Inbox{Name: "@"+username, Channel: "instagram", Enabled: true, From: "", Config: cfg})`, then `reload(id)`, then `/admin/inboxes?success=instagram_connected`. A create error returns `/admin/inboxes?error=inbox_creation_failed`.
   - A reload error is logged only.

`handleDeleteInbox`: next to the WhatsApp line add `if recErr == nil && deleted.Channel == instagramChannel.ChannelInstagram { go unsubscribeInstagramAfterDelete(app, deleted) }`.

Frontend:
- `api.getInstagramConnectStatus()` and `api.startInstagramConnect(data)`.
- `NewInbox.vue`: a fourth tile `{ title: t('globals.terms.instagram'), subTitle: t('admin.inbox.instagram.help'), onClick: () => selectChannel('instagram'), icon: InstagramIcon }`, and `<InstagramInboxForm v-else-if="selectedChannel === 'instagram'" :isNewForm="true" />`.
- `InstagramInboxForm` new mode: on mount, fetch the status. If not configured, show a note (`admin.inbox.instagram.notConfigured`) with a router link to `instagram-settings`, and disable the button. The button "Continue with Instagram" calls `startInstagramConnect({ flow_type: 'new_inbox' })`, then `window.location.href = resp.data.data`. Errors go to a destructive toast via `handleHTTPError`.
- `InboxList.vue`: add error codes `instagram_already_connected`, `instagram_account_mismatch` and `instagram_subscribe_failed` to the if-chain, mapped to the keys below. Treat `successCode === 'instagram_reconnected'` like `oauth_reconnected`.

i18n:
- `"admin.inbox.instagram.help": "Connect an Instagram professional account to read and answer its direct messages."`
- `"admin.inbox.instagram.connect": "Continue with Instagram"`
- `"admin.inbox.instagram.notConfigured": "Add your Meta app details on the Instagram app page first."`
- `"admin.inbox.instagram.error.notConfigured": "The Instagram app is not set up yet. Add the App ID and App secret on the Instagram app page."`
- `"admin.inbox.instagram.error.alreadyConnected": "This Instagram account is already connected to another inbox."`
- `"admin.inbox.instagram.error.accountMismatch": "You signed in with a different Instagram account. Sign in with the account this inbox belongs to."`
- `"admin.inbox.instagram.error.subscribeFailed": "Instagram did not let us receive messages for this account. Check that the Meta app has messaging access, then try again."`

- [ ] **Step 1: Write the failing tests**

`cmd/instagram_harness_test.go`. Instagram tests share one harness:
```go
type fakeInstagram struct {
	*httptest.Server
	mu          sync.Mutex
	calls       map[string]int // "METHOD path" -> count
	meUserID    string         // default "17841400000000001"
	meUsername  string         // default "villa_agency"
	failSub     bool
	subDelay    time.Duration
	profile     string // JSON for GET /v26.0/<igsid>; default {"name":"Ayşe Yılmaz","username":"ayse.y"}
	mediaStatus int    // status for GET /media/*; default 200
	mediaBody   []byte // default 10 bytes of "x"
	sent        []map[string]any // decoded POST /v26.0/<id>/messages bodies
}
func newFakeInstagram(t *testing.T) *fakeInstagram // answers every endpoint in the Task 2 table, recording calls
// newInstagramTestApp: testInboxAppWithRedis(t,"live") + setting.New (same key) with app_id "APP1", app_secret "SECRET1",
// webhook_verify_token "VERIFY1"; app.instagramClient = instagram.New(app.lo) pointed at the fake;
// app.consts.Store(&constants{AppBaseURL: "https://desk.example.com", MaxFileUploadSizeMB: 20}).
func newInstagramTestApp(t *testing.T) (*App, *sqlx.DB, *miniredis.Miniredis, *fakeInstagram)
```
`cmd/instagram_oauth_test.go`:
```go
func TestConnectInstagramNewInbox(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	state, err := startInstagramConnectState(t, app, FlowTypeNewInbox, 0) // helper: calls startInstagramConnect, reads state= from the URL
	if err != nil {
		t.Fatal(err)
	}
	var reloaded []int
	got, err := connectInstagramAccount(t.Context(), app, state, "CODE1", func(id int) error { reloaded = append(reloaded, id); return nil })
	if err != nil || got != "/admin/inboxes?success=instagram_connected" {
		t.Fatalf("%q %v", got, err)
	}
	var name, cfg string
	db.QueryRow(`SELECT name, config::text FROM inboxes WHERE channel = 'instagram'`).Scan(&name, &cfg)
	if name != "@villa_agency" || !strings.Contains(cfg, `"instagram_id": "17841400000000001"`) || len(reloaded) != 1 || fake.calls["POST /v26.0/17841400000000001/subscribed_apps"] != 1 {
		t.Fatalf("name=%q cfg=%s reloaded=%v calls=%v", name, cfg, reloaded, fake.calls)
	}
	// A state works once.
	if _, err := connectInstagramAccount(t.Context(), app, state, "CODE1", func(int) error { return nil }); err == nil {
		t.Fatal("reused state must be rejected")
	}
}
```
Other tests, each asserting the exact redirect path:
- `TestConnectInstagramDuplicate`: an inbox with the same `instagram_id` exists. `new_inbox` gives `/admin/inboxes?error=instagram_already_connected`, no second inbox, and no subscribe call.
- `TestReconnectInstagramWrongAccount`: target config `instagram_id "999"`. Gives `/admin/inboxes?error=instagram_account_mismatch` and the target config is unchanged.
- `TestReconnectInstagramSameAccount`: gives `/admin/inboxes?success=instagram_reconnected`. Stored `access_token` is `"LONG1"` (decrypted by `GetDBRecord`), the expiry has moved, and `reload` got the target id.
- `TestConnectInstagramSubscribeFailure`: `fake.failSub = true` gives `/admin/inboxes?error=instagram_subscribe_failed` and zero Instagram inboxes.
- `TestStartInstagramConnectNotConfigured`: settings app id `""` gives an error equal to `app.i18n.T("admin.inbox.instagram.error.notConfigured")`. With settings set, the Redis TTL of `inbox_oauth:<state>` is greater than 14 min and at most 15 min.
- **Review Focus 5**, `TestConnectInstagramConcurrentSameAccount`: `fake.subDelay = 200ms`. Two states, two goroutines calling `connectInstagramAccount` at once. Exactly one result is `success=instagram_connected`, the other is `error=instagram_already_connected`, and there is exactly one Instagram inbox row.
- `TestUnsubscribeInstagramAfterDelete`: one `DELETE /v26.0/17841400000000001/subscribed_apps` call.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./cmd -run 'TestConnectInstagram|TestReconnectInstagram|TestStartInstagramConnect|TestUnsubscribeInstagram' -count=1 -v` fails to compile.
- [ ] **Step 3: Implement** the backend and frontend as specified.
- [ ] **Step 4: Run, expect PASS.** Same command.
- [ ] **Step 5: Commit**
```
git add cmd/instagram_oauth.go cmd/instagram_oauth_test.go cmd/instagram_harness_test.go cmd/handlers.go cmd/inboxes.go i18n/en-US.json frontend/apps/main/src/features/admin/inbox/InstagramInboxForm.vue frontend/apps/main/src/api/index.js frontend/apps/main/src/views/admin/inbox/NewInbox.vue frontend/apps/main/src/views/admin/inbox/InboxList.vue
git commit -m "feat(instagram): connect Instagram accounts with one button

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 7: Inbound guest messages (contacts, dedupe, conversation, media, stories, posts)

**Files:**
- Create: `cmd/instagram_webhook.go` (event processing part), `cmd/instagram_webhook_test.go`
- Modify: `cmd/instagram_harness_test.go` (add the ingest harness), `i18n/en-US.json`

**Interfaces:**
- Consumes: Task 3 events. Existing generic helpers, reused as they are: `app.conversation.AdvanceWhatsAppWindowForMessage(mid, at)` (dedupe and window repair keyed only by `source_id`), `app.conversation.ProcessIncomingWhatsAppMessage(msg, isNew, at)` (upload, insert, `last_inbound_at`, incoming hooks), `GetLatestOpenConversationForContact`, `GetReopenableConversationForContact`, `CreateConversation`, `app.user.GetContactIDByChannelIdentity`, `UpsertContactByChannelIdentity`, `GetContactOrVisitor`, plus `splitName` and `defaultMediaFilename` from `cmd/whatsapp_webhook.go`.
- Produces:
```go
var (
	errNoEnabledInstagramInbox = errors.New("no enabled instagram inbox for event")
	instagramGuestLocks        = &keyedLock{entries: make(map[string]*keyedLockEntry)} // key accountID+":"+guestID; serializes one guest's events
	instagramConversationLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)} // key contactID+":"+inboxID
	instagramMediaRetryDelay   = 2 * time.Second // var so tests can shorten it
)
const (
	instagramMediaAttemptTimeout = 3 * time.Minute
	instagramMediaMaxAttempts    = 3
)
type instagramMediaResult struct {
	Media      instagram.ParsedMedia
	Attachment *attachment.Attachment // nil when the download failed for good
}
func processInstagramPayload(ctx context.Context, app *App, payload *instagram.WebhookPayload) error // errors.Join over ingestInstagramEvent
func ingestInstagramEvent(ctx context.Context, app *App, ev instagram.ParsedEvent) error // this task: EventMessage only; other kinds are dropped with a debug log until Task 8
func ingestInstagramMessage(ctx context.Context, app *App, ev instagram.ParsedEvent) error
func resolveInstagramInbox(app *App, accountID string) (imodels.Inbox, instagramChannel.Config, error) // errNoEnabledInstagramInbox when unknown or disabled; a GetAll failure is a different, retryable error (same rule as resolveWhatsAppInbox)
func forEachEnabledInstagramInbox(app *App, fn func(rec imodels.Inbox, cfg instagramChannel.Config) bool) error
func instagramConfigForInbox(app *App, inboxID int) (instagramChannel.Config, error) // in-memory inbox first, then DB
func upsertInstagramContact(ctx context.Context, app *App, cfg instagramChannel.Config, igsid string) (int, error)
func fetchInstagramMedia(ctx context.Context, app *App, media []instagram.ParsedMedia) ([]instagramMediaResult, error)
func isPermanentInstagramMediaError(err error) bool // *APIError 4xx except 408/429; not network or timeout errors
func instagramMessageContent(app *App, ev instagram.ParsedEvent, results []instagramMediaResult) string
```
`ingestInstagramMessage` order (pinned):
1. `resolveInstagramInbox(ev.AccountID)`. `errNoEnabledInstagramInbox` gives a warning log and `nil` (no retry).
2. `defer instagramGuestLocks.lock(ev.AccountID+":"+ev.GuestID)()`.
3. `upsertInstagramContact`. If the contact is disabled, return `nil`.
4. If `AdvanceWhatsAppWindowForMessage(ev.MID, ev.Timestamp)` reports it exists, return `nil`. This runs **before** any download.
5. `fetchInstagramMedia`.
6. Lock the conversation, then: latest open conversation, else a reopenable one (`ReopenWindowHours > 0`), else `CreateConversation`.
7. Build the message: `Channel "instagram"`, incoming, `SenderTypeContact`, `ContentTypeText`, `SourceID = MID`, attachments from the successful results, and `Meta {"ig_unsupported": true}` only when `ev.Unsupported` and the content is the unsupported preview.
8. `ProcessIncomingWhatsAppMessage(msg, isNew, ev.Timestamp)`.

`upsertInstagramContact`:
- Return the existing identity's contact when there is one.
- Otherwise call `GetUserProfile` (10 s timeout; on error, keep going with an empty profile).
- Name: `splitName(profile.Name)`. If the name is empty and the username is not, use first name `"@"+username`. If both are empty, `splitName("")` gives `"Contact"`.
- `UpsertContactByChannelIdentity("instagram", igsid, &contact)`.
- Avatars are not fetched. Libredesk has no set-avatar-from-URL helper (`UpdateAvatar` takes an uploaded path).

`fetchInstagramMedia`:
- One `DownloadMedia` per media item, capped at `MaxFileUploadSizeMB`, with the retry loop of `fetchWhatsAppAttachments` (`cmd/whatsapp_webhook.go:345-382`) using the constants above.
- `ErrMediaTooLarge`, a permanent error or an empty body gives `Attachment = nil` and a warning.
- Non-permanent errors after the third attempt return the error, so the queue retries the job.
- File name: `defaultMediaFilename(kind, contentType)`, where `kind` is `image`, `video` or `audio` from the content-type prefix, else `document`.

`instagramMessageContent` (pinned, lines joined by `"\n"`):
1. Start with `ev.Text` if it is non-empty.
2. Then per result:
   - `story_mention`: `T("conversation.instagram.storyMention","link",url)`.
   - `story_reply`: `T("conversation.instagram.storyReply","link",url)`.
   - `post`: `T("conversation.instagram.sharedPost","link",url)`.
   - `reel`: `T("conversation.instagram.sharedReel","link",url)`.
   - Each of these four with `Attachment == nil` also adds `T("conversation.instagram.mediaExpired")`.
   - `image`, `video`, `audio`, `file` with `Attachment == nil` add `[image]`, `[video]`, `[audio]` or `[file]`. Successful plain media add no line.
3. If nothing was produced and `ev.Unsupported`, the content is `[unsupported Instagram message]`.

i18n:
- `"conversation.instagram.storyMention": "Mentioned us in their story: {link}"`
- `"conversation.instagram.storyReply": "Replied to our story: {link}"`
- `"conversation.instagram.sharedPost": "Shared a post: {link}"`
- `"conversation.instagram.sharedReel": "Shared a reel: {link}"`
- `"conversation.instagram.mediaExpired": "Instagram no longer has this media, so it could not be saved."`
- `"conversation.instagram.unsupportedMessage": "The guest sent something Instagram does not pass on to business tools. It is only visible in the Instagram app."`

- [ ] **Step 1: Write the failing tests**

Harness addition in `cmd/instagram_harness_test.go`:
```go
// withInstagramIngest wires what ingestion needs on top of newInstagramTestApp:
// user.New; user.CreateSystemUser(ctx, "", db); media.New over localfs.New{UploadPath: t.TempDir(), UploadURI: "/uploads",
// RootURL: func() string { return "http://localhost:9010" }, SigningKey: "test", Expiry: time.Hour};
// automation.New(Opts{DB, Lo, I18n}) with SetConversationStore(app.conversation), SetSystemUserID(system.ID) and go Run(ctx, 1);
// conversation.New(ws.NewHub(&lo, nil), i18n, stubSLA{}, nil, nil, app.inbox, app.user, nil, mediaMgr, app.setting, nil,
// engine, &template.Manager{}, noopWebhook{}, noopDispatcher{}, conversation.Opts{DB: db, Lo: &lo});
// instagramMediaRetryDelay = 10*time.Millisecond (restored in t.Cleanup).
// stubSLA returns (time.Time{}, sla.ErrLatestSLAEventNotFound) from SetLatestSLAEventMetAt and nil or zero values elsewhere;
// noopWebhook and noopDispatcher implement TriggerEvent/TriggerWebhook and Send with no effect.
func withInstagramIngest(t *testing.T, app *App, db *sqlx.DB)
func seedInstagramInbox(t *testing.T, db *sqlx.DB, accountID string, enabled bool) int // config {"instagram_id":accountID,"access_token":"LONG1"}
func igMessage(mid, guest, text string, media ...instagram.ParsedMedia) instagram.ParsedEvent // AccountID "17841400000000001", Timestamp now
```
`cmd/instagram_webhook_test.go`. Each test asserts DB rows with SQL:
```go
func TestInstagramTextMessageCreatesContactAndConversation(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	withInstagramIngest(t, app, db)
	inboxID := seedInstagramInbox(t, db, "17841400000000001", true)
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.1", "IGSID1", "Merhaba")); err != nil {
		t.Fatal(err)
	}
	if err := ingestInstagramEvent(t.Context(), app, igMessage("mid.2", "IGSID1", "Müsait mi?")); err != nil {
		t.Fatal(err)
	}
	var first, last string
	db.QueryRow(`SELECT u.first_name, u.last_name FROM users u JOIN contact_channel_identities i ON i.contact_id = u.id WHERE i.channel = 'instagram' AND i.identifier = 'IGSID1'`).Scan(&first, &last)
	var convs, msgs int
	db.Get(&convs, `SELECT COUNT(*) FROM conversations WHERE inbox_id = $1`, inboxID)
	db.Get(&msgs, `SELECT COUNT(*) FROM conversation_messages WHERE source_id IN ('mid.1','mid.2') AND type = 'incoming'`)
	var inbound sql.NullTime
	db.Get(&inbound, `SELECT last_inbound_at FROM conversations WHERE inbox_id = $1`, inboxID)
	if first != "Ayşe" || last != "Yılmaz" || convs != 1 || msgs != 2 || !inbound.Valid || fake.calls["GET /v26.0/IGSID1"] != 1 {
		t.Fatalf("first=%q last=%q convs=%d msgs=%d inbound=%v profileCalls=%d", first, last, convs, msgs, inbound, fake.calls["GET /v26.0/IGSID1"])
	}
}
```
Further tests:
- **Review Focus 1**, `TestInstagramRedeliveryStoresOnce`: one image event `mid.r`. Ingest it twice in sequence, then twice concurrently with `mid.r2`. Each mid has exactly 1 row, and `fake.calls["GET /media/a.jpg"]` (or `/media/b.jpg`) is exactly 1 per mid.
- `TestInstagramUsernameFallback`: profile `{"username":"ayse.y"}` gives first name `"@ayse.y"`.
- **Review Focus 3**, `TestInstagramEventForUnknownAccountIsDropped`: events for account `"999"` and for a disabled inbox's account return `nil`. Zero `instagram` identities, zero profile calls, zero messages.
- `TestInstagramSharedPostOnce`: a post event with one media item (`post`, `<fake>/media/p.jpg`) gives content `"Shared a post: <url>"` and 1 attachment row (`SELECT COUNT(*) FROM media WHERE model_id = <message id>`).
- `TestInstagramStoryReplyKeepsCopy`: text "Çok güzel" plus `story_reply` media gives content `"Çok güzel\nReplied to our story: <url>"` and 1 media row with `content_type` `image/jpeg`.
- `TestInstagramExpiredStoryGivesPlaceholder`: `fake.mediaStatus = 403`, `story_mention` media. Returns nil error. Content is `"Mentioned us in their story: <url>\nInstagram no longer has this media, so it could not be saved."` and there are 0 media rows.
- `TestInstagramMediaFailurePlaceholder`: status 404 on an `image` gives content `"[image]"`. Status 500 on every attempt makes `ingestInstagramEvent` return an error and stores no row.
- `TestInstagramOversizedMediaPlaceholder`: the harness cap is `MaxFileUploadSizeMB: 20`. Set `fake.mediaBody` to 21 MiB. A `video` gives content `"[video]"`, no error, and exactly 1 download call (no retries).
- `TestInstagramUnsupportedMessage`: `Unsupported: true`, no text. Content `"[unsupported Instagram message]"`, meta `ig_unsupported` is `true`.
- `TestInstagramNewConversationRunsAutomationRules`: insert an `ai_assistant` user and an automation rule:
  ```sql
  INSERT INTO automation_rules (name, type, events, rules) VALUES ('ig ai', 'new_conversation', '{}',
    '[{"group_operator":"OR","groups":[{"logical_op":"OR","rules":[{"field":"inbox","field_type":"conversation","operator":"equals","value":"<inboxID>"}]}],"actions":[{"type":"assign_user","value":["<aiUserID>"]}]}]')
  ```
  Call `engine.ReloadRules()`, ingest `mid.ai`, then poll every 100 ms for up to 5 s until `conversations.assigned_user_id = aiUserID`.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./cmd -run 'TestInstagram' -count=1 -v` fails to compile.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run, expect PASS.** Same command.
- [ ] **Step 5: Commit**
```
git add cmd/instagram_webhook.go cmd/instagram_webhook_test.go cmd/instagram_harness_test.go i18n/en-US.json
git commit -m "feat(instagram): store inbound Instagram messages, media, stories and posts

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 8: Phone-app echoes as team replies, and seen receipts

**Files:**
- Create: `internal/conversation/instagram.go` (this part), `internal/conversation/instagram_test.go`
- Modify: `internal/conversation/message.go:251-293` (extract `recordAgentReply`), `internal/conversation/queries.sql` (append), `internal/conversation/conversation.go` (bind queries in the `queries` struct near l.412), `cmd/instagram_webhook.go`, `cmd/instagram_webhook_test.go`

**Interfaces:**
- Produces in `internal/conversation`:
```go
// message.go: the body of sendOutgoingMessage from the GetConversation call to the automation call, moved unchanged
// except the automation guard becomes `if !message.IsAutomated()`. sendOutgoingMessage keeps
// `if message.SenderID != systemUser.ID { m.recordAgentReply(message) }`.
func (m *Manager) recordAgentReply(message models.Message)

// instagram.go
const InstagramAppReplyMetaKey = "instagram_app_reply"
func (m *Manager) RecordInstagramAppReply(msg models.Message) (models.Message, error)
// Sets Type outgoing, SenderType agent, SenderID system user, Status sent, Meta {"instagram_app_reply": true};
// uploadMessageAttachments, InsertMessage, then recordAgentReply. Never enters the send queue.
func (m *Manager) HasInFlightOutgoing(contactID, inboxID int) (bool, error)
func (m *Manager) ApplyInstagramSeen(mid string, at time.Time) error // unknown mid: nil
```
New queries (append to `queries.sql`, bind as `HasInFlightOutgoing *sqlx.Stmt \`query:"has-inflight-outgoing"\`` and `ApplyInstagramSeen ... "apply-instagram-seen"`):
```sql
-- name: has-inflight-outgoing
-- A reply we queued but whose provider message id is not stored yet.
SELECT EXISTS (
  SELECT 1 FROM conversation_messages m JOIN conversations c ON c.id = m.conversation_id
  WHERE c.contact_id = $1 AND c.inbox_id = $2 AND m.type = 'outgoing' AND m.private = false
    AND m.source_id IS NULL AND m.status IN ('pending', 'sent') AND m.created_at > NOW() - INTERVAL '2 minutes');

-- name: apply-instagram-seen
-- Instagram names the newest message the guest read, so everything we sent before it is read too.
WITH target AS (SELECT conversation_id, created_at FROM conversation_messages WHERE source_id = $1 LIMIT 1)
UPDATE conversation_messages m
SET meta = COALESCE(m.meta, '{}'::jsonb) || $2::jsonb, updated_at = NOW()
FROM target, conversations c
WHERE m.conversation_id = target.conversation_id AND c.id = m.conversation_id
  AND m.type = 'outgoing' AND m.private = false AND m.status = 'sent'
  AND m.created_at <= target.created_at
  AND COALESCE(m.meta->>'provider_status', '') NOT IN ('read', 'failed')
RETURNING m.uuid, c.uuid AS conversation_uuid, m.meta;
```
`ApplyInstagramSeen` patch: `{"provider_status":"read","provider_status_updated_at":ts,"provider_read_at":ts}` (RFC3339; `at` zero means now). Broadcast each returned row with `BroadcastMessageUpdate(convUUID, uuid, {"meta": stripCSATUUID(meta)})`.

- Produces in `cmd/instagram_webhook.go`:
```go
var (
	errInstagramEchoPending = errors.New("instagram echo is waiting for an in-flight send")
	instagramEchoWait       = 2 * time.Second // var for tests
)
const instagramEchoPoll = 250 * time.Millisecond
func ingestInstagramEcho(ctx context.Context, app *App, ev instagram.ParsedEvent) error
func applyInstagramSeenEvent(app *App, ev instagram.ParsedEvent) error // calls ApplyInstagramSeen(ev.MID, ev.Timestamp)
```
`ingestInstagramEvent` gains `case instagram.EventEcho` and `case instagram.EventSeen`.

`ingestInstagramEcho` order (pinned):
1. Resolve the inbox (drop when none).
2. Take the guest lock.
3. If `MessageExists(mid)`, return nil.
4. Get the contact with `upsertInstagramContact` (covers staff starting a DM from the phone).
5. If `HasInFlightOutgoing` is true, poll `MessageExists` every `instagramEchoPoll` until `instagramEchoWait` has passed.
   - Found: return nil.
   - Still unknown and still in flight: return `errInstagramEchoPending`. The stream keeps the delivery and retries after the reclaim idle time. Handlers are idempotent.
   - No longer in flight: continue.
6. Fetch media.
7. Lock the conversation and find or create it (no new-conversation hooks).
8. `RecordInstagramAppReply` with content `instagramMessageContent(...)`, `SourceID = mid`, `Channel "instagram"`, `InboxID`.

Only echoes with an in-flight send wait, so other events never stall a worker.

- [ ] **Step 1: Write the failing tests**

`internal/conversation/instagram_test.go` builds a `Manager` struct directly, as `TestQueueWhatsAppReplyVariables` does (`whatsapp_test.go:47-66`). It adds `slaStore: &recordingSLA{}` (records `SetLatestSLAEventMetAt` metrics), `automation` from `automation.New(...)` (not run) and `user.CreateSystemUser`.
```go
func TestRecordInstagramAppReplyCountsAsTeamReply(t *testing.T) {
	m, db, conv := newInstagramConversationTest(t) // open conversation in an instagram inbox, waiting_since set
	got, err := m.RecordInstagramAppReply(models.Message{ConversationID: conv.ID, ConversationUUID: conv.UUID, InboxID: conv.InboxID, Content: "Yes, it is free", ContentType: models.ContentTypeText, SourceID: null.StringFrom("mid.app.1"), Channel: "instagram"})
	if err != nil {
		t.Fatal(err)
	}
	var row struct {
		Type, Status, Sender string
		App                  bool
	}
	db.Get(&row, `SELECT m.type AS type, m.status AS status, u.email AS sender, (m.meta->>'instagram_app_reply')::bool AS app FROM conversation_messages m JOIN users u ON u.id = m.sender_id WHERE m.uuid = $1`, got.UUID)
	var firstReply sql.NullTime
	var waiting sql.NullTime
	db.QueryRow(`SELECT first_reply_at, waiting_since FROM conversations WHERE id = $1`, conv.ID).Scan(&firstReply, &waiting)
	sla := m.slaStore.(*recordingSLA)
	if row.Type != "outgoing" || row.Status != "sent" || row.Sender != "System" || !row.App || !firstReply.Valid || waiting.Valid || len(sla.metrics) != 1 || sla.metrics[0] != "next_response" {
		t.Fatalf("row=%+v first=%v waiting=%v sla=%v", row, firstReply, waiting, sla.metrics)
	}
}
```
- `TestHasInFlightOutgoing`: a pending outgoing message with `source_id NULL` created now gives true. The same with `source_id 'mid.x'` gives false. A private note gives false. `created_at` 3 minutes ago gives false.
- `TestApplyInstagramSeenMarksEarlierMessages`: three outgoing sent messages `o1 < o2 < o3` with sources `s1`, `s2`, `s3`. `ApplyInstagramSeen("s2", now)` gives `provider_status 'read'` on o1 and o2 and none on o3. `ApplyInstagramSeen("unknown", now)` returns nil.

`cmd/instagram_webhook_test.go`, added tests:
- `TestInstagramEchoOfOwnSendIsSkipped`: an outgoing row with `source_id 'mid.out.1'` exists. The echo `mid.out.1` adds no row.
- `TestInstagramEchoFromPhoneIsTeamReply`: echo `mid.phone.1`, text "Evet müsait", guest `IGSID1`, conversation open. One outgoing row: status `sent`, sender email `System`, `meta->>'instagram_app_reply' = 'true'`. `first_reply_at` is set, `waiting_since` is NULL, and no row has status `pending`.
- **Review Focus 2**, `TestInstagramEchoWaitsForInFlightSend` (`instagramEchoWait = 1s`):
  - (a) Insert a pending outgoing row with `source_id NULL`. Start `ingestInstagramEvent(echo mid.race)` in a goroutine. After 300 ms run `UPDATE conversation_messages SET source_id = 'mid.race', status = 'sent'`. The goroutine returns nil and the conversation has exactly 1 outgoing row.
  - (b) Same, but never update. It returns `errors.Is(err, errInstagramEchoPending)` and still 1 outgoing row.
- `TestInstagramSeenMarksRead`: a seen event for `mid.out.1` sets the row's `meta->>'provider_status' = 'read'`.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./internal/conversation -run 'TestRecordInstagramAppReply|TestHasInFlightOutgoing|TestApplyInstagramSeen' -count=1 -v` and `calm go test ./cmd -run 'TestInstagramEcho|TestInstagramSeen' -count=1 -v` fail to compile.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run, expect PASS.** Both commands, plus `calm go test ./internal/conversation -count=1` to show the `recordAgentReply` extraction broke nothing (only the pre-existing failures listed in Global Constraints may fail).
- [ ] **Step 5: Commit**
```
git add internal/conversation/instagram.go internal/conversation/instagram_test.go internal/conversation/message.go internal/conversation/queries.sql internal/conversation/conversation.go cmd/instagram_webhook.go cmd/instagram_webhook_test.go
git commit -m "feat(instagram): show phone-app replies once as team replies and apply seen receipts

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 9: Webhook routes and the Redis stream ingester

**Files:**
- Create: `cmd/instagram_ingester.go`, `cmd/instagram_ingester_test.go`
- Modify: `cmd/instagram_webhook.go` (HTTP handlers), `cmd/handlers.go` (after l.403), `cmd/main.go:146-151` (fields), `cmd/main.go:376-378` (start), `cmd/main.go:435-438` (close), `cmd/init.go:853-861` (`reloadInbox`)

**Interfaces:**
```go
const (
	instagramStream         = "libredesk:instagram:inbound"
	instagramStreamGroup    = "libredesk"
	instagramConsumer       = "ingester"
	instagramReclaimMinIdle = 10 * time.Minute
	instagramEnqueueTimeout = 5 * time.Second
)
type instagramJob struct{ Body json.RawMessage `json:"body"` }
type InstagramIngester struct{ queue *streamqueue.Queue }
func newInstagramIngester(app *App) (*InstagramIngester, error)
func (i *InstagramIngester) Run()
func (i *InstagramIngester) Close()
func (i *InstagramIngester) Enqueue(body []byte) error
func (i *InstagramIngester) handle(app *App) streamqueue.Handler // unparseable job or body: log and return nil; otherwise processInstagramPayload
func (app *App) igIngester() *InstagramIngester
func ensureInstagramIngester(app *App) error // starts only when an enabled instagram inbox exists; double-checked under app.instagramIngesterMu
func handleInstagramWebhookVerify(r *fastglue.Request) error
func handleInstagramWebhookEvent(r *fastglue.Request) error
// App gains: instagramIngester atomic.Pointer[InstagramIngester]; instagramIngesterMu sync.Mutex
```
Handlers mirror `cmd/whatsapp_webhook.go:52-127`, with settings in place of the inbox config:
- Verify: `hub.mode != "subscribe"` gives 400. An empty verify token setting or a mismatch gives 403. Otherwise 200 with the challenge as the body.
- Event: an empty app secret gives 403. A bad `X-Hub-Signature-256` gives 403. No ingester (after an on-demand `ensureInstagramIngester`) or an enqueue error gives 503. Otherwise 200 `{"status":"ok"}`.
- Settings are read per request with `loadInstagramSettings` (a primary-key lookup on a small table).

Routes:
- `g.GET("/webhooks/instagram", rateLimit(handleInstagramWebhookVerify, "public"))`
- `g.POST("/webhooks/instagram", handleInstagramWebhookEvent)`

`reloadInbox` also calls `ensureInstagramIngester` (log on error, like the WhatsApp line). In `main.go`, call it after `ensureWhatsAppIngester`, and on shutdown `if ing := app.igIngester(); ing != nil { lo.Info("shutting down instagram ingester"); ing.Close() }`.

- [ ] **Step 1: Write the failing tests** (`cmd/instagram_ingester_test.go`; handler requests built as `&fastglue.Request{RequestCtx: &fasthttp.RequestCtx{}, Context: app}`)
- `TestInstagramWebhookVerify`:
  - `hub.mode=subscribe&hub.verify_token=VERIFY1&hub.challenge=C123` gives status 200 and body `C123`.
  - Token `WRONG` gives 403.
  - `hub.mode=unsubscribe` gives 400.
- `TestInstagramWebhookEventSignature` (with an enabled inbox seeded, using `newInstagramTestApp`):
  - Body `{"object":"instagram","entry":[]}` with a header signed with `SECRET1` gives 200, and `mr.Stream(instagramStream)` has 1 entry whose `body` equals the request body.
  - Signed with `OTHER` gives 403 and no new entry.
- `TestInstagramWebhookEventRedisDown`: `testInboxAppWithRedis(t, "")` plus settings and a seeded inbox. A correctly signed body gives 503.
- `TestInstagramIngesterStaysOffWithoutInstagramInbox` / `TestInstagramIngesterStartsForInstagramInbox`: mirror `cmd/whatsapp_webhook_test.go:415-464`, with `instagramStream` and `app.igIngester()`.
- `TestInstagramHandleDropsUnusableJobs`: `"not json"` and `{"body":"\"x\""}` both give nil.
- `TestInstagramIngesterProcessesEnqueuedMessage`: with `withInstagramIngest`, enqueue a full payload with one guest message `mid.q1` and start `Run`. Within 5 s, one `incoming` row with `source_id 'mid.q1'` exists. `Close` in cleanup.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./cmd -run 'TestInstagramWebhook|TestInstagramIngester|TestInstagramHandleDrops' -count=1 -v` fails to compile.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run, expect PASS.** Same command.
- [ ] **Step 5: Commit**
```
git add cmd/instagram_ingester.go cmd/instagram_ingester_test.go cmd/instagram_webhook.go cmd/handlers.go cmd/main.go cmd/init.go
git commit -m "feat(instagram): receive Instagram webhooks through a Redis stream queue

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 10: Replies out (backend): QueueReply, window, failure, retry, seen on open, CSAT

**Files:**
- Modify: `internal/conversation/instagram.go`, `internal/conversation/instagram_test.go`, `internal/conversation/message.go:237` (failure record), `:336` (render case), `:684` (new `case` after the WhatsApp case), `internal/conversation/conversation.go:1976-1982` (CSAT branch) and the `queries` struct (bind `GetInstagramSeenTarget`), `internal/conversation/queries.sql:1127` and append, `cmd/conversation.go:470-488`, `cmd/instagram_webhook.go` (`markInstagramSeen`), `cmd/instagram_webhook_test.go`, `i18n/en-US.json`

**Interfaces:**
```go
// internal/conversation/instagram.go
const (
	instagramMaxTextLength = 1000            // Confirm against Meta docs (Instagram text message limit)
	instagramMaxImageBytes = 8 * 1024 * 1024 // Confirm against Meta docs (image attachment cap)
)
var instagramImageTypes = []string{"image/jpeg", "image/png"}
func (m *Manager) prepareInstagramOutbound(inboxRecord imodels.Inbox, conversationUUID, content string, media []mmodels.Media, metaMap map[string]any) error
func (m *Manager) sendInstagramCSAT(actorUserID int, conversation models.Conversation, csatUUID, csatURL string) error
func (m *Manager) InstagramSeenTarget(uuid string, userID int, messageUUID string) (int, string, error) // inbox id + guest IGSID of the latest unseen inbound message; zero values when none

// cmd/instagram_webhook.go
func markInstagramSeen(app *App, inboxID int, igsid string) // best effort, MetaCallTimeout
```
`prepareInstagramOutbound` checks, in this order, each returning `envelope.NewError(envelope.InputError, <key>)`:
1. Conversation inbox mismatch: `globals.messages.somethingWentWrong` (as WhatsApp does).
2. `GetChannelIdentity(contactID, "instagram") == ""`: `conversation.instagram.error.contactNotLinked`.
3. Window closed (reuse `m.whatsAppWindowOpen(contactID, inboxID)`, the same channel-agnostic 24h query): `conversation.instagram.error.windowClosed`.
4. More than one media item: `conversation.instagram.error.oneAttachment`.
5. Media type not in `instagramImageTypes`: `conversation.instagram.error.imageOnly`.
6. Media size over `instagramMaxImageBytes`: `conversation.instagram.error.imageTooLarge` (`Ts` with `size`=8).
7. Media plus non-blank text: `conversation.instagram.error.textWithImage`.
8. No media and blank text: `globals.messages.messageOrAttachmentRequired`.
9. `utf8.RuneCountInString(stringutil.HTML2Text(content)) > 1000`: `conversation.instagram.error.tooLong` (`Ts` with `limit`).

Then it writes `metaMap["instagram"] = json.RawMessage(<SendMeta{RecipientID}>)`.

Edits in shared files (each a small additive branch):
- `QueueReply`: `case inbox.ChannelInstagram: if err := m.prepareInstagramOutbound(inboxRecord, conversationUUID, content, media, metaMap); err != nil { return models.Message{}, err }`.
- `RenderMessageInTemplate`: `case inbox.ChannelLiveChat, inbox.ChannelWhatsApp, inbox.ChannelInstagram:`.
- `sendOutgoingMessage` l.237: `if inb.Channel() == inbox.ChannelWhatsApp || inb.Channel() == inbox.ChannelInstagram { m.RecordWhatsAppSendFailure(...) }`. That function is a channel-agnostic meta merge.
- `queries.sql:1127`: `CASE WHEN inb.channel IN ('whatsapp', 'instagram') THEN NULL ELSE m.source_id END`.
- New query `get-instagram-seen-target`: a copy of `get-whatsapp-read-receipt-target` (l.1179-1193) with `i.channel = 'instagram'`, selecting `c.inbox_id, c.contact_id`. `InstagramSeenTarget` then resolves the IGSID with `GetChannelIdentity`.
- `SendCSATReply`: after the WhatsApp branch, `if inb.Channel == inbox.ChannelInstagram { ...GetAppRootURL...; return m.sendInstagramCSAT(actorUserID, conversation, csatResp.UUID, m.csatStore.MakePublicURL(appRootURL, csatResp.UUID)) }`.
  - `sendInstagramCSAT`: when the window is open, `QueueReply` with content `T("conversation.instagram.csatMessage","link",url)` and meta `{is_csat, is_automated, csat_uuid}`.
  - When the window is closed, log at info level and return nil. The existing CSAT-not-sent activity text names WhatsApp, so it is not reused.
- `cmd/conversation.go`: after the WhatsApp `if`, add `else if conv.InboxChannel == instagramChannel.ChannelInstagram { readInboxID, readIGSID, err = app.conversation.InstagramSeenTarget(uuid, auser.ID, req.MessageUUID) ... }`. After the update, `if readIGSID != "" { go markInstagramSeen(app, readInboxID, readIGSID) }`.

The New conversation dialog needs no change: `validateCreateConversationRequest`'s default case already rejects Instagram (`cmd/conversation.go:1123`), and `CreateConversation.vue` only lists email and WhatsApp inbox options.

i18n:
- `"conversation.instagram.error.contactNotLinked": "This contact has no Instagram account linked, so we cannot reply on Instagram."`
- `"conversation.instagram.error.windowClosed": "The 24-hour reply window has closed. You can reply again after the guest sends a new message."`
- `"conversation.instagram.error.oneAttachment": "Instagram takes one photo per message."`
- `"conversation.instagram.error.imageOnly": "Instagram replies can only include JPEG or PNG photos."`
- `"conversation.instagram.error.imageTooLarge": "This photo is larger than {size} MB, the Instagram limit."`
- `"conversation.instagram.error.textWithImage": "Send the text and the photo as separate messages on Instagram."`
- `"conversation.instagram.error.tooLong": "Instagram messages can be up to {limit} characters."`
- `"conversation.instagram.csatMessage": "Your conversation has been resolved. How did we do? Rate your experience: {link}"`

- [ ] **Step 1: Write the failing tests**

`internal/conversation/instagram_test.go`:
```go
func TestQueueInstagramReply(t *testing.T) {
	m, db, conv := newInstagramReplyTest(t) // instagram inbox, contact linked to IGSID1, last_inbound_at = NOW()
	msg, err := m.QueueReply(nil, conv.InboxID, conv.AgentID, conv.ContactID, conv.UUID, "<p>Merhaba</p>", nil, nil, nil, "", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Instagram instagramChannel.SendMeta `json:"instagram"`
	}
	json.Unmarshal(msg.Meta, &meta)
	if meta.Instagram.RecipientID != "IGSID1" || msg.Status != models.MessageStatusPending {
		t.Fatalf("%+v %s", meta, msg.Status)
	}
	for _, tc := range []struct {
		name    string
		setup   string
		content string
		media   []mmodels.Media
		wantKey string
	}{
		{"window closed", `UPDATE conversations SET last_inbound_at = NOW() - INTERVAL '25 hours'`, "Hi", nil, "conversation.instagram.error.windowClosed"},
		{"two photos", "", "", []mmodels.Media{{Filename: "a.png", ContentType: "image/png", Size: 10}, {Filename: "b.png", ContentType: "image/png", Size: 10}}, "conversation.instagram.error.oneAttachment"},
		{"pdf", "", "", []mmodels.Media{{Filename: "a.pdf", ContentType: "application/pdf", Size: 10}}, "conversation.instagram.error.imageOnly"},
		{"text with photo", "", "Hi", []mmodels.Media{{Filename: "a.png", ContentType: "image/png", Size: 10}}, "conversation.instagram.error.textWithImage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != "" {
				db.MustExec(tc.setup)
				t.Cleanup(func() { db.MustExec(`UPDATE conversations SET last_inbound_at = NOW()`) })
			}
			_, err := m.QueueReply(tc.media, conv.InboxID, conv.AgentID, conv.ContactID, conv.UUID, tc.content, nil, nil, nil, "", map[string]any{})
			if err == nil || err.Error() != m.i18n.T(tc.wantKey) {
				t.Fatalf("got %v", err)
			}
		})
	}
}
```
Also:
- `TestQueueInstagramReplyTooLong`: 1001 `x` characters give an error containing `"1000"`.
- `TestQueueInstagramReplyContactNotLinked`: a contact with no identity gives `conversation.instagram.error.contactNotLinked`.
- `TestRenderMessageInTemplateInstagram`: `m.RenderMessageInTemplate("instagram", &models.Message{Content: "x"})` returns nil.
- `TestMarkPendingForRetryClearsInstagramSourceID`: an outgoing `failed` row with `source_id 'mid.f'` in an instagram inbox. After `MarkMessageAsPending(uuid)`, `source_id` is NULL and status is `pending`.
- `TestSendOutgoingInstagramFailureIsRecorded`: `inboxStore` is a stub embedding `*inbox.Manager` whose `Get` returns a fake `inbox.Inbox` with `Channel() "instagram"` and `Send` returning `errors.New("meta down")`. After `sendOutgoingMessage(msg)`, the row has status `failed` and `meta->>'provider_failure_reason' = 'meta down'`.
- `TestSendInstagramCSAT`: window open gives 1 outgoing message whose `text_content` contains the CSAT URL and `meta->>'is_csat' = 'true'`. Window closed gives 0 messages and a nil error.
- `TestInstagramSeenTarget`: an unseen incoming message gives `(inboxID, "IGSID1")`. After `UpdateUserLastSeen` it gives `(0, "")`.

`cmd/instagram_webhook_test.go`: `TestMarkInstagramSeenCallsMeta`. The fake received one body `{"recipient":{"id":"IGSID1"},"sender_action":"mark_seen"}`.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./internal/conversation -run 'Instagram|TestMarkPendingForRetryClearsInstagramSourceID|TestSendOutgoingInstagramFailureIsRecorded' -count=1 -v` fails to compile.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run, expect PASS.** That command, `calm go test ./cmd -run TestMarkInstagramSeenCallsMeta -count=1 -v`, and `calm go test ./internal/conversation -count=1` (no new failures).
- [ ] **Step 5: Commit**
```
git add internal/conversation/instagram.go internal/conversation/instagram_test.go internal/conversation/message.go internal/conversation/conversation.go internal/conversation/queries.sql cmd/conversation.go cmd/instagram_webhook.go cmd/instagram_webhook_test.go i18n/en-US.json
git commit -m "feat(instagram): reply to Instagram guests within the 24-hour window

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 11: Composer (frontend): window banner, image-only, split parts

**Files:**
- Create: `frontend/apps/main/src/features/conversation/instagramWindow.js`, `instagramWindow.test.js`, `InstagramComposer.vue`
- Modify: `features/conversation/Conversation.vue:104-105,133,196-198`, `ReplyBox.vue:192,277-306,534-542,611-616`, `ReplyBoxContent.vue:204-205,375-379`, `ReplyBoxMenuBar.vue:187-188,231`, `i18n/en-US.json`

**Interfaces (Produces):**
```js
export const INSTAGRAM_CHANNEL = 'instagram'
export const INSTAGRAM_WINDOW_MS = 24 * 60 * 60 * 1000
export const INSTAGRAM_CLOSING_SOON_MS = 4 * 60 * 60 * 1000
export const INSTAGRAM_MEDIA_ACCEPT = '.jpg,.jpeg,.png'
export const INSTAGRAM_IMAGE_TYPES = ['image/jpeg', 'image/png']
export const INSTAGRAM_MAX_IMAGE_BYTES = 8 * 1024 * 1024
export const instagramWindowRemainingMs = (conversation, now = Date.now()) => number // 0 when there is no contact_last_inbound_at or it has expired
export const isInstagramWindowOpen = (conversation, now = Date.now()) => boolean
export const isInstagramWindowClosingSoon = (conversation, now = Date.now()) => boolean
export const formatWindowRemaining = (ms) => string // "3h 5m" or "45m"; '' when ms <= 0
export const instagramFileProblem = (file) => null | 'type' | 'size' // file.type, file.size
export const buildInstagramReplyParts = (content, hasText, files) => [{ content, attachments }] // text part first (only when hasText), then one part per file with content ''
```
UI wiring:
- `Conversation.vue`: `const isInstagramChannel = computed(() => conversationStore.current?.inbox_channel === INSTAGRAM_CHANNEL)`, and add `<InstagramComposer v-else-if="isInstagramChannel && canCompose" />` between the WhatsApp composer and `ReplyBox`.
- `InstagramComposer.vue`: copies the banner half of `WhatsAppComposer.vue` (l.1-21, ticker l.80-115). It has no template picker. Closed banner: `conversation.instagram.windowClosed.title` plus `conversation.instagram.windowClosed.description`. Closing-soon banner: `conversation.instagram.windowClosing` with `{time}`. Then `<ReplyBox v-model:messageType="messageType" />`.
- `ReplyBox.vue`:
  - In the send path, block non-private Instagram replies when `!isInstagramWindowOpen(...)` (toast `conversation.instagram.error.windowClosed`).
  - The file validation wrapper also rejects Instagram files where `instagramFileProblem` is not null (toasts `conversation.instagram.error.imageOnly` or `conversation.instagram.error.imageTooLarge` with `{size: 8}`).
  - The parts builder uses `buildInstagramReplyParts(savedContent, hasTextContent.value, mediaFiles.value)` for non-private Instagram replies with media.
- `ReplyBoxContent.vue` passes `:isInstagram="isInstagramReply"`. `ReplyBoxMenuBar.vue` gains `isInstagram: Boolean` and `attachmentAccept` returns `INSTAGRAM_MEDIA_ACCEPT` when it is set.

i18n:
- `"conversation.instagram.windowClosed.title": "24-hour reply window closed"`
- `"conversation.instagram.windowClosed.description": "Instagram only allows replies within 24 hours of the guest's last message. You can reply again when they write."`
- `"conversation.instagram.windowClosing": "Reply window closes in {time}."`

- [ ] **Step 1: Write the failing test** (`instagramWindow.test.js`)
```js
const NOW = Date.parse('2026-11-21T12:00:00Z')
const conv = (iso) => ({ contact_last_inbound_at: iso })
describe('instagram window', () => {
  it('open 1h after the last message', () => expect(isInstagramWindowOpen(conv('2026-11-21T11:00:00Z'), NOW)).toBe(true))
  it('closed after 24h', () => expect(isInstagramWindowOpen(conv('2026-11-20T11:59:59Z'), NOW)).toBe(false))
  it('closed without inbound', () => expect(isInstagramWindowOpen({}, NOW)).toBe(false))
  it('remaining ms', () => expect(instagramWindowRemainingMs(conv('2026-11-20T13:00:00Z'), NOW)).toBe(60 * 60 * 1000))
  it('closing soon under 4h', () => expect(isInstagramWindowClosingSoon(conv('2026-11-20T15:00:00Z'), NOW)).toBe(true))
  it('not closing soon at 5h', () => expect(isInstagramWindowClosingSoon(conv('2026-11-20T17:00:00Z'), NOW)).toBe(false))
  it('formats', () => { expect(formatWindowRemaining(3 * 3600000 + 5 * 60000)).toBe('3h 5m'); expect(formatWindowRemaining(45 * 60000)).toBe('45m'); expect(formatWindowRemaining(0)).toBe('') })
})
describe('instagram files and parts', () => {
  it('rejects pdf', () => expect(instagramFileProblem({ type: 'application/pdf', size: 1 })).toBe('type'))
  it('rejects 9 MB png', () => expect(instagramFileProblem({ type: 'image/png', size: 9 * 1024 * 1024 })).toBe('size'))
  it('accepts jpeg', () => expect(instagramFileProblem({ type: 'image/jpeg', size: 1024 })).toBe(null))
  it('text first, one part per photo', () => {
    const a = { id: 1 }, b = { id: 2 }
    expect(buildInstagramReplyParts('<p>Hi</p>', true, [a, b])).toEqual([
      { content: '<p>Hi</p>', attachments: [] }, { content: '', attachments: [a] }, { content: '', attachments: [b] }])
  })
  it('no empty text part', () => expect(buildInstagramReplyParts('<p></p>', false, [{ id: 1 }])).toEqual([{ content: '', attachments: [{ id: 1 }] }]))
})
```
- [ ] **Step 2: Run, expect FAIL.** `cd frontend && calm pnpm exec vitest run apps/main/src/features/conversation/instagramWindow.test.js` fails: cannot resolve `./instagramWindow`.
- [ ] **Step 3: Implement** the helpers and the UI wiring above.
- [ ] **Step 4: Run, expect PASS.** Same command.
- [ ] **Step 5: Commit**
```
git add frontend/apps/main/src/features/conversation/instagramWindow.js frontend/apps/main/src/features/conversation/instagramWindow.test.js frontend/apps/main/src/features/conversation/InstagramComposer.vue frontend/apps/main/src/features/conversation/Conversation.vue frontend/apps/main/src/features/conversation/ReplyBox.vue frontend/apps/main/src/features/conversation/ReplyBoxContent.vue frontend/apps/main/src/features/conversation/ReplyBoxMenuBar.vue i18n/en-US.json
git commit -m "feat(instagram): Instagram composer with reply window and photo rules

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 12: Daily token renewal, auth-error flag, edit page with Reconnect

**Files:**
- Create: `cmd/instagram_token.go`, `cmd/instagram_token_test.go`, `frontend/apps/main/src/features/admin/inbox/instagramFormSchema.js`, `instagramFormSchema.test.js`
- Modify: `cmd/main.go:376,386` (hook and worker), `features/admin/inbox/InstagramInboxForm.vue` (edit mode), `views/admin/inbox/EditInbox.vue:33-39,49,125-142`, `i18n/en-US.json`

**Interfaces:**
```go
const (
	instagramTokenRefreshInterval = 24 * time.Hour
	instagramTokenRefreshDelay    = 2 * time.Minute
	instagramTokenRefreshWindow   = 10 * 24 * time.Hour
	instagramTokenRefreshTimeout  = 30 * time.Second
)
func instagramTokenRefreshWorker(ctx context.Context, app *App) // initial timer, then ticker, like whatsappTemplateSyncWorker (cmd/whatsapp_template.go:22-41); calls refreshInstagramTokens(ctx, app, func(id int) error { return reloadInbox(app, id) })
func refreshInstagramTokens(ctx context.Context, app *App, reload func(int) error)
func makeInstagramAuthErrorHook(app *App) func(acc instagram.Account) // flags the inbox whose instagram_id matches in app.inboxAuthErrors, like makeWhatsAppAuthErrorHook
```
`refreshInstagramTokens`, per enabled Instagram inbox (pinned):
1. `TokenExpiresAt` more than 10 days away: skip.
2. Already expired: flag `inboxAuthErrors` (LoadOrStore with an error log) and skip, without calling Meta.
3. `RefreshToken`.
   - Auth error (`instagram.IsAuthError`): flag the inbox.
   - Any other error: warn and keep the old token, without flagging (retried next day).
4. On success, `UpdateConfig(id, cfg with new token and expiry)`. A failure is logged; the old token still works until it expires.
5. Then `reload(id)`. A failure is logged; the new config is already saved.

`main.go`: `igClient.SetAuthErrorHook(makeInstagramAuthErrorHook(app))` next to l.376, and `go instagramTokenRefreshWorker(ctx, app)` next to l.386. `TokenInvalid` is already set for every channel by `setComputedInboxFieldsWithRoot` (`cmd/inboxes.go:105-106`), and `reloadInbox` clears the flag after a reconnect.

Edit page:
- `EditInbox.vue` renders `<InstagramInboxForm :initialValues="inbox" :submitForm="submitForm" :isLoading="isLoading" v-else-if="inbox.channel === 'instagram'" />`.
- Its `submitForm` gains an `instagram` branch with payload `{ name, channel: 'instagram', enabled, csat_enabled, prompt_tags_on_reply, reopen_window_hours, config: {} }`. The backend keeps the stored config (Task 4).
- `InstagramInboxForm` edit mode:
  - A `token_invalid` destructive notice (`admin.inbox.instagram.tokenInvalid`).
  - Read-only "Account" `@{config.username}` and "Key renews before" `formatDate(config.token_expires_at)`, using the date helper `EditInbox`'s other forms already use.
  - Fields name, enabled, csat_enabled, prompt_tags_on_reply, reopen_window_hours with the WhatsApp form's labels and descriptions.
  - A "Reconnect" button: `startInstagramConnect({ flow_type: 'reconnect', inbox_id: id })`, then `window.location.href`.

i18n:
- `"admin.inbox.instagram.account": "Instagram account"`
- `"admin.inbox.instagram.tokenExpires": "Connection renews automatically before"`
- `"admin.inbox.instagram.reconnect": "Reconnect"`
- `"admin.inbox.instagram.tokenInvalid": "Instagram stopped accepting this inbox's connection. Messages will not arrive or send until you press Reconnect and sign in again."`

- [ ] **Step 1: Write the failing tests**

`cmd/instagram_token_test.go` (harness from Task 6; seed inboxes with explicit `token_expires_at`):
```go
func TestRefreshInstagramTokensRenewsSoonExpiring(t *testing.T) {
	app, db, _, fake := newInstagramTestApp(t)
	soon := seedInstagramInboxExpiring(t, app, "1001", "OLD1", time.Now().Add(5*24*time.Hour))
	far := seedInstagramInboxExpiring(t, app, "1002", "OLD2", time.Now().Add(40*24*time.Hour))
	var reloaded []int
	refreshInstagramTokens(t.Context(), app, func(id int) error { reloaded = append(reloaded, id); return nil })
	recSoon, _ := app.inbox.GetDBRecord(soon)
	recFar, _ := app.inbox.GetDBRecord(far)
	var s, f instagramChannel.Config
	json.Unmarshal(recSoon.Config, &s)
	json.Unmarshal(recFar.Config, &f)
	if s.AccessToken != "LONG2" || time.Until(s.TokenExpiresAt) < 59*24*time.Hour || f.AccessToken != "OLD2" || !reflect.DeepEqual(reloaded, []int{soon}) || fake.calls["GET /refresh_access_token"] != 1 {
		t.Fatalf("soon=%+v far=%+v reloaded=%v calls=%v", s, f, reloaded, fake.calls)
	}
	_ = db
}
```
- **Review Focus 4**, `TestRefreshInstagramTokensPartialFailures`:
  - (a) Fake answers 500 on refresh: the token stays `OLD1`, `app.inboxAuthErrors.Load(id)` is false, and `reload` is not called.
  - (b) Fake answers 200 but `reload` returns an error: the stored token is `LONG2`, and a second `refreshInstagramTokens` makes no new refresh call (the expiry is now far away).
- `TestRefreshInstagramTokensFlagsAuthErrorAndExpired`: refresh answering 400 with code 190 flags the inbox. An inbox whose `token_expires_at` is an hour in the past is flagged with no refresh call for it.
- `TestInstagramAuthErrorHookFlagsMatchingInbox`: calling the hook with `Account{InstagramID:"1001"}` flags only that inbox.

`instagramFormSchema.test.js`: `{ name: 'IG', reopen_window_hours: '24' }` parses, with `reopen_window_hours === 24`. `{ name: '' }` throws. `{ name: 'IG', reopen_window_hours: -1 }` throws.

- [ ] **Step 2: Run, expect FAIL.** `calm go test ./cmd -run 'TestRefreshInstagramTokens|TestInstagramAuthErrorHook' -count=1 -v` fails to compile. `cd frontend && calm pnpm exec vitest run apps/main/src/features/admin/inbox/instagramFormSchema.test.js` fails.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run, expect PASS** (both commands).
- [ ] **Step 5: Commit**
```
git add cmd/instagram_token.go cmd/instagram_token_test.go cmd/main.go frontend/apps/main/src/features/admin/inbox/InstagramInboxForm.vue frontend/apps/main/src/features/admin/inbox/instagramFormSchema.js frontend/apps/main/src/features/admin/inbox/instagramFormSchema.test.js frontend/apps/main/src/views/admin/inbox/EditInbox.vue i18n/en-US.json
git commit -m "feat(instagram): renew Instagram keys daily and offer Reconnect when they fail

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 13: Icons, labels, filters, delivery status, message labels

**Files:**
- Modify: `frontend/apps/main/src/constants/channelIcons.js`, `views/admin/inbox/InboxList.vue:107-111`, `composables/useConversationFilters.js:131-135`, `features/conversation/message/messageDeliveryStatus.js:4`, `messageDeliveryStatus.test.js`, `features/conversation/message/MessageBubble.vue:15-37,97-102`, `FOLLOWUPS.md`, `i18n/en-US.json`

**Interfaces:**
- `CHANNEL_ICONS.instagram = InstagramIcon`; `CHANNEL_LABEL_KEYS.instagram = 'globals.terms.instagram'`. The filter option is `{ label: t('globals.terms.instagram'), value: 'instagram' }` (WhatsApp is not in that list today, so only Instagram is added).
- `getMessageDeliveryStatus`: change the WhatsApp check to `['whatsapp', 'instagram'].includes(conversation?.inbox_channel)`.
- `MessageBubble.vue`:
  - When `message.meta?.instagram_app_reply`, the author row shows `t('conversation.instagram.sentFromApp')` as plain text (no link, since the System user is not an agent to edit). Add `v-if="isInstagramAppReply"` before the existing `router-link` chain, with `const isInstagramAppReply = computed(() => !!props.message.meta?.instagram_app_reply)`.
  - The content block gains `v-else-if="message.meta?.ig_unsupported"`, showing `t('conversation.instagram.unsupportedMessage')` next to the WhatsApp branch.
- i18n: `"conversation.instagram.sentFromApp": "Sent from Instagram app"`.
- `FOLLOWUPS.md`: remove "no Instagram" from the "Missing vs TourX Chats" line. Add:
  - "Instagram: guest avatars are not fetched (Libredesk has no set-avatar-from-URL helper)."
  - "Instagram: live check with a real account and the owner's Meta app (App Review, Advanced Access) is pending."

- [ ] **Step 1: Write the failing test** (append to `messageDeliveryStatus.test.js`)
```js
it('shows read for instagram from provider status', () => {
  const msg = { status: 'sent', meta: { provider_status: 'read' } }
  expect(getMessageDeliveryStatus(msg, 'outgoing', { inbox_channel: 'instagram' })).toBe('read')
})
it('shows sent for instagram without provider status', () => {
  expect(getMessageDeliveryStatus({ status: 'sent', meta: {} }, 'outgoing', { inbox_channel: 'instagram' })).toBe('sent')
})
```
- [ ] **Step 2: Run, expect FAIL.** `cd frontend && calm pnpm exec vitest run apps/main/src/features/conversation/message/messageDeliveryStatus.test.js`: the first new test gets `'sent'`.
- [ ] **Step 3: Implement** the changes above.
- [ ] **Step 4: Run, expect PASS.** Same command.
- [ ] **Step 5: Commit**
```
git add frontend/apps/main/src/constants/channelIcons.js frontend/apps/main/src/views/admin/inbox/InboxList.vue frontend/apps/main/src/composables/useConversationFilters.js frontend/apps/main/src/features/conversation/message/messageDeliveryStatus.js frontend/apps/main/src/features/conversation/message/messageDeliveryStatus.test.js frontend/apps/main/src/features/conversation/message/MessageBubble.vue FOLLOWUPS.md i18n/en-US.json
git commit -m "feat(instagram): Instagram icon, labels, filter and read receipts in the UI

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 14: Whole-feature verification

**Files:** none changed unless a check fails. Fix inside the owning task's files and commit with that task's message prefix.

- [ ] **Step 1: Build and vet.** `calm go build ./...` and `calm go vet ./cmd/... ./internal/instagram/... ./internal/inbox/... ./internal/conversation/...`. Expect no output.
- [ ] **Step 2: Focused Go tests**, DSN exported and containers started:
  `calm go test ./internal/instagram/... ./internal/inbox/... ./internal/migrations/... -count=1 -v`
  `calm go test ./internal/conversation -count=1 -v`
  `calm go test ./cmd -run 'Instagram|TestMigList|TestForkMigration|TestValidateInboxRejectsManualInstagramInbox|TestMarkPendingForRetry' -count=1 -v`
  Expect every Instagram test `PASS` and none `SKIP`. Only the failures listed in Global Constraints may appear.
- [ ] **Step 3: Vitest.** `cd frontend && calm pnpm exec vitest run apps/main/src/features/conversation/instagramWindow.test.js apps/main/src/features/admin/instagram apps/main/src/features/admin/inbox/instagramFormSchema.test.js apps/main/src/features/conversation/message/messageDeliveryStatus.test.js`. Expect all pass.
- [ ] **Step 4: Run the app locally on port 9010** (`config.toml` `address = "127.0.0.1:9010"`, DB on 5452, Redis on 6399):
  1. `calm go run ./cmd --upgrade --yes`. Expect `running migration v2.10.0-rc.3.tp.1`.
  2. `make run-backend` in the background.
  3. `cd frontend && LD_API_TARGET=http://127.0.0.1:9010 LD_WS_TARGET=ws://127.0.0.1:9010 pnpm dev:main` in the background.
  4. Log in with the local login recorded in the repo's `.env` (do not print it).
  5. In the browser, at desktop width and at 375 px:
     - Admin → Channel → **Instagram app**: save App ID `1234567890`, a secret, and a generated token. Reload: the secret and token show masked, the URLs show `<root>/webhooks/instagram` and `<root>/api/v1/inboxes/instagram/callback`, and copy works. Saving `abc` as App ID shows the error.
     - Inboxes → New inbox: the **Instagram** tile opens the form. With settings cleared, the note and disabled button show. With settings saved, the button sends the browser to `instagram.com/oauth/authorize?...client_id=1234567890...` (stop there; the login is the owner's).
     - `curl -s 'http://127.0.0.1:9010/webhooks/instagram?hub.mode=subscribe&hub.verify_token=<token>&hub.challenge=ok'` prints `ok`. An unsigned POST returns 403.
  6. Take screenshots of the settings page and the New inbox tile for review.
- [ ] **Step 5: Clean up.** Stop the backend and Vite processes started here. `docker stop tpdesk_db tpdesk_redis` only if this task started them.
- [ ] **Step 6: Report** the commands and results, the screenshots, and the hand-off: the live Meta check (real account, App Review) is the owner's, as `FOLLOWUPS.md` records.

---

## Self-review

| Spec item | Task |
|---|---|
| Goal 1, one-click connect; §3 authorize, callback, duplicate, reconnect, perms, disconnect | 6 |
| Goal 2, receive text, media, story replies and mentions, posts and reels with own copies; §4 media, share once, unsupported | 3, 7 |
| Goal 3, reply with text and images; §5 QueueReply, window, render, failure, UI banner and blocking | 10, 11 |
| Goal 4, phone-app replies once, as team replies with the fixed label; ~2 s echo race | 8, 13 |
| Goal 5, AI via automation rules; new-conversation and message hooks fire | 7 (`TestInstagramNewConversationRunsAutomationRules`), 8 (`lastIsInboundContact` sees an outgoing agent row) |
| Goal 6, read receipts | 8 (seen), 13 (UI) |
| Goal 7, daily renewal, needs-reconnect flag, Reconnect | 12 |
| Goal 8, webhook only verifies and enqueues; stream queue; per-sender lock | 9, 7 |
| §1 packages, factory case, `instagram.api_url` | 2, 3, 4 |
| §2 enum, per-inbox config, secrets, `ClearPasswords`, install settings, encryption, masking, contacts, migration name, fork rule | 1, 4, 5, 7 |
| §5 CSAT Instagram branch | 10 |
| §7 settings page, New inbox tile, icons, labels, filter, edit page, en-US only | 5, 6, 12, 13 |
| §8 tests (client, parser, webhook cases, OAuth, refresh, migration, vitest) | 2, 3, 6, 7, 8, 9, 12, 1, 5, 11 |
| Review calls: no New conversation entry, image-only composer, signed media URLs, seen on open, `user_id` as account id, override covers OAuth hosts | 10, 11, 4, 10, 6, 2 |
| Review Focus 1-5 | 7, 8, 7, 12, 6 |

Names used across tasks: `instagram.ParsedEvent`, `instagramChannel.Config`, `instagramChannel.SendMeta` (`meta["instagram"]`), `RecordInstagramAppReply`, `HasInFlightOutgoing`, `ApplyInstagramSeen`, `InstagramSeenTarget`, `ensureInstagramIngester`, `loadInstagramSettings`, `instagramRedirectURL`, `connectInstagramAccount(..., reload)`, `refreshInstagramTokens(..., reload)`, and meta keys `instagram_app_reply` and `ig_unsupported`.
