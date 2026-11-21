# Instagram DM channel — design

Date: 2026-11-21. Repo: turizmplus-desk (fork of Libredesk, AGPL-3.0).

## Why

Instagram is the agencies' busiest guest channel. It must live in its own app, TurizmPlus Desk, so a flood of Instagram messages can never slow down or take down the booking website. The Desk stays a pure support app: **no TourX integration in this work.**

## What it is

A new inbox channel, `instagram`, next to email, live chat and WhatsApp. Staff connect an Instagram professional account with one button, then read and answer its DMs in the normal Desk inbox.

The behaviour copies Chatwoot's Instagram channel (read 2026-11-20; core is MIT). **The code follows Libredesk's own conventions, modelled on how WhatsApp was added.** If Chatwoot and Libredesk disagree on *how*, Libredesk wins.

## Goals

1. **One-click connect.** An admin clicks "Continue with Instagram", signs in on Instagram, and the inbox exists.
2. **Receive DMs:** text, photos, videos, voice notes and files. Also replies to our stories, mentions in guests' stories, and shared posts or reels. For these, **the Desk keeps its own copy of the story, post or reel** next to a short line and the original link, because Meta's links expire, stories within about a day. This was the owner's decision (2026-11-21), matching how WhatsApp media is kept.
3. **Reply from the Desk:** text and images.
4. **Messages staff send from the Instagram phone app** appear in the conversation as outgoing, never twice. **They count as a real team reply** (owner's decision, 2026-11-21):
   - they stop the SLA response clocks and count in reports;
   - they run the normal outgoing-message hooks, but skip the send queue;
   - they are shown with a fixed sender label, "Sent from Instagram app".
5. **AI rule (owner, 2026-11-21): when AI is on, every Instagram guest message gets a reply.**
   - "AI on" means what it already means in the Desk: an automation rule routes the conversation to an AI assistant. No Instagram-specific AI code is needed.
   - Instagram conversations must trigger the same new-conversation and new-message hooks as WhatsApp, so the rules fire.
   - The assistant already skips a turn when someone replied after the guest's last message (`lastIsInboundContact`), so a phone reply never gets a second answer. The guest's next message is answered as usual.
6. **Read receipts** from the guest show on our sent messages.
7. **Keys never expire silently.** A daily job renews them. If renewal fails, the inbox is marked as needing reconnect, with a "Reconnect" button.
8. **Busy Instagram traffic is safe.** The webhook only checks the signature and queues the event. All work happens in the Redis stream queue, one sender at a time, like WhatsApp.

## Non-goals (v1)

- TourX integration of any kind.
- The 7-day "human agent" reply window. It needs extra Meta approval; v1 keeps the standard 24-hour window.
- Showing reactions, deleted ("unsent") messages, quick replies or buttons.
- Comments on posts. This is DMs only.
- Facebook Messenger, and Meta's older "Instagram via Facebook Page" login.
- Changing the AI assistant. Whatever it already does on non-email channels applies to Instagram as-is.
- Translations other than `en-US` (other languages come through Crowdin, as upstream does).

## Anti-goals (a failure even if it "works")

- A lost guest message (a webhook accepted but never stored).
- The same message shown twice (echo plus our own send, or a Meta retry).
- Instagram load hurting the rest of the Desk: the webhook must stay cheap, and work stays in the queue.
- Edits scattered across upstream files in a way that makes `git merge upstream/main` painful.

## Constraints

- **Meta setup:**
  - There is **one Meta app per Desk install** (Instagram API with Instagram Login), with scopes `instagram_business_basic` and `instagram_business_manage_messages`.
  - Advanced Access and App Review for messaging are the owner's job, outside this work.
  - The webhook URL must be public HTTPS.
- **AGPL:** everything we add is published in the fork. If code is ported closely from Chatwoot rather than just its behaviour, keep Chatwoot's MIT notice in that file's header.
- **Upstream merges:** prefer new files. Keep edits to shared files to small, additive `case` branches.
- **Migrations:**
  - Libredesk runs every migration whose semver is greater than the last one recorded.
  - Upstream will later ship its own `v2.10.0-rc.4`, so a fork migration must not take that name.

## Approaches considered

| | Connect method | Verdict |
|---|---|---|
| **A. "Continue with Instagram" button** (OAuth, one Meta app per install) | Admin signs in on Instagram; tokens come back automatically. | **Chosen** (user, 2026-11-21): staff are not technical; this is what Chatwoot does. |
| B. Paste details by hand (account ID, token, app secret), like the Desk's WhatsApp form | Less code, but staff must copy keys from Meta's developer site. | Rejected: setups break where non-technical staff copy keys. |
| C. Instagram through a Facebook Page (Messenger Platform) | Needs a linked Facebook Page and more Meta setup. | Rejected: older route, not needed for DMs. |

## How it is built (decided)

Every item names the Libredesk pattern it copies.

### 1. Packages

- **`internal/instagram/`** is the raw Graph API client, like `internal/whatsapp/`:
  - send text/image;
  - read user profile;
  - subscribe and unsubscribe webhooks;
  - token exchange and refresh;
  - webhook payload parsing and `VerifySignature` (HMAC-SHA256 of `X-Hub-Signature-256`).
  - Base URL is `https://graph.instagram.com`, overridable by a test-only `instagram.api_url` config key (same as `whatsapp.api_url`).
- **`internal/inbox/channel/instagram/`** is the thin inbox adapter, like `internal/inbox/channel/whatsapp/whatsapp.go`:
  - `ChannelInstagram = "instagram"`, `Config`, `SendMeta`, `New(store, Opts)`;
  - `Receive` is a no-op;
  - `Send` retries only on 429/5xx;
  - `SourceIDUpdater` stores the Instagram message id (`mid`).
- Add a `case inbox.ChannelInstagram` to `makeInboxInitializer` (`cmd/init.go`), with an `initInstagramInbox`.

### 2. Data

- **Enum:** add `'instagram'` to the `channels` enum in `schema.sql`. Add it in the migration with a standalone `ALTER TYPE channels ADD VALUE IF NOT EXISTS 'instagram'` exec, as `v2.9.0-rc.8.go` did for WhatsApp.
- **Per-inbox config** (JSONB `inboxes.config`):
  - fields: `instagram_id` (the professional account id), `username`, `access_token`, `token_expires_at`;
  - `access_token` joins the encrypt, decrypt and merge field lists in `internal/inbox/inbox.go`;
  - `ClearPasswords()` gets an `instagram` case.
- **Install-wide settings** in the `settings` table:
  - keys `instagram.app_id`, `instagram.app_secret` and `instagram.webhook_verify_token`;
  - the last two are added to `encryptedFields` in `internal/setting/setting.go`;
  - seeded in `schema.sql` and inserted by the migration with `ON CONFLICT (key) DO NOTHING`;
  - GET masks secrets with `PasswordDummy`; PUT keeps the old value when the field is empty (as `cmd/settings.go` does).
- **Contacts:** `UpsertContactByChannelIdentity("instagram", <guest's Instagram-scoped id>)`. On first contact, fill the name from the Graph profile (`name`, falling back to `@username`).
- **Migration name: `v2.10.0-rc.3.tp.1`** (`V2_10_0_RC3_TP1`), registered in `migList` right after `v2.10.0-rc.3`.
  - It sorts above upstream's rc.3 and below upstream's future rc.4, so both run in order after a merge.
  - **Fork rule:**
    - when building on an upstream pre-release, add `.tp.N` to it;
    - when building on an upstream release `vX.Y.Z`, use `vX.Y.(Z+1)-tp.N`.
  - Write this rule down in a short "Fork rules" section of `CONTRIBUTING.md`.

### 3. Connect flow

This copies `cmd/oauth.go` (email inbox OAuth): the same route shape, the same Redis one-time state, and the same `new_inbox` / `reconnect` flow types.

1. **Authorize:**
   - The admin clicks "Continue with Instagram" in `NewInbox.vue`, and the API returns the Instagram authorize URL.
   - The URL carries `enable_fb_login=0`, `force_reauth=true`, the two scopes, and `state` = `RandomAlphanumeric(32)`.
   - The flow is saved in Redis `inbox_oauth:<state>` with a 15-minute TTL.
2. **Callback:**
   - Read and delete the Redis state.
   - Exchange the code for a short token, then a long-lived token (60 days), then read the account id and username.
   - **Duplicate check:** an account already connected to another inbox is refused with a clear error.
   - **Reconnect** must be the same account.
   - Then create the inbox (or `UpdateConfig` it), subscribe the account to webhook fields `messages` and `messaging_seen`, and `reloadInbox`.
   - Redirect to `/admin/inboxes?success=...|error=...`, which `InboxList.vue` already turns into toasts.
3. **Both routes are `perm(..., "inboxes:manage")`.**
4. **Disconnect:** deleting the inbox unsubscribes the webhook.

### 4. Webhook in

- **One URL per install:** `GET/POST /webhooks/instagram`, registered in `cmd/handlers.go` with the same wrappers as WhatsApp (GET behind `rateLimit(..., "public")`).
- **GET:** the verify handshake against `instagram.webhook_verify_token`.
- **POST:**
  - Verify the signature with `instagram.app_secret` (403 on failure).
  - Enqueue the raw body on stream `libredesk:instagram:inbound`, same group and consumer naming as WhatsApp. Return 200.
  - Return 503 if Redis fails, so Meta retries.
- **Ingester** (`cmd/instagram_ingester.go`), mirroring `whatsapp_ingester.go`:
  - `streamqueue`, per-sender `keyedLock`, lazy start with an atomic pointer, closed on shutdown;
  - handlers are idempotent.
- **Event handling** (`cmd/instagram_webhook.go`, mirroring `whatsapp_webhook.go`):
  - Find the inbox by the entry's Instagram account id (like `resolveWhatsAppInbox`). Unknown or disabled accounts are dropped and logged.
  - **Dedupe by `mid`** before any media download (the `AdvanceWhatsAppWindowForMessage` pattern).
  - **Lock and conversation:**
    - conversation lock per (contact, inbox);
    - latest open conversation, else a reopenable one, else create;
    - insert with `SourceID = mid`;
    - update `last_inbound_at` (this drives the 24-hour window).
  - **Media:** download Instagram's attachment URLs with the same retry and placeholder rules as `fetchWhatsAppAttachments`.
  - **Story reply, story mention, shared post or reel:** download the media from Meta's temporary URL through the same retry and placeholder path as normal attachments, and store it as an attachment on a message with a short line and the original link. A shared post must show **once**: Meta can send both `share` and `ig_post` for one share.
  - **Unsupported types:** a placeholder line, like `conversation.whatsapp.unsupportedMessage`.
  - **Echoes** (`is_echo`, messages sent by our account):
    - if the `mid` is already stored (our own send), skip;
    - otherwise it came from the Instagram app, so insert it as an outgoing message that counts as a team reply (goal 4);
    - because an echo can arrive before our send call has stored its `mid`, wait about 2 seconds before handling echoes (Chatwoot does the same).
  - **`messaging_seen`:** set `provider_status = read` on our sent messages, like `ApplyWhatsAppStatus`.

### 5. Replies out

- Add a `case inbox.ChannelInstagram` in `QueueReply`, calling `prepareInstagramOutbound`. It:
  - resolves the recipient through `GetChannelIdentity`;
  - enforces the 24-hour window (error key `conversation.instagram.error.windowClosed`);
  - writes `metaMap["instagram"] = SendMeta`.
- Add a `case` in `RenderMessageInTemplate`. An unknown channel is an error there, so this one is required.
- A send failure is recorded like `RecordWhatsAppSendFailure`.
- **UI:**
  - `instagramWindow.js` (like `whatsappTemplate.js`'s `isWhatsAppWindowOpen`);
  - a closed or closing-soon banner in the composer;
  - sending is blocked when the window is closed.
- **CSAT:** add an Instagram branch that sends the rating link as text. The current text-only fallback is meant for the widget and sends no link.

### 6. Key renewal

- Run `instagramTokenRefreshWorker(ctx, app)` from `cmd/main.go`, built like `whatsappTemplateSyncWorker`: a short start delay, then a ticker about every 24 hours.
- For each enabled Instagram inbox whose `token_expires_at` is within 10 days:
  - call `refresh_access_token`;
  - then `UpdateConfig` and `reloadInbox`.
- When a token has expired or Meta answers with an auth error, flag the inbox in `inboxAuthErrors` (like `makeWhatsAppAuthErrorHook`). The inbox list and edit page then show "Reconnect", which runs the connect flow as `reconnect`.

### 7. Admin screens

- **Instagram app settings page** in the admin "Channel" group, visible with `general_settings:manage`. It has:
  - App ID, App secret (masked) and Verify token (masked, with a "generate" button);
  - read-only copy fields for the webhook URL and the OAuth redirect URL to paste into Meta.
- **New inbox picker:** an "Instagram" tile.
  - Its step 2 is `InstagramInboxForm.vue`: the button, plus a short note if the app settings are missing.
- **Icons and labels:** `InstagramIcon.vue`, plus entries in `constants/channelIcons.js`, `CHANNEL_LABEL_KEYS`, `messageDeliveryStatus.js` and the conversation channel filter.
- **Edit inbox:** shows the connected `@username`, the key expiry date and the Reconnect button.
- **Translations:** new keys in `i18n/en-US.json` only, under `admin.inbox.instagram.*`, `admin.instagram.*`, `conversation.instagram.*` and `globals.terms.instagram`.

### 8. Tests

- **Go:**
  - `internal/instagram` client and parser tests against `httptest` with `instagram.api_url`;
  - `cmd/instagram_webhook_test.go` with `miniredis` and `testutil.NewDB`. Cases: dedupe, echo skip, echo from phone (stored as a team reply that stops the SLA clock), shared post once, story reply with its media copy, expired story URL gives a placeholder, media failure placeholder, `messaging_seen`, unknown account, and an automation rule routing a new Instagram conversation to an AI assistant;
  - OAuth callback tests: new, duplicate, reconnect of the wrong account;
  - refresh worker test;
  - migration test like `v2.9.0-rc.8_test.go`.
- **Frontend:** vitest for `instagramWindow.js` and the settings form schema.
- **Live check:** at the end, with a real Instagram account and the owner's Meta app. This is done by the owner, because it needs Meta's approval.

## Calls made during review (not asked of the owner)

- Instagram inboxes stay out of the "New conversation" dialog. Guests must message first, as Instagram requires.
- The composer allows only image attachments on Instagram.
- Images go to Meta through the Desk's existing signed media URLs.
- "Seen" is sent to the guest when an agent opens the conversation, as WhatsApp does.
- The account id comes from the `user_id` field Meta returns for the account.
- The test-only `instagram.api_url` override covers the OAuth hosts as well as `graph.instagram.com`.

## Left to the builder

- Exact names of Go types and functions, following the existing WhatsApp naming.
- Whether the authorize and callback handlers branch inside `cmd/oauth.go` or sit in a new `cmd/instagram_oauth.go` with the same route shape.
- How the ~2-second echo delay is done inside the stream queue (for example a retry with backoff when an echo's `mid` is unknown and the conversation has a pending outgoing message).
- Whether contact avatars are fetched in v1. Do it only if Libredesk already has a set-avatar-from-URL helper.
- Which Graph API version to pin (the current one at build time; make it a constant like WhatsApp's `api_version`).
