# Follow-ups

Open items from the rename to TurizmPlus Desk (2026-11-21).

- **Turkish translation:** there is no `i18n/tr-TR.json` yet. Staff see English.
- **Push contact email:** `internal/notification/push.go` still sends `support@libredesk.io` as the web-push contact. Set it to a TurizmPlus address.
- **Update checker:** `cmd/updates.go` checks `updates.libredesk.io`, so admins see upstream Libredesk releases. Keep (it tells us when to pull upstream) or turn off.
- **Internal names kept on purpose:** the Go module path, the `libredesk` binary, `LIBREDESK_*` env vars, `X-Libredesk-*` headers, `window.Libredesk` widget API, cookie and Redis key names. Guests and staff never see them, and keeping them makes `git merge upstream/main` cheap.
- **Help links:** admin help links still point to docs.libredesk.io. They are still correct docs.
- **Missing vs TourX Chats:** one company per install, no AI tools for villa search, prices or offers yet.
- **Old test failures (also fail on untouched Libredesk, 2026-11-21):** `TestNormalizeTimezoneFallsBackToUTC` fails on macOS, probably because the Mac file system ignores case in time zone names. 16 frontend tests in `useClearBlockedSelfAssignee`, `useNewConversationDraft` and `ConversationDetailView` fail on Node 26 with `localStorage` undefined.

## Instagram channel (2026-11-21)

- New feature: fetch guest profile pictures (needs a set-avatar-from-URL helper).
- New feature: safe to run more than one Desk server (unique index on incoming source_id / instagram_id; today the Desk, like upstream Libredesk, runs as one process).
- Owner check with a real Instagram account and the Meta app: photo send body (`attachment` vs `attachments`), shared post (`share` + `ig_post`), story payloads, read receipts, token renewal, Continue-with-Instagram round trip.
