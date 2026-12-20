# Changelog

## Unreleased

- **A saved login can hold a one-time-code (TOTP) seed.** The write-only
  `totp_secret` is encrypted with the vault; entries report only
  `totp: true/false`. On a sign-in page that asks for a one-time code,
  the server derives the current six-digit code and types it into the
  site's own field, with the same origin check and confirmation as the
  password. Neither seed nor code reaches the model or the chat.
- **One request for the browser questions of every chat.** A signed-in
  client can ask `GET /api/confirmations` instead of polling every
  chat; each waiting question names its `bot_id` and `chat_id`, and the
  web UI and Android use it, falling back to the per-chat route on an
  older server.
- **A daily-budget refusal is one plain sentence, not raw JSON.**
  When the server's daily request/token/spending cap is reached, the
  chat shows "The daily LLM budget of this server is used up." (or the
  spending-limit sentence) once, without the "provider is busy, retry"
  wording; where the client knows the reset time, it adds it. Scheduled
  runs report the same sentence.
- **The browser holds transformed values and closes the channels it
  cannot see.** A request with a body, a `sendBeacon`, or a
  document/XHR/fetch query is held while the tab has filled values even
  when the page changed those values before sending. A script installed
  before the page's own refuses WebSocket, WebRTC, workers, worklets
  and `sendBeacon` to every host that is not on the development allow
  list (empty in a normal pod); `sendBeacon` to an allowed host goes
  through the held `fetch` path.
- **The server's tool routes fail closed on the caller's Linux user.**
  They refuse a ticket whose user the runner has not named, a caller
  the kernel cannot identify, a server that does not know whether bots
  have users of their own, and a ticket presented by another bot's
  user. The check reads both IPv4 and IPv6 sockets. With
  `ASSISTANTS_BOT_USERS=off` the ticket remains the only check.
- **Android can really be used offline.** A cold start without the
  server opens the cached bot list, chat list and chat history, so a
  message can be written into an existing chat and queued; it is sent
  once when the server answers again. The optional "Unlock with
  fingerprint" setting gates the cached chats behind the phone's
  biometric or screen lock. Caches are kept in the app's private
  preferences and removed on sign-out and with their bot or chat.
- **Web search and fetch no longer depend on a model provider's
  account.** The bots' `web_search` and `web_fetch` use the server's
  own `/web/search` and `/web/fetch` routes: a public search service
  and a direct read of the page, so an Ollama monthly cap no longer
  switches the web off. The direct fetch refuses loopback, private,
  link-local, metadata and reserved addresses (also after redirects
  and DNS rebinding), sends no provider key, and its text stays
  wrapped as untrusted content. The daily LLM budget is not spent by
  these two routes.

## 0.5.3

- **The module is now `git.buetow.org/assistants`**, like the other Go
  projects: every import, the install command in the docs, the image
  labels and the chart's home say so. The API and the clients are
  unchanged; the repository keeps answering at its GitHub address too.
- The web UI calls the bot form "Create new bot".
- The terminal client's `/bot` completes the bots and Tab cycles the
  completions.
- `mage install` puts the terminal client on the PATH on its own.

## 0.5.2

- **A saved login can be typed into a form whose fields have no
  label.** The page outline names an unlabelled text field from its
  `name` or `id`, and marks a password field `(password)`, so the
  server can find the two fields of a sign-in form that never named
  them. After the fill the listing keeps those names.
- If the page that is open is another host than the saved login's
  sites, the error says so and, when the site redirected, asks the
  user to add that host to the login. The match stays exact: both
  hosts belong on the login.
- The Android app is unchanged and stays at 0.5.0. Its vault screen
  already tells the user to add a redirected host; that text ships
  with the next Android release.

## 0.5.1

- **The browser daemon says more in its log**, for a log that is
  followed (`kubectl logs -f deploy/assistants-browser`,
  `docs/browserd.md`, "the log"). A failed call names why, in a few
  words of the daemon's own (`reason=address-refused`, `page-failed`,
  `busy`, `no-confirmation`, ...); a call says how many files it
  brought back, that it stopped at a question, or that it made a
  screenshot. A line says when a chat's browser session starts and ends
  and when a question is held for the person. Every five minutes, also
  when nothing happened, a status line says how many browsers, sessions
  and pages are open and how full the memory is. `/v1/status` has
  `pages`. The log still never carries an argument of a call: addresses,
  typed text and secrets stay out of it.
- The Android app is unchanged and stays at 0.5.0.

## 0.5.0

- **Every bot is a Linux user of its own** in the agent container
  (`docs/design.md`, "One user per bot"). A bot's shell can no longer
  read another bot's files, memory, sessions, temporary chats or the
  environment and memory of its processes, cannot signal or trace
  them, and cannot reach the runner's socket. The bot's directory
  belongs to its uid (20000 and up); the server still reads all of it.
  **On upgrade:** the agent container now starts as uid 0 with exactly
  the capabilities SETUID and SETGID (it becomes uid 1000 at once; the
  bots have none), so the namespace must allow the "baseline" Pod
  Security Standard. At its first start the runner copies every bot's
  directory once to the bot's user (needs free space for the largest
  bot; nothing is chowned, so it works on NFS); deleted bots in the
  trash are closed to the bots. `/api/info` has `"bot_users"`.
  `botUsers.enabled: false` (`ASSISTANTS_BOT_USERS=off`) keeps the old
  single uid, loudly. A home cannot be made more than 40,000 bots.
- Attachments are copied into the bot's directory when attached
  (`uploads/<id>/` below the bot's home); the note for the model names
  the copy. A bot can no longer open attachments of chats from before
  the upgrade (the clients still show them): attach the file again.
- The `bots` skill reads other bots through the server
  (`POST /tools/bots` on the loopback listener, with the chat's
  ticket; only for a bot whose profile has the skill). Every chat's pi
  has a ticket now, and the server refuses a ticket that comes from
  another bot's user.
- **A headless browser for the bots** (server side; the clients' parts
  follow). A bot with the new `browser` switch (off by default) has a
  `browser` tool: it opens pages that need JavaScript, clicks, fills
  forms, downloads files and takes screenshots. Chromium runs in a pod
  of its own (`assistants-browserd`, `docs/browserd.md`); only the
  server talks to it, with a token the agent container never sees, and
  the bots reach it through the server, as they reach the models. Each
  chat has its own browser session, which ends with the chat.
- **Every bot has its own Chromium process** in the browser pod
  (one context per chat inside it): started on the bot's first use,
  stopped five minutes after its last chat context and at once when the
  bot is deleted. A crash of one bot's browser does not touch another's
  pages. The daemon caps live browsers (4), contexts per browser (3)
  and pages in all (8), stops the browser that was idle the longest when
  another bot needs room or memory runs short (never one with a call in
  flight or an unanswered confirmation), and otherwise answers "The
  browser is busy with other bots right now. Try again in a minute."
  The browser pod's default memory limit is 2Gi. The daemon's API names
  the bot (`/v1/bots/{bot}/chats/{chat}/…`, `DELETE /v1/bots/{bot}`);
  `/v1/status` lists every bot's browser.
- **Page text is marked as untrusted for the model.** Everything in a
  `browser` result that comes from the page (title, address, text,
  element labels, dialog text, download names) stands inside
  `<untrusted-content source="web page">`; the browser's own sentences
  stay outside, and a page cannot close the wrapper.
- Fixed: after `find`, clicking an element by its label failed with
  "several elements match" when the element was also in the outline.
- **Nothing is sent without a yes.** A click or form that would send
  data is held and the person is asked in the chat (stream event
  `browser_confirm`, answered with `POST …/confirmations/{id}`); no
  answer in time is a no, and so is every such question in a scheduled
  run. Per bot: `browser_submit` `ask` (default), `allow-domains` with
  `browser_domains`, or `allow-all`.
- **Downloads and screenshots** land in the bot's home under
  `browser/downloads/` and `browser/screenshots/` (through the runner,
  with safe names, never executable, 50 MB at most); the text of a PDF,
  text or HTML file comes back with the download, so a small model can
  answer from it at once. A file of the home can be attached to a file
  field of a page.
- **A vault for logins.** Saved logins (label, sites, user name,
  password) live encrypted on the config volume (`ASSISTANTS_VAULT_KEY`)
  behind `GET/POST /api/vault` and `PUT/DELETE /api/vault/{id}`; no
  route returns a password. A bot may use the entries its `vault` field
  lists: `browser(action: "login")` asks the person once per chat and
  entry, and the server types the password into the page itself, only
  on the exact site the entry is for. The model sees "Filled the saved
  login for …" and nothing else.
- **API level 6** (`docs/API.md`, "Browser and vault"); `/api/info`
  says `browser`, `browser_reason` and `vault`.
- **The browser and the vault in the clients** (web UI, terminal
  client, Android app). The browser's question stands in a card
  directly above the message box, never under a notice: what kind it is
  (a form, a saved login), where the data goes (the site, first and
  large), every field with its label (a password as dots), what else
  the request carries, and the time left. The safe answer has the
  focus and Enter never says yes (a click or tap; `y` in the terminal).
  The card closes when anybody answered or the time is up, with one
  line in the chat; a chat opened later shows a question that waits;
  chats that wait are marked "waiting for you" in the lists, and the
  Android app raises a notification that opens the chat with the card
  (also when the app is left while a question waits; never for a
  temporary chat, and never with text from the page).
- **Saved logins** have a page in every client (menu, `/vault`, also
  `/logins`): list, add, change, delete (the question names the bots
  that lose it). A password is typed and sent once: it is never shown
  again, and no client keeps it (no draft, no storage, no log, no
  offline queue; the Android page cannot be screenshotted).
  Terminal: `assistants vault list|add|edit|rm` reads the password from
  a prompt without echo or from a pipe and refuses `--password`.
- **The bot form** has "Browser" (the switch, with the server's reason
  where there is none), what it may send without asking (ask every
  time, the listed domains, everything: with a plain warning), the
  list of domains, and the saved logins the bot may use. The `browse`
  and `vault` skills come with the switches and have no box of their
  own. `/browser` opens that part, `/browser on|off` switches it;
  `assistants bots edit --browser … --browser-submit …
  --browser-domains … --vault-entries …` in the terminal.
- A call of the `browser` tool reads at a glance ("open
  example.org/news", "fill 3 fields", "click 'Sign in'"), its
  downloads and screenshots are shown like research files and
  generated pictures, and the status line says what it does.
- Terminal: `assistants confirm <bot> <chat> [yes|no]` answers a
  question from a shell; `assistants ask` asks it itself on a terminal
  and names that command where there is none. An `ask` whose question
  ran out with nobody answering still prints the answer and exits with
  code 5, so a script can tell that from a run that did everything
  (and from one that failed: 1).
- On a server before 0.5.0, or one without a browser or a vault, every
  one of these is shown as unavailable with the reason.
- docs/API.md says what else a `browser_confirm` request may carry
  (`files`, `other_fields`).
- **Chart:** `browser.enabled` (default false) adds the browser pod,
  its Service and NetworkPolicy; `browser.seccomp` picks how Chromium's
  sandbox gets its system calls (`docs/browser-seccomp.md`). The Secret
  gets the keys `browser-token` and, optionally, `vault-key`.
- `just run` starts the browser pod and its fixture site beside the
  server; `just browser-accept` runs the acceptance tasks of the
  browser tool through a real bot. One run of every task needs about 75
  model requests per model; its budget is 120 per model (60 did not
  reach the last tasks). `just test` also runs the Node tests of the
  bots' extensions.
- Also in this release, from what was prepared as a separate one:
- Fixed, the browser and the vault:
  - A "yes" given in the last moment before a question ran out was
    sometimes taken by the API (`{"ok":true}`) and still ended as
    expired, so the form was not sent. An answer the server accepts is
    kept now; one that comes after the question closed is refused.
  - The browser no longer attaches a file of the old shared tree of
    attachments (`uploads/` below the home, the files from before the
    upgrade) to a page: a bot's shell cannot read them since every bot
    has a user of its own, and the server did not read them for the
    bot. A file a temporary chat uploaded can be attached now (it lies
    in the chat's own directory of the scratch).
  - The vault keeps no password under 4 characters: so short a string
    could not be blotted out of what the model sees when a page echoed
    it (`POST`/`PUT /api/vault` answer 400).
  - The vault's file and its local key are written to the disk before
    they are relied on: a power loss leaves the whole old vault or the
    whole new one.
  - A browser that fails to start no longer leaves two pipes and a
    profile directory behind.
- Fixed, the web UI: the top bar of a chat did not fit a phone or a
  narrow window: the chat's name was squeezed to nothing and the chat
  menu stood beyond the screen. The bar now leaves out in tiers what
  has another way in (the memory and the editor are in the chat menu
  then, the thinking level is `/effort`), and keeps the name.
- Fixed, the terminal client: `--help` on any command exits 0 (it was
  the usage error, 2) and names exit code 5; `bots list` ends a bot's
  line with its switches (`browser`, `vault:<n>`), which could be set
  from the command line but not read back.
- Fixed, the Android app: deleting the bot whose chat is open (or
  deleting it on another device) leaves that chat; the screen used to
  keep showing it under a placeholder bot.


- **Muse Glimmer 1.5 on the simulated Mac**:
  `mac-studio-sim/muse-glimmer-1.5-30b` paces answers with Meta's own
  M5 Max figures (about 56 tokens per second falling to 46 at 128K,
  1,400 falling to 810 tokens per second prefill). The answers come
  from its predecessor, Muse Glimmer 30B: no provider serves 1.5 with
  tool calls yet.
- **Mistral 5 Nano** (95B, 7B active, through OpenRouter) is in the model
  list, and so is `mac-studio-sim/mistral5-nano-95b-a7b`, which paces
  its answers like a Mac Studio M5 Max with 64 GB would: the 3-bit
  build that fits there, about 75 tokens per second falling to 51 at
  195K, 2,000 to 3,200 tokens per second prefill, and a context capped
  at 195K. An estimate from measurements on neighbouring machines;
  none exists for this one. A simulated model can now have a smaller
  context window than its cloud model (`contextWindow` in the
  simulator's `config.json`).
- **A new bot can be set up completely before it exists**, its profile
  picture included. In all three clients the form of a new bot is the
  form of the editor, so the two cannot drift apart again. Web UI: "New
  bot" has the picture row (a file, or "Generate picture…" with preview
  and "Try again"). Android: "Generate picture…" works on the "New bot"
  screen, and its button says "Create". Terminal client: `/bot new
  [name]` opens the same list of rows as `/bot` (persona, model,
  thinking, web, pictures, skills, tools, accent, picture from a prompt
  or from a file) and "Create bot" sends it; the editor got the row
  "Picture from a file" too. `assistants bots create` and `bots edit`
  take `--avatar <file>` and `--avatar-prompt "text"`, and `create`
  sends all settings in one request.
- The bot is created first and its picture stored right after, in the
  same action. When the picture cannot be stored the bot stays, and the
  client says "… was created, but its picture was not saved: …" instead
  of failing half-silently or creating the bot twice.
- Server, API level 5 (shared with the scheduled tasks' model and run
  history): `POST /api/avatar/prompt`, `POST /api/avatar/generate` and
  `GET /api/avatar/preview/{id}` make a profile picture from a prompt
  for a bot that does not exist yet. The preview belongs to no bot;
  the client keeps the PNG and sends it with `PUT …/avatar` after
  `POST /api/bots`. A picture is only made when the person presses
  Generate, and counts against the day's pictures like any other.
  Older servers: the clients offer the picture from a file in the form
  and the generated one in the editor, and say why.
- **A scheduled task can have its own model.** The form of a task (new
  and edit) has a model picker in all three clients; its first entry,
  "Bot's default (currently <model>)", is preselected. A task without a
  model runs with the model its bot has **when the run starts**, not
  the one it had when the task was made: give the bot another model and
  its tasks follow. The lists name a model only where a task has its
  own. Terminal: the row "Model" in the task form, and
  `assistants schedules add … --model provider/id`; the new
  `assistants schedules edit <bot> <id> [--title] [--rule] [--keep]
  [--prompt] [--model]` changes a task, and `--model ""` (or `--model
  default`) goes back to the bot's default. Thinking stays the bot's
  level.
- A model the server does not have (or has no key for) is refused when
  a task is saved, in a sentence. When a task's model has **gone by the
  time of a run**, the run fails with "The model x/y this task is set
  to cannot be used: … Choose another model for the task, or the bot's
  default." in its last result; no chat is made, no other model answers
  in its place, and three such runs switch the task off like any other
  failure.
- **`/tasks`** (also `/scheduled` and `/cron`; in the terminal also the
  old `/schedules`) in a chat opens the overview of the scheduled
  tasks: those of the chat's bot, with a switch to "All bots" and back
  (`/tasks all` starts there; terminal: `a`). Each task shows its
  title, the rule in words, the next run, its model if it has one,
  whether it is on, and how and when the last run went; from there a
  task is made, edited, switched, run now and deleted. The command is
  the client's and is never sent to the bot.
- **Past runs of a task**: the server now remembers the last 50 runs of
  every schedule (when, how long, ok or the failure sentence, the model
  that answered, the chat). "Past runs" on a task lists them, with a
  link to each run's chat; a run whose chat was deleted says so.
  Terminal: `h` in `/tasks`, and `assistants schedules runs <bot>
  <id> [--json]`. Runs from before this version are not in the
  history, except each task's last one.
- Server, API level 5 (shared with the new-bot picture): `model` on a
  schedule (`POST`/`PUT`, `""` clears it), `finished` and `model` on a
  run, `GET /api/bots/{bot}/schedules/{id}/runs`. Against an older
  server the clients show the model control disabled or replaced by the
  reason and offer no past runs; the terminal commands refuse `--model`
  and `runs` with "it needs assistants 0.5.0 or newer" rather than
  sending what would be ignored.

- **The web sidebar is tidied up.** It keeps the bots, the open bot's
  chats with their search, and "New chat". Everything else moved into
  one menu at its top (☰), in three groups (This bot, All bots, App);
  each entry shows its slash command and its keyboard shortcut. The
  menu is reached and left by keyboard (arrow keys, Home, End, a
  letter, Escape; the focus stays in it) and read out as a menu. The
  shortcuts of before work as before.
- **Slash commands for everything, the same in all three clients**:
  `/settings`, `/mem`, `/tasks`, `/files`, `/bot`, `/newbot`, `/skills`,
  `/prompts`, `/shares`, `/temps`, `/usage`, `/keys`, `/theme`,
  `/speak`, `/sidebar`, `/rename`, `/search`, `/export`, `/share`,
  `/about`, `/logout`, `/help` and the ones there were (`/new`,
  `/temp`, `/clear`, `/model`, `/effort`); `/server` on Android. Typing
  `/` lists them and filters while you type, `/help` lists all with one
  line each, a command without its argument opens the list to pick
  from, and a command the server cannot serve is listed with the
  reason instead of hidden. The list is `testdata/commands.json`, which
  each client's table is tested against, and is documented in
  `docs/commands.md`. Terminal: `/bot` alone now lists the bots to
  switch to (`/bot <name>` switches); the form it used to open is
  `/settings` or `/bot edit`. `/keys` alone lists the key sets.
- **Themes.** Beside Light and Dark (unchanged) there are Solarized
  Light and Dark, Cyber, Retro Future, Terminal Green, Amber CRT,
  Polar, Ember, Paper, Midnight and High Contrast Light and Dark, the
  same in all three clients (`testdata/themes.json`; every theme is
  tested for WCAG AA contrast). `/theme` opens the list with a live
  preview, `/theme <name>` sets one; "System" still follows the device,
  and you choose which theme it wears when light and when dark
  (`/theme system paper midnight`). The web UI and the Android app keep
  the choice with the account (`theme`, `theme_light`, `theme_dark` in
  `/api/settings`, API level 5), so both wear the same; the terminal
  client keeps it in `config.toml`, because a terminal has colours of
  its own, and looks exactly as before until a theme is chosen
  (true colour, 256 colours where that is all there is, nothing with
  `NO_COLOR`). On Android the status bar and the navigation bar wear
  the theme too. The public share page keeps its neutral look.
- **A bot has a name and, if you like, a role**: "Dr. Lagos", the
  "Nutritionist". The form of a bot (new and edit, in all three
  clients) has "Name" and "Role (optional)"; both are shown wherever
  the bot is named: the lists of bots, the chat's head, the pickers,
  the scheduled tasks, the shared links and the public share page, the
  temporary chats, the export, and notifications ("Dr. Lagos ·
  Nutritionist"). Searching or switching bots finds a bot by its role
  too, and the bot is told its role ("Your name is Dr. Lagos. You are
  the user's Nutritionist."). Terminal: `assistants bots create|edit
  --role`, (`--role ""` clears it) and a ROLE column in `bots list`.
  Server, API level 5: `role` on a bot (up to 40 characters, one line),
  `bot_role` beside every `bot_name`. Against an older server the
  clients switch the field off and say why.
- **Every model selector says where the model is hosted**, in the row
  and for the chosen model: "gemma4 31B · Ollama API", "Qwen4 35B-A3B ·
  OpenRouter API", and for a simulated one both facts ("… · OpenRouter
  API, paced like a Mac Studio M5 Max 64GB"; "OpenRouter · simulated
  Mac" where room is tight). The server makes the words in one place
  (`host`, `hosted`, `hosted_short` in `GET /api/models`), so a further
  host, such as a real local Mac, needs no change in any client; an
  older server's models are labelled from their provider. New:
  `assistants models` lists the models with their hosts. In the web UI
  the model under an answer says its host in its tooltip.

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
