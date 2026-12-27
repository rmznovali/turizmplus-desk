# Follow-ups

Open items from the rename to TurizmPlus Desk (2026-11-21).

- **Turkish, what is still English (2026-12-27):** history lines written before the switch to Turkish (each line is saved as text), status names an admin typed, and the names of the emails in Admin → Templates (the code finds them by name).
- **Ready-made emails turn Turkish once:** picking Türkçe in Admin → General rewrites the ones nobody edited (`internal/template/turkish_emails.sql`). Switching back to another language leaves them Turkish.
- **Restart after changing the language:** the pages change at once, but server texts (activity log, notifications, history lines inside a chat) keep the old language until the Desk restarts.
- **New texts after a Libredesk update:** keys missing from `i18n/tr-TR.json` show in English. Compare it with `i18n/en-US.json` after each upstream merge.
- **Push contact email:** `internal/notification/push.go` still sends `support@libredesk.io` as the web-push contact. Set it to a TurizmPlus address.
- **Update checker:** `cmd/updates.go` checks `updates.libredesk.io`, so admins see upstream Libredesk releases. Keep (it tells us when to pull upstream) or turn off.
- **Internal names kept on purpose:** the Go module path, the `libredesk` binary, `LIBREDESK_*` env vars, `X-Libredesk-*` headers, `window.Libredesk` widget API, cookie and Redis key names. Guests and staff never see them, and keeping them makes `git merge upstream/main` cheap.
- **Help links:** admin help links still point to docs.libredesk.io. They are still correct docs.
- **Missing vs TourX Chats:** one company per install, no AI tools for villa search, prices or offers yet.
- **Old test failures (also fail on untouched Libredesk, 2026-11-21):** `TestNormalizeTimezoneFallsBackToUTC` fails on macOS, probably because the Mac file system ignores case in time zone names. 16 frontend tests in `useClearBlockedSelfAssignee`, `useNewConversationDraft` and `ConversationDetailView` fail on Node 26 with `localStorage` undefined. They pass with `NODE_OPTIONS=--no-experimental-webstorage` (Node 26, checked 2026-12-26).

## Instagram channel (2026-11-21)

- New feature: fetch guest profile pictures (needs a set-avatar-from-URL helper).
- New feature: safe to run more than one Desk server (unique index on incoming source_id / instagram_id; today the Desk, like upstream Libredesk, runs as one process).
- Owner check with a real Instagram account and the Meta app: photo send body (`attachment` vs `attachments`), shared post (`share` + `ig_post`), story payloads, read receipts, token renewal, Continue-with-Instagram round trip.

## WhatsApp instead of Kommo (2026-12-26)

- **Real number check (owner):** try a spare number first, keep Kommo on until it passes: connect it, guest writes, Desk answers, phone app answers, photo both ways, a guest who hides their number. So far this was only tested with made-up Meta messages.
- **Keeping the phone app on the same number:** Meta's normal way to connect such a number is for approved Tech Providers. Connecting our own number by hand while it stays in the phone app is untested. The Meta app must also subscribe to `smb_message_echoes`.
- **Old WhatsApp chats:** past chats from the phone or Kommo are not imported (Meta's `history` webhook is not handled).
- **Edits and deletes made in the phone app** are not shown in the Desk.
- **Libredesk update:** we are on v2.11.0-rc.4, a test release. Take the final v2.11.0 when it is out; it also brings newer frontend packages.

## Live server (2026-12-26)

- **Test restoring uploads:** the database backup was restored and signed in to on 2026-12-26. The uploads backup was still empty then, so try that one once guests have sent files. A restore also needs the live `ENCRYPTION_KEY`, which is not in the backup.

## Selling to more companies (2026-12-26)

- **Decided: one Desk per company.** Libredesk holds one company per install, and customers must never share contacts or settings. So each one gets its own Dokploy project, address, database, four secrets, tunnel and backup storage. No multi-tenant rebuild.
- **New customer checklist:** write it once Myvillacity runs on a real WhatsApp number, then use it for Islamlar Villas.
