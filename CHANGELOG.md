# Changelog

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
