# Assistants for Android

The phone client for an [assistants](../README.md) server: your bots as a
contact list, chats that stream in as the bot writes, photos and files as
attachments, sharing from other apps, and dictation. Flutter, with
Riverpod for state, like [webterm-android](https://github.com/snonux/webterm).

It speaks the API in [`docs/API.md`](../docs/API.md), level 4, and nothing
else: REST for bots, chats, memory, models, schedules and uploads, and
one websocket per open chat. What an older server does not have is
hidden: on a level 3 server temporary chats; on a level 2 server also
scheduled tasks, generated pictures, deep
research and file chips; on a level 1 server also branching, unread
marks, export, share links and pictures made by tools.

## What it does

- **Bots as contacts**, most recently active first, with their last
  message, the time, and "answering…" while one of their chats runs. The
  list changes at once with what happens on other devices (a server
  before 0.12.0: every 10 s) while the app is in front. A tap
  opens the newest chat with an unread answer, however old. Without one
  it continues the bot's last chat if that was active in the last six
  hours, and starts a new one otherwise. Today's usage against the server's
  daily caps is shown under the title and turns amber at 80 %.
- **Streaming chats.** The answer is Markdown, rendered as it arrives
  (code blocks scroll sideways and have a copy button, tables scroll,
  links open in the browser, raw HTML is never rendered). The chat
  follows a growing answer while it is at its bottom; scrolled up, the
  text on the screen stays where it is while the answer grows below, and
  an arrow (marked when something arrived meanwhile) leads back to the
  newest message and to following. Sending a message does so too. Under
  a pending answer a status line says what happens ("Waking up…", "Reading the
  conversation, about 24 s…", "Thinking…", "Searching the web…", "The
  provider is busy. Retry 1 of 3 in 4 s…"), with the elapsed time after
  3 s, and Stop. While the answer is being written its tool calls are
  listed as they happen; then they fold into one line per answer ("Searched the
  web · read 2 pages ▸"), in the web UI's words; unfolded, each call is a
  row with what it did, how long it took, and its result (or what went
  wrong) behind another tap. Thinking folds into "Thought about it ▸".
  Under the answer a chip per page read opens it in the browser, and
  "Remembered → family.md" opens the bot's memory at that file.
  A small line under each answer names the model that wrote it and how
  fast it was ("gemma4 31B · 42 tok/s · first token 0.8 s"), and a line
  under the title says how full the chat's context is ("Context 12.3k /
  128k (10%)"), as far as the server reports them.
- **Never blocked.** A message sent while the bot answers is queued and
  read after the current step; a long press on Send offers "Send after
  this answer" instead. Stop ends the run and puts queued messages back
  in the composer. What you typed and did not send is kept per chat, also
  across a restart of the app. A lost
  connection reconnects (at once when the app returns to the front, else
  after 0, 1, 2, 4, 8, then every 15 s) and resumes the run where it left
  off; unsent messages go out again with the same id, so the server never
  runs one twice.
- **Attachments.** Files, gallery pictures, and the camera (photos are
  scaled to at most 2000 px, JPEG quality 85, before upload). "Estimate
  calories" sends `/nutrition` with the photo. If the chat's model cannot
  see images, an amber line offers to switch the chat to one that can
  (never a simulated one). A picture pasted from the clipboard or sent by
  the keyboard is attached; a paste of more than 20000 characters becomes
  the file `pasted.txt`. A document in which no text was found says so
  on its chip. In the conversation a tap shows a sent picture full
  screen and opens a sent file (text is shown, anything else is saved
  with the system's "save as").
- **Slash commands** complete as you type: every command that contains
  the word, those that start with it first; the model ids after `/model `
  and the levels after `/thinking ` (or `/effort `).
- **An empty chat** offers four starters and the camera.
- **Nothing typed is lost by Back.** The editors (a bot, its persona, a
  memory file, a skill or prompt, a scheduled task, a saved login) ask
  "Discard your changes?" before they close with something unsaved.
- **Group chat.** While you type a name after an `@`, the row of bots
  shows only those it can become; a tap completes it.
- **Search** in the chat list; a hit opens its chat at that message and
  marks it for a moment.
- **Share into a chat** from any app: text, links, pictures, PDFs, several
  files. Pick the bot and "New chat" or "Continue last"; the content lands
  in the composer, behind an unsent text if there is one, and is only sent
  when you send it. A text of more than 20000 characters is attached as
  `pasted.txt`.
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
  just switches. "Thinking level" in the chat's menu sets how much the
  model reasons in this chat from the next message on (as `/thinking`
  does); a change, from any device, is a quiet "Thinking: high" in the
  conversation.
- **Bots and memory.** Create, edit, duplicate and delete bots (persona,
  model, thinking level, web access, tools, skills, colour, avatar);
  "Tools" is one of three sets (everything, no shell, chat only), a set
  made elsewhere is kept. Read and correct a bot's memory: the index
  with how much of its 16 KB is used, then the topic files, flagged when
  the index does not name them. A new topic file gets its line in the
  index, a deleted one loses it. The bot writes these files too: a save
  names the version it loaded, and if the file changed meanwhile nothing
  is saved and the editor shows the file's text above yours ("Copy my
  text", "Use the text shown here"); save again to replace it.
- **Files.** "Files" in the bot editor browses what the bot has written
  in its home, read-only; a file is shown or saved.
- **Skills and prompts** (the book button on the home screen): read,
  change, add and delete the skills and the slash-command prompts.
- **Pictures in answers.** An SVG in an `svg` code block is drawn as a
  picture (on white, so a drawing made for a light page is readable in
  the dark theme); a tap shows it full screen. Under it: "Show source",
  "Save SVG", "Save PNG" and "Share PNG" (the longer side 1024 px, at
  most 2048). The drawing is never run: scripts, event handlers and
  everything it would fetch (`href`, `url(…)`, `@import` that is not a
  `#fragment` or an embedded `data:image/`) are removed first, and the
  renderer fetches nothing by itself. A drawing with a `DOCTYPE` or
  `ENTITY`, over 512 KB, with more than 5000 elements or 200 `<use>`, or
  one the renderer cannot read, stays a code block with the reason. One
  that uses `<foreignObject>`, `<filter>` or `<style>` gets the note "May
  not look exactly as intended". Pictures a tool made (`details.images`)
  are shown under the tool line.
- **Read aloud.** A speaker button under every answer reads it with the
  phone's text-to-speech engine, and stops it; "Read answers aloud" in
  the settings reads each answer as it is written, sentence by sentence,
  with a voice ("Automatic" picks one for the answer's language) and a
  speech rate. Code blocks become "code block", tables "table", links
  their text (`lib/chat/speech_text.dart`, checked against
  `../testdata/speech_cases.json`, the cases of all three clients).
  Reading stops when you send, tap Stop, leave the chat, press Esc, or
  another app takes the audio. Phones without an engine (common without
  Google's apps; F-Droid has several) get no speaker button.
- **Hands-free voice chat.** In an empty composer, tap **Start voice
  chat** and speak in short turns. The app sends the recognised text,
  reads the bot's completed reply aloud, then listens again. A turn
  without recognised speech pauses with **Resume listening**. Stop
  voice chat to silence the reply or discard the current utterance.
  Leaving the chat or backgrounding the app ends the voice session.
  Recognition and playback use the phone's configured speech services.
  Assistants sends the recognised text as an ordinary chat message.
- **Edit and branch.** The pencil beside one of your messages (or "Edit"
  in its menu) takes it into the message box, with what followed it
  dimmed; the arrows over the box go to the message before or after it.
  Sent, it goes on in a new chat with the history before the original.
  Until then nothing is made, and the cross or Back gives back what the
  box held. With a hardware keyboard, Up in the empty box marks your last
  message, the arrows go through the others and Enter edits. "Ask again"
  on an older answer asks its question in a branch at once. The old chat
  stays as it was; the new one says "Branched from …" on top. A chat that
  has branches shows how many there; the button, "Branches of this chat…"
  in the menu, and `/branches` open the tree of them, each with the
  message it goes its own way with, and a tap opens one.
- **Share and export.** "Share" on any message hands its text to
  Android's share sheet, "Share picture" its picture. "Share as link…"
  (an answer with its question) and "Share chat as link…" make a public,
  read-only page on the server, with a title, an expiry (never, 1, 7 or
  30 days) and optionally the photos; the link goes to the share sheet.
  "Anyone with this link can read it." Settings → "Shared links" lists,
  reopens and revokes them. "Export as Markdown" in the chat's menu
  shares or saves the chat, with tool details if wanted.
- **Unread.** Chats with an answer you have not seen are bold with a dot,
  bots show how many. An answer counts as seen when it settles while its
  chat is open in front.
- **Notifications.** An answer that arrives while the app is closed (a
  scheduled task's result, an answer that finished after you left) can
  be announced; see [Notifications](#notifications).
- **Scheduled tasks.** "Scheduled tasks" in a chat's menu (that bot's)
  and in the settings (all bots): each task with its title, the rule in
  the server's words, the next run on the server's clock (the time zone
  is named), the last run with a link to its chat ("Watch it work"
  while one is in flight), a switch, and "Run
  now" (the list is asked every 3 s until the run is over), "Edit" and
  "Delete" in its menu. A task the server switched off says why. The
  editor has a title, the prompt, the rule (daily at, weekdays with day
  chips at, every N hours, once at a date and time) and how many result
  chats to keep. A chat a run made has a clock in the chat list and
  "From the scheduled task …" on top.
- **Pictures a bot makes.** The bot editor's switch "May generate
  pictures" (not movable, with the reason, where the server makes
  none). The tool line reads "Made a picture" and the picture stands
  under it; a tap shows it full screen with Share and Save. The usage
  line counts the day's pictures. "Generate picture…" under the avatar
  makes a profile picture from a prompt (the server suggests one):
  Generate, a preview, "Try again", "Use". What the server refuses (the
  day's pictures are used up) is shown in its words.
- **Deep research.** "Research in depth" among the suggestions of an
  empty chat puts `/deepresearch ` into the message box (bots with web
  access). While it runs the status line says what the tools report
  ("Reading source 7 of 25: example.org"). Files an answer wrote
  (`details.files`, the report) are chips under it and open in the file
  viewer, which renders Markdown and can show the source, share and
  save.
- **Saved or temporary.** Under the app bar of every chat stands the
  switch "Saved | Temporary" (API level 4). It says what the chat is, and
  goes to the other kind: to the bot's open temporary chat or into a new
  one, and back to the saved chat that was open before. The temporary
  chat stays open meanwhile; `/temp` and `/saved` do the same.
- **Temporary chats.** "New temporary chat" in a chat's menu and in
  the chat list makes a chat that the server does not keep (API level
  4). A banner says so for as long as it is open ("Not saved on this
  server. Still sent to the model provider."), with the time it has
  left and "End now". The app keeps nothing of it either: its id lives
  in memory only, its unsent text is not stored, its
  messages never enter the offline queue (without a server they fail
  with Retry and Delete), its files are uploaded for that chat alone,
  and no notification stands for it. It has no share link, no "Edit"
  and no "Ask again"; sharing a text and "Export as Markdown" stay
  (an export that is shared passes through the app's cache as a file,
  like every shared file). Back asks whether to end it or keep it
  open. The chat list shows this bot's open ones above its saved chats,
  marked "Not saved", and has the row "N temporary chats open" while the
  server has any (asked for when the list opens, never stored): a
  sheet with all of them, of every bot, with "Open", "End" and "End
  all", so that one left open by an app that was killed is reachable
  again. The same sheet opens when the server refuses a new one
  because too many are open. While the server makes none, the entry
  is disabled and shows the server's reason. A chat that has ended
  says so ("This temporary chat has ended."), also when it is opened
  again by its id. "Hide temporary chats from screenshots and the app switcher"
  (Settings, on by default) sets Android's `FLAG_SECURE` while one is
  on screen. The copies the pickers make of a chosen file or photo in
  the app's cache are removed as soon as they are read (for every
  chat).
- **Offline.** A message sent while the server cannot be reached waits on
  the phone and is sent later; see [Offline](#offline).
- Light and dark follow the system. Icon buttons have TalkBack labels.

One periodic job retries queued messages and checks for new answers when enabled. Browser approval push uses a separate, optional UnifiedPush distributor.

## Notifications

Settings → "Check for new answers in the background": Off, every 15 min,
hourly, every 6 hours. The job asks the server `GET /api/unread` at about
that interval, while the app is not on screen. Android may delay
background work to save battery, so a notification can come later than
chosen. [Browser approval alerts](#browser-approval-alerts) use a separate
push connection to reach the phone while Assistants is closed.

- One notification per bot with unread chats: "Coach: 2 new answers".
  The text of the newest answer is added only with "Show message text
  in notifications" (off by default), and never on a locked screen
  (the notification is private; the lock screen shows "New answers").
- A tap opens the chat, or the bot's chat list when several chats have
  news.
- Nothing is announced twice: the app remembers, per chat, the time of
  the answer it announced. A notification goes away when its chat is
  read, here or on another device (at the next check).
- **The permission** (Android 13 and later) is asked when the check is
  switched on, not when the app starts. Until it is given the setting
  shows Off; if it is refused, it stays Off and says where to allow it.
  On Android 12 and earlier, where no permission is needed, the check
  is hourly until changed.
- "Sign out" clears the notifications and what was remembered.

### Browser approval alerts

1. Install [ntfy from F-Droid](https://f-droid.org/packages/io.heckel.ntfy/)
   in the same Android profile as Assistants. On GrapheneOS, allow
   Network access for both apps.
2. Open ntfy and set **Settings → General → Default server** to the
   HTTPS ntfy relay URL configured by your Assistants server operator.
   Enable **UnifiedPush** in ntfy if it is off. Allow ntfy to run with
   unrestricted battery usage if prompted so it can keep its connection
   open in the background. [ntfy distributor setup](https://unifiedpush.org/users/distributors/ntfy/)
3. In Assistants, open **Settings → Notifications**, turn on
   **Browser approval alerts**, allow notifications, and select ntfy.
   **Push is registered on this device** confirms the subscription was
   saved. Assistants and ntfy create the topic automatically.
4. To check delivery, put Assistants in the background and trigger a
   browser action that asks for approval from another client. Tap
   **Browser approval needed** to open the approvals still waiting. The
   alert contains no bot, site, or chat details.

Android's **Force stop** can prevent delivery until you reopen the app.

If ntfy is down, open the bot marked **waiting for you** in Assistants
or open its chat in the web client. You can answer there while the
request is still pending. The approval window is normally two minutes.
If it expires, the browser action that needed approval is blocked.
Assistants drops push alerts missed during the outage. New approvals
can send alerts again once ntfy reconnects.

## Offline

### Direct mode

With **Settings → Direct mode** set up, a chat goes on when the server
does not answer: same screen, same transcript, same message box. It
needs internet access and an OpenRouter key on the phone (from pairing,
or a custom one).

It starts by itself when an open chat has had no link for about five
seconds and two attempts failed, when a chat is opened without a
connection, and when a new chat cannot be created. A line in the
transcript names the model, and **Direct** beside the bot's name shows
that it is active; tap that to open the settings or turn it off. The
chat's menu also turns it on by hand (**Use Direct mode**); it then stays
on until you turn it off, even if the server answers.

- The model can search the web and open pages and their links. Both run
  at OpenRouter, not on the phone; a search costs about a cent. A bot
  whose web access is off has none here either, and a model without tool
  support answers without it. The bot's files, memory and other tools
  stay on the server.
- When the server is back, what was said is saved in the same chat and
  the chat goes on there. If the chat changed meanwhile, it is added at
  the end with a marker; if it was deleted, it becomes a new chat.
- A message already waiting for the server stays with the server, since
  it may have arrived: it is never answered twice.
- Unsaved exchanges are kept encrypted on the phone, also when the app
  is closed. The bot list shows a line while there are any. If you leave
  a chat in the middle of an answer, the question is back in the message
  box the next time; the half answer is dropped.
- Temporary chats never use Direct mode.

### The queue

Without Direct mode, messages wait for the server.

When the server cannot be reached (no network, DNS or TLS failure, a
timeout, a gateway's 502, 503 or 504), Send still works: the message is
kept on the phone, with its command (`/nutrition …`), its "after this
answer" mark and its files (copied into the app's private storage and
uploaded when the message goes). A first message into a new chat waits
too; the chat is created when it is sent. A refusal by the server itself
(a wrong password, any other 4xx) is not "offline" and is shown as an
error, as before.

- The message's bubble reads **Waiting for the server**, with "Try
  again", "Edit" (back into the message box) and "Delete". While
  anything waits, a banner in the chat and on the bot list says "Server
  not reachable · 2 messages waiting", with "Try all again" and, in its
  menu, "Delete all". Bots and chats with waiting messages carry a
  small clock.
- Messages of one chat go out in the order they were written. One that
  the server refuses for good stays, marked **Could not be sent: …**
  with the server's reason, and holds back only the later messages of its
  own chat.
- **When they are sent.** With the app open: when it starts or returns
  to the front, when the phone gets a network, when a chat reconnects,
  and otherwise after 5 s, 15 s, 60 s, then every 5 min. With the app
  closed: by a periodic WorkManager job (the same one that checks for
  new answers) that needs a network, retries only while something
  waits, sends each chat's messages until the
  server has acknowledged them (it does not wait for the answers) and
  shows no notification; the answers are there, marked unread, when the
  app is opened. Settings → "Retry queued messages in the background":
  Off, every 15 min, hourly (the default), every 6 hours. Android may
  delay background work to save battery.
- **Never twice.** Every attempt carries the message's `client_id`, and
  the server remembers the ids it took for 14 days, also across its own
  restarts: a repeat is acknowledged without running it. So a message
  that went out without an acknowledgement coming back is simply sent
  again. (A server older than API level 2 remembers ids in memory only;
  there a message can run twice if the server restarts between taking
  it and the acknowledgement reaching the phone.)
- **A message on its way** ("Sending…") is kept in the queue too, unseen,
  until the server has acknowledged it: if the app is closed or killed
  in that moment, the next start (or the background job, two minutes
  later) sends it again under its `client_id`.
- **What you can read offline.** The bot list, the chat lists and the
  histories of opened chats are kept from the last successful answer,
  so a chat can be opened and read when the app starts without a
  connection, and a message typed there goes into the queue. A history
  keeps at most 200 entries and about 512 KB per chat; temporary chats
  are never stored. The caches are ordinary app preferences (the
  Android sandbox, not encryption), like the drafts and the queue. They
  go on sign-out, when the server address changes (the queue is dropped
  then too), and when the bot or chat is deleted. Settings →
  "Unlock with fingerprint" can additionally ask for the phone's
  biometric or screen lock before the app opens; the server password
  is the fallback when the phone's lock cannot be used.
- The queue is in the app's preferences, its files under the app's
  private directory; "Sign out" deletes both.

## Editor keys

Settings → "Editor keys" switches the message box, the persona, the
memory file editor and the skill and prompt editor between Standard (the default), Vi and Helix keys.
They only apply to a hardware keyboard: the on-screen keyboard and IME
composition are never intercepted, and without a hardware keyboard
nothing changes. The setting applies at once and follows you: the server
keeps it, so the web UI and your other devices use the same keys, and the
app takes the server's value when it connects. The phone keeps a copy for
when the server cannot be reached; a server too old to keep settings
leaves the choice on the phone.

The fields start in insert mode, so typing works as before. Esc goes to
normal mode, and a small indicator above the field shows NORMAL, INSERT,
VISUAL (Vi) or NOR, INS, SEL (Helix), with a count or operator still
being typed. After a message is sent the box is back in insert mode.

In the message box a hardware Enter sends, Shift+Enter is a line break
and Alt+Enter sends "after this answer", with every key set (in Vi and
Helix: in insert mode, and Enter in normal mode sends too). The
on-screen keyboard's Enter stays a line break. The other editors
(persona, memory, skills and prompts) keep Enter as a line break.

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
Change them later under Settings (the button on the home screen);
"Sign out" there makes the app forget the server, its passwords and the
unsent texts. A refused password is reported in the server's own words.

### Switching servers

In **Settings** tap **Add fallback**. Keep the primary address in
**Server address** and enter the second address in **Fallback address**.
Turn on **Use fallback server**, then **Test** or **Save**. Turn it off
and save to return. The app remembers both addresses and which one to
use after restart. Both servers use the same password. Only the primary
gets the saved reverse proxy login. With one server, leave the fallback
address empty.

Only switch once the chosen server is ready to be the sole writer.
The app never switches automatically. Changing the active address
clears offline caches, queued messages, Direct mode keys and local
conversations. Finish syncing first. Re-enable browser approval push
with a distributor configured for the chosen server's relay.

## Layout

| Path | What |
|------|------|
| `lib/net/` | Endpoint and auth headers, the HTTP/websocket transport, the REST client, the three-step server check. |
| `lib/chat/` | The chat engine: pi messages, the events reducer (`transcript.dart`, used for history and live events alike), the view grouping and tool labels, the outbox, the stream session with reconnect and heartbeat (`chat_session.dart`), the composer's uploads. |
| `lib/models/` | The API's JSON as Dart types, read leniently. |
| `lib/offline/` | The offline queue (`queue.dart`), what sends it (`sender.dart`), the retries with the app open (`runner.dart`) and closed (`background.dart`, the one periodic job, which also checks for new answers). No widgets. |
| `lib/notify/` | What is announced for which unread chats, and what was announced already (`answers.dart`). No widgets: the background job runs it. |
| `packages/answer_notify/` | The app's own small plugin over Android's `NotificationManager` (show, cancel, "may I", "is the app on screen"). A plugin and not a channel of `MainActivity`, because the background job's Flutter engine has no activity. |
| `lib/platform/` | File, gallery and camera pickers, image downscaling, the share sheet, speech and text-to-speech channels, the network listener. |
| `lib/state/`, `lib/storage/` | Riverpod providers; preferences and the keystore. |
| `lib/ui/` | Setup, home, chat (`lib/ui/chat/`), bot editor, scheduled tasks and their editor, memory, the library, the file browser and viewer, share sheet. |
| `android/.../MainActivity.kt` | The app's platform channels: shares in and out (text, and files through its own `FileProvider`), whether a speech recogniser and a text-to-speech engine exist, audio focus while reading, "the phone has a network again", the notification permission and tapped notifications. |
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

Besides the pickers and storage plugins: `flutter_svg` (MIT, pure Dart)
draws SVG answers; `flutter_tts` (MIT) talks to the phone's own
text-to-speech engine through `android.speech.tts`; `workmanager` (MIT)
wraps `androidx.work` (Apache-2.0, part of AndroidX) for the background
retry of the offline queue and the check for new answers;
`path_provider` (BSD-3) finds the app's private directory;
`local_auth` (BSD-3) is the optional fingerprint/screen-lock gate over
the cached chats (AndroidX Biometric, no Play services). Sharing and
the network listener need no plugin: they are a few lines in
`MainActivity.kt`. Answer notifications use `packages/answer_notify`
and Android's notification manager. Browser approval push uses the
open-source UnifiedPush connector and a distributor such as ntfy.

Permissions: `INTERNET`, `ACCESS_NETWORK_STATE`, `RECORD_AUDIO`
(dictation, asked when used), `POST_NOTIFICATIONS` (asked when the
check for new answers or browser approval alerts is switched on) and
`USE_BIOMETRIC` (only used when the fingerprint lock is switched on).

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

### Browser approval push check

Use a fresh API 34+ emulator with the debug app installed. In the
repository root, start the test server in a separate terminal.

```sh
go run -tags e2e ./assistants-android/test_e2e/approval_push 127.0.0.1:18535
```

With `ANDROID_HOME` set and Android build tools 36 installed, install the
test distributor, then run the test with your emulator's serial.

```sh
fixture=$(mktemp -d)
bash assistants-android/test_e2e/approval_push/build-distributor.sh "$fixture"
adb -s emulator-5554 install "$fixture/distributor.apk"
python3 assistants-android/test_e2e/approval_push/process.py emulator-5554 18535
```

The test configures the app against the loopback fixture, kills its
process with Android's background process command, and sends encrypted
expired and live messages. It checks that only the live message shows a
notification and that tapping it opens the approvals list.

## Sync and timeline

In **Settings**, open **Sync and timeline** to see recent activity on
the selected server. On the coordinator you can request a pass and
review conflicting versions. Check any suggested draft before applying
it. [Synchronization](../docs/synchronization.md) is optional.

A red warning above the active screen stays visible while there are
unresolved conflicts. Tap it for details. Use the coordinator for review.
The peer retains the last known count while disconnected.
