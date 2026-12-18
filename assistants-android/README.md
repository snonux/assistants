# Assistants for Android

The phone client for an [assistants](../README.md) server: your bots as a
contact list, chats that stream in as the bot writes, photos and files as
attachments, sharing from other apps, and dictation. Flutter, with
Riverpod for state, like [webterm-android](https://github.com/snonux/webterm).

It speaks the API in [`docs/API.md`](../docs/API.md), level 1, and nothing
else: REST for bots, chats, memory, models and uploads, and one websocket
per open chat.

## What it does

- **Bots as contacts**, most recently active first, with their last
  message, the time, and "answering…" while one of their chats runs. The
  list follows the server every 10 s while the app is in front. A tap
  continues the bot's last chat if it was active in the last six hours,
  and starts a new one otherwise. Today's usage against the server's
  daily caps is shown under the title and turns amber at 80 %.
- **Streaming chats.** The answer is Markdown, rendered as it arrives
  (code blocks scroll sideways and have a copy button, tables scroll,
  links open in the browser, raw HTML is never rendered). Under a pending
  answer a status line says what happens ("Waking Ada…", "Reading the
  conversation, about 24 s", "Thinking…", "Searching the web…"), with the
  elapsed time after 3 s, and Stop. Tool calls fold into one line per
  answer ("Searched the web · read 2 pages ▸"); thinking into "Thought ▸".
- **Never blocked.** A message sent while the bot answers is queued; Stop
  ends the run and puts queued messages back in the composer. A lost
  connection reconnects (at once when the app returns to the front, else
  after 0, 1, 2, 4, 8, then every 15 s) and resumes the run where it left
  off; unsent messages go out again with the same id, so the server never
  runs one twice.
- **Attachments.** Files, gallery pictures, and the camera (photos are
  scaled to at most 2000 px, JPEG quality 85, before upload). "Estimate
  calories" sends `/nutrition` with the photo. If the chat's model cannot
  see images, an amber line offers to switch the chat to one that can.
- **Share into a chat** from any app: text, links, pictures, PDFs, several
  files. Pick the bot and "New chat" or "Continue last"; the content lands
  in the composer and is only sent when you send it.
- **Dictation** with the phone's own speech recogniser. Phones without one
  (common without Google's apps) get no mic button.
- **A fresh start.** `/new` (or the + button) opens a new chat with the
  same bot. `/clear`, or "Clear conversation" in the chat's menu, also
  moves the current chat to the server's trash, so the bot starts with a
  fresh context; "Conversation cleared" offers Undo for 7 s. The bot's
  memory stays as it is.
- **Another model mid-chat.** Picking a model in a chat that has
  messages asks: "Continue this conversation" (the new model reads it) or
  "Start fresh" (a new chat with that model; the earlier messages stay on
  screen above a divider, not in the context, for this visit). A draft
  just switches.
- **Bots and memory.** Create, edit, duplicate and delete bots (persona,
  model, thinking level, web access, skills, colour, avatar). Read and
  correct a bot's memory files. The bot writes them too: a save names
  the version it loaded, and if the bot changed the file meanwhile the
  editor shows the bot's text above yours; save again to keep yours.
- Light and dark follow the system. Icon buttons have TalkBack labels.

The app keeps no background service and shows no notifications: chats
live on the server, so the app can let Android close its socket.

## Editor keys

Settings → "Editor keys" switches the message box, the persona and the
memory file editor between Standard (the default), Vi and Helix keys.
They only apply to a hardware keyboard: the on-screen keyboard and IME
composition are never intercepted, and without a hardware keyboard
nothing changes. The setting is stored on the phone and applies at once.

The fields start in insert mode, so typing works as before. Esc goes to
normal mode, and a small indicator above the field shows NORMAL, INSERT,
VISUAL (Vi) or NOR, INS, SEL (Helix), with a count or operator still
being typed. A hardware Enter in insert mode still types a line break, as
it always did; in normal mode it sends the message. After a message is
sent the box is back in insert mode.

Vi: h j k l, w b e W B E, 0 ^ $, gg G, f t F T and ;, counts; i a I A o
O; x X D dd d{motion}, s S C cc c{motion}, yy Y y{motion}, p P, r, J, u,
Ctrl-r and "."; text objects iw aw i" a" i( a( (also ) and b) i[ a[ i{
a{; v and V. "." repeats normal-mode changes, with the text typed after
them when it was typed in one place; not visual-mode changes.

Helix: h j k l, w b e W B E, f t F T, gh gl gs gg ge, x, %, ;, Alt-;, v;
i a I A o O, d c y, p P, r, u U, J, ~; mi and ma with ( [ { " ' w.

Undo, redo and the register are the editor's own; a yank or delete is
also copied to the clipboard. The core is `lib/editing/` (pure Dart, the
same key sets as the web UI and the terminal client), the binding
`lib/ui/modal_binding.dart`.

## Configuration

On first start the app asks for:

| Field | |
|---|---|
| Server address | e.g. `https://bots.example.org`. A path prefix behind a proxy works. |
| Password | The server's password. Sent as `X-Assistants-Token` on every request and on the websocket (the header keeps its old name). |
| Reverse proxy login | Collapsed: only if a reverse proxy in front of the server asks for basic auth. User name and password, sent as `Authorization: Basic`. |

**Test** checks three things, each with its own message: that the server
answers `/healthz` (a 401 with `WWW-Authenticate: Basic` means the proxy
refused the login), that `/api/info` accepts the password, and whether
the server's API level is newer or older than the app's. The server
throttles wrong passwords (after ten in a row even the right one is
refused for a few seconds), so the message for a refused password says
to wait a minute. **Save** stores the settings without testing. Both
passwords are kept in Android's keystore-backed storage; the address and
the proxy user name in shared preferences.
Change them later under Settings (the button on the home screen).

## Layout

| Path | What |
|------|------|
| `lib/net/` | Endpoint and auth headers, the HTTP/websocket transport, the REST client, the three-step server check. |
| `lib/chat/` | The chat engine: pi messages, the events reducer (`transcript.dart`, used for history and live events alike), the view grouping and tool labels, the outbox, the stream session with reconnect and heartbeat (`chat_session.dart`), the composer's uploads. |
| `lib/models/` | The API's JSON as Dart types, read leniently. |
| `lib/platform/` | File, gallery and camera pickers, image downscaling, the share sheet and speech channel. |
| `lib/state/`, `lib/storage/` | Riverpod providers; preferences and the keystore. |
| `lib/ui/` | Setup, home, chat (`lib/ui/chat/`), bot editor, memory, share sheet. |
| `android/.../MainActivity.kt` | The one platform channel: shares in and out, and whether a speech recogniser exists. |
| `test/` | Unit tests (reducer, protocol, session) and widget tests on a scripted fake server (`test/fakes.dart`, `test/harness.dart`). |
| `test_e2e/` | The client code over real sockets against a running server. |
| `tool/make_icon.py` | Draws the launcher icons from `../assets/logo.svg`. |
| `fastlane/` | Store listing for F-Droid. |

## Build and test

Flutter is pinned in `.flutter-version` (3.47.5).

```sh
cd assistants-android
flutter analyze && flutter test          # unit and widget tests, no network
flutter build apk --debug                # build/app/outputs/flutter-apk/app-debug.apk
ASSISTANTS_URL=http://127.0.0.1:18480 ASSISTANTS_TOKEN=<password> \
    flutter test test_e2e                # real sockets against a running server
```

The e2e test creates a bot of its own and deletes it again; it asks no
model anything (`/name` is run by the server), so it costs no tokens. Set
`ASSISTANTS_BASIC_AUTH=user:password` for a server behind a proxy login. `ASSISTANTS_E2E_MODEL=1`
adds one short prompt to the server's default model, which checks that a
real run echoes the message's `client_id`.

The launcher icons are generated, not drawn by hand: after a change to
`../assets/logo.svg` run `python3 tool/make_icon.py` (needs ImageMagick
with librsvg, and Pillow).

## Dependencies

The app must stay buildable by F-Droid: free licences only, and no Google
Play services, Firebase or other proprietary library, also not
transitively. Every dependency in `pubspec.yaml` has a comment with its
licence and why it is there. Before adding one, read its
`android/build.gradle` and run

```sh
cd android && ./gradlew -q app:dependencies --configuration releaseRuntimeClasspath \
    | grep -iE 'gms|firebase|play-services|com.google.android.play'
```

which must print nothing. `image_picker` declares a disabled Play services
hint in its manifest; `AndroidManifest.xml` removes it.

## Release

Tags are `android-vX.Y.Z`; `vX.Y.Z` belongs to the image and chart. The
app is published through the F-Droid repository at snonux/fdroid; see its
[releasing-apps.md](https://github.com/snonux/fdroid/blob/main/docs/releasing-apps.md).

1. Bump `version:` in `pubspec.yaml` (the name and the `+N` build
   number, which must grow) and rewrite
   `fastlane/metadata/android/en-US/changelogs/default.txt` (at most 500
   characters). It is `default.txt`, not `<versionCode>.txt`: the APKs are
   split per ABI, so each has its own version code (1000 × ABI + N:
   armeabi-v7a 1, arm64-v8a 2, x86_64 4), and F-Droid falls back to
   `default.txt` for all of them.
2. Commit and push to `main`.
3. Start the release workflow with the new tag; it creates the tag,
   builds the per-ABI APKs with the release key and attaches them to the
   GitHub release as `assistants-android-vX.Y.Z-<abi>.apk`:
   `gh workflow run android-release.yml --ref main -f tag=android-vX.Y.Z`

The workflow (`../.github/workflows/android-release.yml`) needs the secrets
`ANDROID_KEYSTORE` (base64 of the keystore), `ANDROID_KEY_ALIAS`,
`ANDROID_KEYSTORE_PASSWORD` and `ANDROID_KEY_PASSWORD`, and optionally
`FDROID_DISPATCH_TOKEN` (Contents read and write on snonux/fdroid) to
refresh the F-Droid repository at once. It writes `android/key.properties`
from them; `android/app/build.gradle.kts` signs with it when it exists. A
build without it is signed with the debug key and cannot update a
released install. Never commit a keystore or `key.properties`.
