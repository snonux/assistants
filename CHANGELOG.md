# Changelog

## 0.4.3

- Android app 0.4.3: after "/clear", "Clear conversation" or deleting the open chat, the notice with Undo no longer lies on the message box and Send (it stayed there until answered, and a tap on Send hit Undo): the composer is the chat screen's bottom bar, which notices appear above, the notice leaves after 7 seconds again, and the screen no longer adds "This chat was deleted." for a deletion it asked for itself.

## 0.4.2

- Server, API level 4 (`/api/info` says `"api": 4`): **temporary
  chats**, chats that are not kept.
  `POST /api/bots/{bot}/chats {"temporary":true}` makes one; its info
  has `temporary` and `expires`. It is in no chat list, search, unread
  list or bot preview, cannot be shared, branched or restored (409
  `temporary`), can be exported as Markdown, and ends on `DELETE`, when
  nothing was said in it for `ASSISTANTS_TEMP_TTL_MINUTES` (default 60;
  chart: `temporary.ttlMinutes`) and with the server. Its session file
  and the uploads sent with `POST /api/uploads?chat=<id>` live on a
  memory-only scratch volume and are removed with it. The stream has
  the event `expires` and ends with `closed` and a `message` to show
  ("This temporary chat has ended."). In it the bot cannot write its
  memory with `write` or `edit`, and says so. At most
  `ASSISTANTS_TEMP_MAX_CHATS` (5; chart: `temporary.maxChats`) at a
  time; none while `ASSISTANTS_DEBUG_REQUESTS` is set or without the
  scratch (403 `temporary_off`; `/api/info` has `temporary`, and
  while it is false `temporary_reason`, the sentence of that 403, so a
  client says it on its disabled entry without asking). The limit is
  global, over all bots and devices. `GET /api/temporary` lists the
  open ones (`bot`, `bot_name`, `id`, `name`, `created`, `expires`,
  `running`, and `limit`; nothing of what was said) and
  `DELETE /api/temporary` ends them all, so that a chat whose id a
  client lost (a crashed tab, a killed app) can be opened again or
  ended instead of holding the limit until its time is up. A temporary
  chat is named "Temporary chat" until it is renamed: no title is made
  from its first message, which would carry the conversation into that
  list and into app bars. The 404 for an id the server remembers as an
  ended temporary chat has the code `temporary_ended` (REST routes,
  the stream's refused upgrade, whose body is that JSON, and the
  `error` notice of a late prompt); an unknown id stays `not_found`.
  Deleting a bot ends its temporary chats (closed `deleted`, scratch
  removed), also one made while the delete was under way.
- Deployment: a new volume, mounted at `/run/assistants-temp` in both
  containers (read-only in the server). The chart adds it as an
  emptyDir of medium Memory (`temporary.scratchSize`, 512Mi, counted
  against the agent container's memory; `temporary.enabled: false`
  leaves it out); `just run` makes a tmpfs volume. A pod without it
  runs as before, without temporary chats: the server makes none on a
  scratch that is not memory. `ASSISTANTS_TEMP` names the directory.
- Web: "New temporary chat" beside the + of a bot's chats, in the
  chat's menu and on Ctrl+Shift+L (greyed while the server makes none,
  with the server's `temporary_reason` as its tooltip; a click then
  shows that sentence without asking the server). When a create
  answers 429 `temporary_limit`, the dialog "Temporary chats" lists
  the open ones by bot and time left, with "Open" and "End" per row
  and "End all"; the chat menu has "Temporary chats…" for it whenever
  any are open (asked at a few moments, never on a timer, never
  stored). The chat is made on the
  server at once. Its view has a dashed head and the line "Temporary
  chat · Not saved on this server. Still sent to the model provider."
  with the time left, kept current by the stream's `expires`, and "End
  now" (asks first). No share, no edit-and-branch, "Ask again" only on
  the last question; export and print stay. Files go up with
  `?chat=<id>`. `/clear` ends it and opens a new one, without Undo. On
  `closed` (deleted, expired, lost), on any 404 of a chat known as
  temporary and on 404 `temporary_ended` of any chat (a reload on the
  address of one that is over) the server's sentence replaces the
  message box, with "New temporary chat" and
  "Back to chats", and nothing reconnects. The browser stores nothing
  of it: no draft text, no id outside the address. The line "From the
  scheduled task …" takes the title from the chat's `scheduled_title`.
- Android app 0.4.2 (API level 4): "New temporary chat" in the chat
  menu and the chat drawer (disabled, with the server's
  `temporary_reason` as its second line, while `/api/info` has
  `temporary: false`). When a create answers 429 `temporary_limit`,
  the sheet "Temporary chats" lists the open ones of all bots by bot
  and time left, with "Open" and "End" per row and "End all". A banner with
  the promise, the live time to the end and "End now"; the end
  (`closed`, or any 404) takes the composer away and offers a new
  temporary chat or Back. The id is kept in memory only; the drawer row "N temporary
  chats open" (the count from `GET /api/temporary` when the drawer
  opens, never stored) opens that sheet, so chats an app that was
  killed left behind are reachable again. 404 `temporary_ended` shows
  the end also for a chat opened by its id alone; no draft,
  no read mark, no entry in the offline queue: without a server a
  message fails in place ("Not sent: the server is not reachable.
  Temporary chats are not queued.") with Retry and Delete. Uploads go
  with `?chat=`. No share link, edit-and-branch or ask-again in it.
  `/clear` deletes it and opens a new one, without Undo. Back asks
  "End the temporary chat?". The setting "Hide temporary chats from
  screenshots and the app switcher" (on by default) sets
  `FLAG_SECURE` while one is on screen. The "From the scheduled task …"
  line uses the chat's `scheduled_title`.
- Terminal client (API level 4): `/temp`, and Ctrl-T in Ctrl-K, open
  a temporary chat, made on the server at once. A line at the top for
  as long as it is open: "Temporary chat · not saved on this server,
  still sent to the model provider · ends in 58 min" (the time from the
  stream's `expires`), and `◌ Temporary` in the status line. It is not
  in the sidebar or in Ctrl-K and not in the state file: not the last
  chat, not a draft; the text of its message box is kept in memory
  only (Ctrl-E writes it under `/dev/shm` where there is one). `/end`
  ends it after a y/N question; `/clear` ends it and opens a new one,
  without undo; `/export` works. `/share` and `/edit` answer with the
  server's 409 sentence without asking it; Up offers no edit, Ctrl-X
  offers neither `e` nor `s`, and `r` only for the last question.
  Attachments go up with `?chat=`; files attached before are sent
  again for the chat, and its own are never carried into another
  chat. Opening another chat over it leaves it open on the server
  (`/temp` goes back, with its text and files). On `closed` (deleted,
  expired, lost), on a 404 of its stream or of an upload, and on 404
  `temporary_ended` for a chat opened by its id alone, the
  server's sentence is shown, nothing more can be sent ("/temp for a
  new temporary chat, Ctrl-K for your chats") and nothing reconnects.
  Quitting with one open asks "End the temporary chat? It is lost when
  you quit." and deletes it. `assistants ask --temp` asks in a
  temporary chat and deletes it afterwards, also on an error and on
  Ctrl-C; with `-c` it is a usage error; `--json` has
  `"temporary":true`; nothing is written for `-c last`. 403
  `temporary_off` and 429 `temporary_limit` are shown as the server
  words them (and exit 1, not 3); while `/api/info` says why the
  server makes none, `/temp` and `ask --temp` say that sentence
  without a request. The 429 comes with the way on: `/temp list` shows
  the open temporary chats of all bots and devices (Enter opens one, `d`
  ends it, `D` ends all, each after a y/N question) and `/temp end-all`
  ends them. A server before 0.4.2 is told so and
  not asked. The "From the scheduled task …" line uses the chat's
  `scheduled_title`.
- Go client: `CreateTemporaryChat`, `TemporaryChats`,
  `EndTemporaryChats`, `IsTemporaryEnded`, `IsTemporaryLimit`,
  `Info.TemporaryOff`, `UploadFileFor` and
  `UploadBytesFor`, `Info.Temporary`, the `expires` event, and a
  stream's `closed` notice as a typed `*ClosedError` with the reason
  and the server's message (an ordinary chat's reads as before). A
  refused stream keeps the server's sentence instead of "websocket
  refused".
- What "temporary" does not mean is in `docs/design.md`: the
  conversation still goes to the model provider, the bot's shell is
  not fenced, and files the bot writes on request stay.

## 0.4.1

- Server, API level 3 (`/api/info` says `"api": 3`):
  - Scheduled tasks: a prompt for a bot daily, on week days, every N
    hours or once; each run is a new chat, which shows up as unread and
    carries `scheduled_by`. `GET/POST /api/bots/{bot}/schedules`,
    `PUT/DELETE …/{id}`, `POST …/{id}/run`, `GET /api/schedules`. One
    run at a time, a run timeout, off after three failures in a row,
    skipped at a daily cap, at most one catch-up run after the server
    was away and none for a run that had started; `keep` result chats
    per schedule. Clock times are in `ASSISTANTS_TZ` (chart:
    `timezone`); `ASSISTANTS_SCHEDULE_TIMEOUT_MINUTES` (chart:
    `schedules.timeoutMinutes`).
  - Pictures: bots with `images` on get the tool `generate_image`
    (prompt, optional aspect). The picture is saved in the bot's
    `images/` and shown from `details.images`. The model proxy makes
    it with one fixed model, `ASSISTANTS_IMAGE_MODEL` (default
    `google/gemini-3.1-flash-lite-image` through OpenRouter, about 3
    cents a picture; `off` for none), at most `ASSISTANTS_MAX_IMAGES`
    a day (default 20) and within the day's money cap (chart:
    `images.model`, `images.maxPerDay`). `/api/info` has `images`,
    `usage.images` and `limits.images`.
  - A profile picture from a prompt: `GET …/avatar/prompt` suggests
    one, `POST …/avatar/generate` makes a preview,
    `GET …/avatar/preview/{id}` shows it, `POST …/avatar/use` stores it.
  - `/deepresearch <question>`: sub-questions, searches, pages, a note
    after each page, a report in `research/` with the numbered pages
    that were read, and a summary that names it. A cap on sources per
    run (`ASSISTANTS_RESEARCH_SOURCES`, default 25; chart:
    `research.maxSources`), pages cut to 12,000 characters (`max_chars`
    on `web_fetch`), progress in the status line.
  - `details.files` on the results of `write` and `edit`: the files a
    bot wrote, for the clients to offer as chips.
  - Deep research must read: the report's `write` is refused until
    three pages were fetched (half the cap when that is under six),
    with a sentence that says what to do; the last web calls are kept
    for pages; a page that failed is no source. The "## Sources"
    section is always written by the extension from the pages really
    fetched, also when the model wrote none or read none, and says
    "Only N sources could be read." when they were too few. Citations
    like "[1, 3, 4]" are checked too. After each note the tool says
    how many sub-questions of the plan have no note yet.
  - A message sent as a prompt template (`/deepresearch …`,
    `/nutrition` with a photo) is given back as typed, not as the
    template's text: in the history, the stream, `…/fork`, the export
    and shares.
  - The status line `assistants` is cleared when its tool call ends,
    not at the end of the run.
  - Chat info has `scheduled_title`, the schedule's title at the time
    of the run; it outlives the schedule.
  - The errors of the schedule and avatar routes are whole sentences
    ("That time is already past: pick a later one."). docs/API.md says
    what was open: `rule` is always an object, `rule.at` comes back
    with the server zone's offset, an unchanged rule does not replan,
    the `client_id` memory is per chat, when a status is cleared.
  - A branch of a branch is named "… (branch 2)", "… (branch 3)".
    Share info has `bot_name`. `/api/info` has `timezone`.
- The tools the bots get are written for small models: one call per
  step, results that say what to do next, errors that say what
  happened. Checked live with gemma4 and qwen4.
- Web UI:
  - "Scheduled tasks": a page per bot (the chat's menu, the bot editor)
    and one for all bots (the side panel's foot), with the rule in the
    server's words, the next run in the server's time zone, the last
    run with its chat, a switch, "Run now" (the list is asked until the
    run is over), Edit and Delete. The editor builds the rule: daily
    at, weekdays at with day chips, every N hours, once at. A chat a
    run made has a clock in the list and "From the scheduled task …"
    under its head.
  - Pictures: the bot editor's switch "May generate pictures" (not
    movable where the server makes none), "Made a picture" as the tool
    line, the day's pictures in the usage line, and "Generate
    picture…" next to the avatar upload: prompt, preview, try again,
    use. A click on a picture (a photo, a generated picture, an SVG)
    opens a viewer over the page instead of a tab; downloads keep the
    file's ending.
  - Files a bot wrote (`details.files`) are chips under its answer and
    open in the files page, which now shows a file (Markdown rendered,
    text, pictures) with a download instead of only downloading it.
    "Research a topic in depth" among the suggestions of an empty chat.
  - The status line shows what the bots' tools report ("Making a
    picture…", "Reading source 7 of 25: example.org"); until now only
    the simulated models' line was read.
  - The list of shared links names the bot of each link.
- Terminal client:
  - `/schedules` (`/schedules all` for every bot): the tasks with the
    rule in the server's words, the next run in the server's time
    zone and the last run; Enter edits, `n` new, Space on or off, `r`
    run now (asked until the run is over, also after the list is
    closed), `d` delete, `o` opens the last result. The editor is a
    form like the bot's; the rule is typed in words ("daily 07:30",
    "weekdays mon,wed 07:30", "every 6 hours", "once 2026-12-24
    18:00") and made into the rule here, with the reason when it
    cannot be read; the prompt is a line, or Ctrl-E for `$EDITOR`. A
    chat a run made has a clock in the sidebar and in Ctrl-K and "From
    the scheduled task …" at its top.
  - `assistants schedules [bot] [--json]`, `schedules add <bot> --rule
    "…" [--title T] [--keep N] [--disabled] <prompt…>`, `schedules
    run|on|off|rm <bot> <id or title>`; `run` waits for the result and
    fails when the run did.
  - Pictures: "Made a picture" as the tool's line (and "Making a
    picture…" while it runs), the day's pictures in `/usage` and the
    sidebar, the switch "Pictures" in `/bot` and `bots create|edit
    --images | --no-images`; where the server makes none, the switch
    says so.
  - A profile picture from a prompt: "Generate picture" in `/bot`
    (the server's prompt to change, then Open preview, Use, Try again,
    Change the prompt) and `assistants bots avatar <bot> --generate
    ["prompt"] [--yes]`, which saves the preview to a temporary file,
    opens it and asks "Use this picture? [y/N/again]".
  - Files a bot wrote (`details.files`) are lines under its answer,
    `▤ research/2026-12-19-x.md · /view · /save file`. `/view [n]`
    shows a Markdown file in place of the chat, rendered as the
    answers are (`s` saves, `e` `$EDITOR`); `/save file [n] [path]`
    writes one. `/deepresearch` completes from the server's command
    list; "Took a note: …" is the line of `research_note`.
  - The status line shows what the bots' tools report in place of the
    tool's general wording ("Reading source 7 of 25: example.org"
    instead of "Reading a page…").
  - `/shares` and `assistants shares` name the bot of each link.
  - The hint under a list and under a question wraps instead of being
    cut on a narrow screen; the box of a question is as wide as the
    screen; the bot form shows all its rows.
  - All of it asks for a server of level 3 first and says "the server
    is too old for this (it needs assistants 0.4.1 or newer)".
- Android app (0.4.1, API level 3; what an older server lacks is
  hidden):
  - "Scheduled tasks" in a chat's menu (that bot's) and in the
    settings (all bots): title, the rule in the server's words, the
    next run on the server's clock, the last run with its chat, a
    switch, "Run now" (asked until the run is over), Edit, Delete, and
    why the server switched a task off. The editor builds the rule
    with a time picker, day chips, a number of hours or a date and
    time. A chat a run made has a clock in the chat list and "From the
    scheduled task …" on top.
  - Notifications for answers that arrive while the app is closed:
    Settings → "Check for new answers in the background" (Off, every
    15 min, hourly, every 6 hours), done by the periodic job that also
    retries the offline queue; Android may delay it. One notification
    per bot ("Coach: 2 new answers"), private on the lock screen, with
    the answer's text only if "Show message text in notifications" is
    on; a tap opens the chat, or the bot's chat list when several have
    news; nothing is announced twice, and a notification goes when its
    chat is read. The permission (Android 13 and later) is asked when
    the check is switched on, never at start; refused, the setting
    stays Off and says where to allow it. New permission:
    `POST_NOTIFICATIONS`. No push service and no new dependency: a
    small plugin in `packages/answer_notify` over the platform's
    `NotificationManager`.
  - Pictures: the bot editor's switch "May generate pictures", "Made a
    picture" as the tool line with the picture under it (full screen,
    share, save), the day's pictures in the usage line, and "Generate
    picture…" under the avatar: the server's prompt, Generate, a
    preview, Try again, Use.
  - "Research in depth" among the suggestions of an empty chat. Files
    an answer wrote (`details.files`) are chips under it; the file
    viewer renders Markdown, with the source, Share and Save. The
    status line shows what the bots' tools report, while a tool runs.
  - A message that is "Sending…" is kept in the offline queue until
    the server acknowledged it, so closing the app in that moment
    does not lose it.
  - "Shared links" names the bot of each link. A long branch title is
    cut in front of "(branch 2)", not through it. Below 360 dp the
    chat's bar keeps the bot's name and moves "New chat" and the model
    into its menu. The queue banner's text has room above and below.

## 0.4.0

- Server, API level 2 (`/api/info` says `"api": 2`):
  - Branching: `POST …/fork` at one of your messages makes a new chat
    with the history before it and gives the message back for the
    composer; the old chat is not touched.
  - Unread marks per chat, kept on the server (`POST …/read`,
    `unread` and `last_answer` in chat info, `unread` per bot,
    `GET /api/unread`). Chats that exist at the upgrade start as read.
  - Export of a chat as Markdown (`GET …/export?format=md`, `&tools=1`).
  - Share links: a public, read-only snapshot of a chat or of some
    messages under `/s/<id>`, with optional pictures and expiry;
    list and revoke. `ASSISTANTS_SHARES=off` switches them off,
    `ASSISTANTS_PUBLIC_URL` makes the links whole (chart:
    `shares.enabled`, `shares.publicURL`).
  - Pictures the bots make are served for display
    (`GET /api/files?path=…&inline=image`, by content, never SVG).
  - The bots know that an SVG in an `svg` code block is shown as a
    picture.
- Model proxy: only the models of `models.json` are forwarded; requests
  that carry the marks of a web page (`Origin`, `Sec-Fetch-Site`, a
  foreign `Host`) are refused; what the providers charge is counted
  (`cost_usd` in `/api/info`) and capped per day with
  `ASSISTANTS_MAX_COST_USD` (default 5, 0 for none; chart:
  `limits.maxCostUSD`).
- Terminal client: Up in an empty message box (or `/edit`) edits your
  last message in a branch; in Ctrl-X `e` edits any of yours, `r` asks
  again, `s` shares, `v` reads aloud. `/speak` (and `ask --speak`)
  reads answers through `spd-say`, `espeak-ng` or `speak_command`.
  SVG answers are one line with `/save` and `/open`; pictures made by
  tools open with `/open`. `/export`, `/share`, `/shares`; unread dots
  in the sidebar and the switcher; the day's cost in `/usage`.
  `/edit` used to open `$EDITOR`: that is `/editor` (and Ctrl-E) now.
- `assistants chats`, `unread`, `fork`, `export`, `share`, `shares`.
- Web UI: SVG in an answer is shown as a picture (drawn as an image,
  never as markup; source, SVG and PNG download under it); a speaker
  button reads an answer aloud and "Read answers aloud" reads them as
  they are written (voice and speed per browser); Edit on your own
  messages and Up in the empty message box open a branch with the
  message to change, Ask again on an older message asks it in a
  branch; the chat's menu exports Markdown, prints (or saves a PDF)
  and shares; "Shared links" lists and revokes; unread dots on chats
  and bots and the count in the tab's title; today's cost in the usage
  line; pictures a tool made are shown under it.
- The public page of a shared link (`/s/<id>`): the messages with the
  same renderer as the app, light or dark, printable, no script or
  style inline.
- `testdata/speech_cases.json`: what is said when an answer is read
  aloud, one file of cases for the three clients.
- Android app (API level 2; what an older server lacks is hidden): SVG
  answers as pictures (cleaned first, never fetched or run; source, Save
  SVG, Save/Share PNG, full screen); a speaker button and "Read answers
  aloud" with the phone's text-to-speech engine (voice, rate; hidden
  without an engine); Edit, Up in the empty message box and Ask again
  branch the chat; Share on every message (text, picture) through
  Android's share sheet, "Share as link…", "Share chat as link…" and
  Settings → "Shared links"; "Export as Markdown"; unread dots and
  counts; today's cost in the usage line; pictures a tool made under its
  line; list numbers past 99 keep their width.
- Android app, offline queue: a message sent while the server cannot be
  reached waits on the phone ("Waiting for the server", with its files
  and also into a chat that does not exist yet) and is sent in order
  when the server answers again: with the app open at once and on a
  gentle clock, with the app closed by a periodic WorkManager job
  (Settings → "Retry queued messages in the background": off, 15 min,
  hourly, 6 hours). No message is sent twice: a resend carries the same
  `client_id`, which the server takes once (it remembers them for 14
  days, across restarts). A try that was cut short by the app being
  killed no longer holds the queue back for five minutes after the next
  start. The bot list of the last load is
  shown when the app starts without a connection. New dependencies:
  `flutter_svg`, `flutter_tts`, `workmanager`, `path_provider` (MIT,
  MIT, MIT, BSD-3; no Google Play services).

## 0.3.1

- Terminal client: edit a bot's memory inside the chat (`/mem`), with
  the selected editor keys; Ctrl-S saves, Ctrl-E hands over to `$EDITOR`.
- Terminal client, after a hands-on run against a live server: undo of
  `/clear` works, typed words that name a key ("delete", "end") are
  text, follow-up messages keep their order, layout fixes; `bots
  create` starts with web search on, refuses a bad model before it
  creates anything, and a name two bots share is refused.
- A photo sent with a prompt template (`/nutrition`) is shown in the
  message in every client, also after reopening the chat.
- Deleting a bot or a chat while it answers waits for its process to
  end, so no session directory is written back.

## 0.3.0

- Every answer shows its model, tokens per second, time to first token
  and prefill speed; the chat shows its context size. All clients.
- `/thinking` (or `/effort`) changes the thinking level of a chat.
- Settings (editor keys, theme, hidden sidebar) are kept on the server
  and follow you to every client and browser.
- The web UI's side panel can be hidden (Ctrl+\); keyboard shortcut
  list (`?`); theme choice; dictation where the browser has it.
- The three clients have the same features: bots, library, files,
  memory, search, tool details, follow-up messages, drafts, sign-out and
  more in the terminal client and the Android app; ask-again and copy on
  every message in the web UI.
- Prompt caching: a changed memory index or date no longer rewrites the
  start of the prompt (which made the model read the whole chat again);
  it is appended as a patch. OpenRouter chats stay on the upstream that
  holds their cache.
- `ASSISTANTS_DEBUG_REQUESTS=dir` writes the model requests to a
  directory, for looking at what is really sent.
- A photo sent with `/nutrition` shows in the message again.

## 0.2.1

- A GIF or WebP picture in a chat no longer makes providers refuse
  every later message ("invalid image input"): the proxy sends them as
  PNG. Chats that already hold such a picture work again.

## 0.2.0

- One login: the password (`ASSISTANTS_PASSWORD`, Secret key
  `password`; the old names still work). Wrong guesses are throttled.
- Vi and Helix editor keys for the message box in the web UI, the
  terminal client and (with a hardware keyboard) the Android app.
- Terminal client: write a message in `$EDITOR` (Ctrl-E, `/edit`).
- `/clear`: start the conversation over with an empty context, with undo.
- Switching the model in a chat asks: continue, or start fresh with an
  empty context while the earlier messages stay on screen.
- Memory editors no longer overwrite what the bot wrote meanwhile
  (`version` and `if` in the API, 409 `conflict`).
- After a code audit: the daily token cap holds against parallel and
  usage-less requests; files a bot plants in its home (FIFOs, huge or
  overlong session files) cannot hang or bloat the server; a hung pi
  start no longer blocks the lists; bounded replay buffer and dialogs;
  a resent prompt runs once; the terminal client strips control
  sequences from model and tool output; clients resume a run at the
  right position, resend unacknowledged messages and remember a Stop
  pressed while offline; 201 answers are JSON; uploads over the limit
  answer 413.
- `PLAN.md` became `docs/design.md`.

## 0.1.1

First release.

- Server (`assistantsd`): bots with profile, avatar and memory; chats as
  pi sessions; one websocket stream per chat that several clients share
  and resume; attachments (images inline, documents converted to text);
  an LLM proxy that holds the API keys and a daily budget.
- Two-container pod with the bots in a container that has no secrets,
  a read-only configuration and a fenced network. Helm chart.
- Web UI, terminal client (`assistants`, with a TUI and a pipe-friendly
  `ask`), Android app.
- Skills and prompts: `/remember`, `/memory`, `/bots`, `/nutrition`,
  `/research`.
- Simulated Mac Studio models (`mac-studio-sim/…`).
