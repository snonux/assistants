# Assistants Android agent notes

Flutter client for the assistants server in the repository root; same
stack as webterm-android (Flutter, Riverpod, flutter_secure_storage).

- `../docs/API.md` is the contract. Change the app and the server
  together, and keep the doc in step. The app speaks API level 7
  (`appApiLevel` in `lib/net/endpoint.dart`); what an older server
  lacks is hidden behind `level2Provider`, `level3Provider`,
  `level4Provider` and the
  feature's own flag (`info.shares`, `picturesProvider` for
  `info.images.enabled`).
- An answer's SVG is untrusted: it goes through `inspectSvg` and
  `cleanSvg` (`lib/chat/svg.dart`) before `flutter_svg` sees it, and
  only as a string (never a network or file loader).
- The offline queue (`lib/offline/`) must never send a message twice:
  one `client_id` per message for every attempt, and a message leaves
  the queue only on its `ack`. The server takes an id once (it remembers
  them for 14 days, across restarts), so a resend needs no look into the
  chat's history; do not add one. Keep `lib/offline/` free of widgets:
  the WorkManager isolate runs it. A message that is "Sending…" is held
  in the queue as `PendingState.sending`, out of every view, and
  becomes a queued one only by `adopt`.
- A temporary chat (level 4; `ChatSession.temporary`,
  `lib/chat/temporary.dart`, `lib/ui/chat/temporary.dart`) leaves
  nothing on the phone: its id lives in `tempChatsProvider` (memory)
  only, never in the preferences, the queue or a notification; no
  draft, no `hold`/`add` to the offline queue (the session fails its
  messages in place, `_failUnsent`), no read mark. Uploads carry
  `?chat=`. `closed` or any 404 is its end (`ChatSession.end`): no
  reconnect; a 404 with the code `temporary_ended` is the end also of
  a chat the app did not know to be temporary. The list of the open
  ones (`GET /api/temporary`, `lib/ui/chat/temporary_sheet.dart`) is
  asked for when the drawer or the sheet opens and held by that widget
  alone: never polled, never stored. Check a change there against
  `test/temporary_widget_test.dart` ("leaves nothing on the phone").
- Notifications (`lib/notify/`, no widgets either): one periodic job
  for the queue and the check (`jobInterval`); never ask for
  `POST_NOTIFICATIONS` at start, only when the setting is switched on;
  no message text unless `notify_text` is on, and the lock screen never
  shows any; a chat is announced once per `last_answer`. Showing goes
  through `packages/answer_notify`, because `MainActivity`'s channels
  do not exist in the background engine. Browser approvals can also
  use the opt-in UnifiedPush service with a generic, expiring alert.
- The server's password goes in `X-Assistants-Token` (the header keeps
  its old name; users only ever see "password"), never in `Authorization`: that
  header belongs to a reverse proxy's basic auth. No `Origin` is sent; the
  server refuses mutating requests and websockets with a foreign one.
- One reducer (`lib/chat/transcript.dart`) for history entries and live
  events. Do not add a second code path for either.
- The stream opening's `seq` is the last event sent; the replay of the run
  in flight follows with seqs at or below it. `ChatSession` therefore
  starts at 0 after a running `history` and keeps its own seq after
  `resumed` (see `_history`, `_resumed`).
- A user message's events echo the sender's `client_id`; the outbox
  matches by it (`matchArrived`) and the bubble keeps the typed text
  (`Msg.typed`), since a prompt template comes back expanded, and the
  files it was sent with when the server's copy lists none. Text
  matching is only the fallback for events without one.
- Vi/Helix editing: `lib/editing/` is pure Dart (no Flutter import) and
  follows the spec shared with the web UI and the terminal client; keep
  the key sets identical there. Every key has a row in
  `test/modal_vi_test.dart` or `test/modal_helix_test.dart`. Only
  hardware key events reach it (`lib/ui/modal_binding.dart`).
- F-Droid clean: no Play services, Firebase or other proprietary
  dependency, also transitively (README, "Dependencies").
- Generic: no server address, password or other site value in the code,
  tests or store listing.
- `flutter analyze` and `flutter test` must pass. Tests never depend on a
  running server; `test_e2e/` is the only place that talks to one.
- Widget tests use `frames()` from `test/harness.dart`, not
  `pumpAndSettle`: spinners and the status line's clock never settle.
- Do not commit `android/key.properties`, keystores, or build output.
- Releases use `android-vX.Y.Z` tags, created by the release workflow
  (README, "Release"). Do not create or push the tag with git, and do not
  bump the version just to have something to release. The changelog is
  `fastlane/metadata/android/en-US/changelogs/default.txt` (per-ABI
  version codes).
