# assistants API, level 7

One API for the web UI, the Android app and the terminal client. JSON
everywhere.

`GET /api/info` says what the client talks to and whether it can work:

```json
{"name":"assistants","api":7,"version":"0.6.0",
 "ready":true,
 "providers":{"ollama":true,"openrouter":true},
 "usage":{"day":"2026-12-18","requests":212,"tokens":4100000,"cost_usd":0.41,"images":3},
 "limits":{"requests":3000,"tokens":30000000,"cost_usd":5,"images":20},
 "resets_at":"2026-12-19T00:00:00Z",
 "device_pairing":true,"chat_import":true,
 "shares":true,
 "html_export":true,
 "events":true,
 "branch_tree":true,
 "temporary":true,
 "images":{"enabled":true,"model":"google/gemini-3.1-flash-lite-image","used":3,"limit":20},
 "browser":true,"vault":true,
 "bot_users":true,
 "timezone":"Europe/Sofia"}
```

`bot_users` says whether every bot runs as a Linux user of its own in
the agent container (`docs/design.md`, "One user per bot"). `false`
means the server was started with `ASSISTANTS_BOT_USERS=off`: the bots
can then read each other's files and processes. No client needs it to
work; a diagnostics view may show it.

`html_export: true` advertises standalone HTML chat export. Web and
Android show the HTML choice when the flag is true. Markdown export
continues to require only API level 2.

`branch_tree: true` says that `GET …/chats/{chat}/tree` is there; a
client without it hides or explains its tree of branches.

`GET /healthz` answers `ok` without credentials: the server is up
(behind a reverse proxy with its own login it is the proxy that answers
first).

A client checks `api` before it uses something added in a later level.
Level 2 added: fork, export, unread marks, shares, `inline=image` on files and
`cost_usd` (what the providers charged today, where they say; a limit
of 0 is no cap).
`usage.cost_usd` is what the answers of the providers said they cost
(OpenRouter names it per request); where an answer of a priced model
names none, the listed price times an estimate of its tokens is
counted instead. `limits.cost_usd` stops the models that are billed
per request (OpenRouter's) when it is reached; the others go on.
Level 3 added: scheduled tasks ([Schedules](#schedules)), generated
pictures and profile pictures from a prompt ([Pictures](#pictures)),
`/deepresearch` and `details.files` ([Deep research](#deep-research-and-files-the-bot-wrote)),
`images` on a bot, `scheduled_by` and `scheduled_title` on a chat, `bot_name` on a share, and
in this answer `images`, `timezone`, `usage.images` and `limits.images`.
`images` says whether the server can make pictures (`enabled`: it has
an image model and the key for it), with which `model`, and how many
it made today (`used`, the same number as `usage.images`) of how many
it may (`limit`, the same as `limits.images`; 0: no cap). A usage line
shows "3 of 20 pictures" from it. The count starts again at
`resets_at`. `timezone` is the IANA name of the zone the clock times of
schedules are meant in.
Level 4 added: temporary chats ([Temporary chats](#temporary-chats)):
`temporary` in this answer, `{"temporary":true}` on `POST …/chats`,
`temporary` and `expires` on a chat, `?chat=` on `POST /api/uploads`,
the stream event `expires`, `message` on a `closed` notice with the
reasons `expired` and `lost`, and the error codes `temporary`,
`temporary_off`, `temporary_limit` and `temporary_ended`, and the
routes `GET` and `DELETE /api/temporary`. `temporary` here says whether
a temporary chat can be made right now. While it is false the answer
also has `temporary_reason`, the sentence a create would be refused
with (403 `temporary_off`), and it is absent otherwise: a client shows
its "New temporary chat" entry disabled, with that sentence, and asks
the server nothing.
Level 5 added: a profile picture from a prompt for a bot that does not
exist yet ([Pictures](#pictures)): `POST /api/avatar/prompt`,
`POST /api/avatar/generate` and `GET /api/avatar/preview/{id}`, so that
the form for a new bot offers what the editor offers. Nothing else
changed: `POST /api/bots` always took every field of a profile.
Level 5 also added, for [Schedules](#schedules): `model` on a schedule,
`finished` and `model` on a run, and the history of a schedule's runs
(`GET …/schedules/{id}/runs`). A server before level 5 ignores a
`model` that is sent and has no history, so a client offers the model
of a task and its past runs only from level 5 on.
Level 5 also added the `role` of a [bot](#bots) and `bot_role` beside
every `bot_name`.
Level 5 also added the named themes of the [settings](#uploads-models-files-skills):
`theme` takes the name of any theme, and `theme_light` and `theme_dark`
say which themes `system` uses. An older server answers 400 to them.
Level 6 added the headless browser and the saved logins
([Browser and vault](#browser-and-vault)): `browser`, `browser_reason`
and `vault` in this answer; `browser`, `browser_submit`,
`browser_domains` and `vault` on a [bot](#bots); the stream events
`browser_confirm` and `browser_confirm_closed`; the routes
`GET …/chats/{chat}/confirmations`, `GET /api/confirmations`, `POST …/confirmations/{id}`,
`GET` and `POST /api/vault`, `PUT` and `DELETE /api/vault/{id}`; and
`details.images` and `details.files` on the results of the `browser`
tool. `browser` says whether the server has a browser; while it is
false, `browser_reason` is the sentence to show beside the disabled
switch. A server before level 6 has none of this and ignores the bot
fields.
Level 7 added, for [Schedules](#schedules): `thinking` on a schedule.
Absent: the bot's thinking level, as its profile names it **when a run
starts**. `"off"` is a level of its own, not that default. A server
before level 7 ignores a `thinking` that is sent, so a client offers
the thinking level of a task only from level 7 on.
`ready` is false until the starter bot exists (a fresh install needs a
few seconds). With no provider `true`, no bot can answer. A limit of 0
means no cap.

## Authentication

The server password authenticates API requests. Device provisioning also requires a pairing code or device credential. (The header and the login
field call it "token", from before it was the only login.) Every
`/api/` route except `POST /api/login` needs one of:

- `X-Assistants-Token: <password>` (native clients; leaves
  `Authorization` free for a reverse proxy's basic auth, if one is put
  in front),
- `Authorization: Bearer <password>`,
- the session cookie set by `POST /api/login {"token":"…"}` (browser;
  HttpOnly, SameSite=Strict, 30 days). `POST /api/logout` clears it.

Without credentials the answer is 401 with `code: auth` (a 401 without
a JSON body is a reverse proxy's). A native client sends no `Origin`
header. A request that changes something,
and every websocket upgrade, is refused with 403 when it carries an
`Origin` header that is not the server's own host.

Errors are `{"error":"text for a person","code":"word"}` with a 4xx or
5xx status. Codes: `auth`, `not_found` (404), `busy` (409: a run is in
flight), `conflict` (409: a memory file changed under an editor),
`bad_request`, `too_large` (413: an upload over 25 MB, or the pictures
of one message over 30 MB together), `spawn_failed` (the agent container
does not answer), `not_image` (415: `inline=image` on a file that is
not a picture), `shares_off` (403), `stopped`, `process_died`,
`failed`, and from picture generation `images_off` (403: the server
makes no pictures), `image_limit` (429: the day's pictures are used
up), `cost_limit` (429: the day's money is spent), `budget` (429: the
day's requests are used up), `refused` (422: the image model made no
picture for this prompt), `upstream` (502: the image service failed;
try again), and from temporary chats `temporary` (409: this is not
done with a temporary chat: share, fork, restore), `temporary_off`
(403: the server makes none right now), `temporary_limit` (429: too
many are open) and `temporary_ended` (404: the id was a temporary chat
that is over). A 403 is not always the password's: `temporary_off`,
`shares_off` and `images_off` share the status with refused
credentials (`auth`), so a client looks at `code` before it asks for
the password again. For all of these the `error` text is a whole sentence that
says when to try again, fit to show as it is. Wrong passwords
are throttled per source: after ten in a row the next guesses are
refused with 401 for a few seconds each, the right one too. The 401 of a
reverse proxy's basic auth has no JSON body and a `WWW-Authenticate`
header: that is how a client tells the two doors apart.

## Direct mode

`device_pairing` and `chat_import` are optional capabilities on level 7.
Missing means unavailable. Only the Android client provisions a key; it
and the terminal client import exchanges. Every client reads imported
conversations as ordinary histories.

### Device provisioning

These routes require HTTPS, the server password in `X-Assistants-Token`
and no Origin. A session cookie alone is insufficient. The ingress must
overwrite `X-Forwarded-Proto` with the actual protocol and its source
address must fall within `ASSISTANTS_DEVICE_PROXY_CIDR` (Helm
`deviceProxyCIDR`) or be one that the name in
`ASSISTANTS_DEVICE_PROXY_HOST` (Helm `deviceProxyHost`) resolves to at
that moment. The name suits an ingress pod, whose address changes with
its restarts: the server looks it up again after ten seconds, and trusts
nobody while the lookup fails. From the same peer the server takes the
client's address out of `X-Real-Ip` when it limits password guesses and
share requests; without it the last entry of `X-Forwarded-For` counts,
which is one and the same for all clients behind a second relay. Leave both empty to reject forwarded
requests for keys. Restrict them to the TLS terminator. All replies use `Cache-Control:
no-store`. Keep credentials and response bodies out of logs.

1. Run `assistantsd pair-device` inside the server container as the
   daemon user. Enter the printed code in Android Settings → Direct mode.
2. `POST /api/devices/pair` with `{"code":"…"}` consumes the single-use
   code within five minutes and returns `{"credential":"…","id":"…"}`.
3. Supply the credential in `X-Assistants-Device` to
   `GET /api/devices/openrouter-key` for `{"key":"…","revision":"…"}`.
   An empty key clears the provisioned copy. The key follows the daemon's
   OPENROUTER_API_KEY at startup. Android refreshes on reconnect and
   periodically while enabled. A manually selected key takes precedence
   and stays on the phone.
4. `DELETE /api/devices/current` with the same headers revokes the
   calling device and returns `{"ok":true}`. Operators can run
   `assistantsd list-devices` and `assistantsd revoke-device ID`.
   An expired code returns 403. A revoked credential returns 403 `device_revoked`.

**A paired phone receives the actual shared key.** Revocation stops
downloads. Rotate the key at OpenRouter to invalidate existing copies.
Direct requests send recent conversation text, persona and selected files
to OpenRouter and bypass the server's usage reporting and daily limits.
The server password, device credentials and provider keys never enter
chat history, the bot home or the runner.

### Completed exchanges

`POST /api/bots/{bot}/chats/import` uses normal API authentication.
Upload files first with `POST /api/uploads`. Submit one completed
exchange per request, in chronological order.

```json
{"id":"<exchange UUID>","chat":"<chat UUID>","base":"<entry id>",
 "prompt":"…","answer":"…","model":"provider/model",
 "sent":"2026-12-22T09:00:00Z","finished":"2026-12-22T09:00:03Z",
 "attachments":["<upload UUID>"]}
```

Omit chat and base to start a new conversation. For continuation,
base is the last visible history entry id. A successful response is
200 `{"chat":"<destination UUID>","revision":"<assistant entry id>"}`.
Retry with the same exchange UUID after a lost response. Use the
returned chat and revision for the next pair. The server stores receipts
across restarts and never runs a prompt during import.

A 409 `busy` is retryable. On 409 `conflict`, fetch the latest messages
and retry with `resolution` set to `merge` or `branch` and `expected` set
to the last entry id just fetched. Merge appends a visible divider and the
independent continuation; it loses nothing, so a client may do it without
asking. Branch copies history through base and returns a new chat.
A changed expected head triggers another conflict. On 404 the chat is
gone: import the exchanges as a new one. A chat without any entry has no
base to continue from either. A client that does not know the last entry
sends any other text as `base`: that is a conflict, and so a merge. Temporary conversations are never cached or
imported. Server tools, browser, memory writes, group chats and schedules
remain unavailable in Direct mode.

## Bots

A bot: `{"id","name","role","persona","model","thinking","web","images","skills":[…],"disabled_tools":[…],"accent":"#rrggbb","created","avatar_version"}`.
`name` is required. `role` (level 5, optional) is what the bot is to
the person, for example `Nutritionist`: one line of at most 40
characters without control characters, trimmed; `""` is no role (400
for anything else). The bot is told its name and its role, and a client
shows both wherever it shows the name: the name first, the role after
it, in one line as `Dr. Lagos · Nutritionist`. Where the server sends
a `bot_name` it sends the `bot_role` beside it (`""` without one). A
server before level 5 ignores `role` and sends none: a client then
does not offer the field.
`model` is `provider/id`. `thinking` is `off|minimal|low|medium|high`.
`web` gives the bot `web_search` and `web_fetch` (and with them
`/deepresearch`). `images` (default false) gives it the
`generate_image` tool; it has an effect only where `/api/info` says
`images.enabled`, so show the switch disabled otherwise. Both are set
with `POST` and `PATCH` like every other field.
Level 6 added four optional fields. As of 0.14.6, a new bot defaults to
`browser: true` when the field is omitted on creation. Send `false` to
opt out. Existing profiles and duplicates retain their setting. The
tool is available only where `/api/info` says `browser`. The
`browser_submit` policy is `ask` (the default), `allow-domains`
or `allow-all`; `browser_domains` is a list of host names for
`allow-domains`; `vault` is the list of ids of the saved logins the bot
may use. See [Browser and vault](#browser-and-vault).

| Route | |
|---|---|
| `GET /api/bots` | `{"bots":[…]}`, oldest first; each with `chats`, `running` (chats answering now), `last_active`, `last_preview`, `last_role`, `last_chat`, `unread`, `unread_chat` |
| `GET /api/bots/{bot}/commands` | `{"commands":[{"name","description","argument_hint","source"}]}`: the slash commands, read from files (no process starts) |
| `POST /api/bots` | create; only `name` is required, and every field `PATCH` takes is taken (a field that is absent gets its default: `web` and `images` false, no skills, the server's default `model`). The picture is not part of it: send it with `PUT …/avatar` once the bot exists, and when that fails say so, the bot stays |
| `GET /api/bots/{bot}` | one bot |
| `PATCH /api/bots/{bot}` | change the fields sent |
| `DELETE /api/bots/{bot}` | move the bot, its chats and memory to the trash; its schedules are deleted |
| `POST /api/bots/{bot}/duplicate` | copy profile and avatar (not chats or memory) |
| `GET /api/bots/{bot}/avatar` | PNG, or the logo SVG for a bot without a picture (`avatar_version` 0: a client may draw the initial on `accent` instead); `ETag` is `avatar_version` |
| `PUT /api/bots/{bot}/avatar` | body: a PNG, JPEG, GIF or WebP up to 8 MB; stored as 256×256 PNG |
| `GET /api/bots/{bot}/avatar/prompt`, `POST …/avatar/generate`, `GET …/avatar/preview/{id}`, `POST …/avatar/use` | a profile picture from a prompt: see [Pictures](#pictures) |
| `GET /api/bots/{bot}/schedules` and the routes under it | see [Schedules](#schedules) |
| `GET /api/bots/{bot}/memory` | `{"files":[{"name":"MEMORY.md","content":"…","version":"…"},{"name":"memory/x.md",…}]}` |
| `PUT /api/bots/{bot}/memory` | `{"name","content","if"}` → `{"ok":true,"version":"…"}`; an empty topic file is deleted. `if` is the `version` the editor loaded (`"new"` for a file it believes does not exist): the bot writes these files too, and when the file has changed since, the answer is 409 `conflict` and nothing is written. Reload, show both texts, save again; `?force` (or no `if`) overwrites. |
| `GET /api/bots/{bot}/search?q=` | `{"hits":[{"chat_id","chat_name","entry_id","role","when","snippet"}]}` |

A profile edit reaches a chat when its pi process next starts: at once
for idle chats, after the run for a chat that is answering. A changed
`events: true` advertises the stream of changes (see "Changes").

`model` applies to new chats; an existing chat keeps its model until it
is switched (`PUT …/model` or `/model`).

## Group chat

`GET /api/info` advertises the room with `group_chat: true`.
`GET /api/group-chat` returns the owner-only room:

- `participants` contains each current bot's `id`, `name`, and `handle`,
  and `muted: true` for one that sits out.
- `messages` contains the last 120 entries, oldest first. Each has
  `id`, `name`, `text`, and `at` (RFC 3339). Bot replies also have a
  `bot_id`.
- `running` is true while the room is producing replies. `error` can
  report partial failures. `off` explains why nobody can answer: the
  room is switched off, or the runner cannot start scratch replies.
- `settings` is how the bots behave (below). A server from before 0.12.0
  sends none; clients then offer no settings.

`POST /api/group-chat` accepts `{"id":"<client UUID>","text":"…"}`
and returns 202 after saving the owner message. Text is limited to 4,000
UTF-8 bytes. Reuse an ID with the same text to retry a message still in
the transcript. A distinct message sent during a turn gets 409.
While the room is open, clients read it again when the server says that
it has changed (`group`, see "Changes"), and poll it slowly as well.

`PATCH /api/group-chat/settings` changes the fields it is given, keeps
the others and answers with all of them; a value out of range is a 400.
The settings are the server's and so the same for all clients. They
count from the next bot on, also in a turn that is running.

| Field | Default | Meaning |
|---|---|---|
| `enabled` | `true` | `false`: a message is refused with 503, no bot answers, and a running turn stops. The transcript stays readable |
| `reply_chance` | `100` | Percent of the messages naming no bot that get an answer. At 0 only a bot that is named speaks |
| `followup_chance` | `50` | Percent at which another bot is asked after a reply that hands over to nobody |
| `max_replies` | `4` | How many bots one message is put to at most, 1 to 8 |
| `handoffs` | `true` | A bot's `@handle` gives that bot the next turn |
| `reply_length` | `"brief"` | `brief`, `normal` or `detailed` |
| `muted` | `[]` | The ids of the bots that sit out |

A matching `@handle` takes the next turn. Otherwise, as far as the
probabilities allow, a random eligible bot can answer or pass; after a
pass another one is asked. Each bot is asked once per message at most.
A turn ends after two minutes, or 30 seconds for each of `max_replies`
if that is longer. Each reply uses the bot's model and
persona with recent group text. The scratch reply process has no tools
or private memory context. The shared transcript is stored separately
from ordinary chats. Restarting during a turn keeps saved messages and
leaves unfinished replies interrupted.

## Chats

A chat is a pi session. Info: `{"id","name","created","modified","preview","last_preview","last_role","messages","model","thinking","unread","last_answer","forked_from","scheduled_by","scheduled_title","temporary","expires"}`;
in lists also `running` and `run_started`. `last_answer` is the time of
the newest assistant message (absent: none yet); `unread` is true when
that is later than what was marked read (see below). `forked_from` is
the id of the chat this one was branched from (absent otherwise; that
chat may be gone). `scheduled_by` is the id of the schedule whose run
made this chat (absent otherwise; that schedule may be gone): label
such a chat as scheduled. `scheduled_title` is the title that schedule
had when the run started; it is kept with the chat, so it is still
there after the schedule was renamed or deleted (absent when the
schedule had no title, and for chats made by a server before 0.4.1). `thinking` is the level
chosen last in this chat with `/thinking` (absent: the bot's own).
`temporary` is true for a temporary chat and absent otherwise;
`expires` (only with it) is when that chat ends unless something is
said in it before (see [Temporary chats](#temporary-chats)).

A chat appears in the list with its first message. Clients keep "new
chat" as a draft of their own and create the chat when the user sends.

| Route | |
|---|---|
| `GET /api/bots/{bot}/chats` | `{"chats":[…]}`, newest first |
| `POST /api/bots/{bot}/chats` | create an empty chat, returns its info (201). The body is optional; `{"temporary":true}` makes a [temporary chat](#temporary-chats) |
| `GET /api/bots/{bot}/chats/{chat}` | info; 404 `not_found` for a chat that is unknown or in the trash (so a `forked_from` can be checked before it is offered as a link) |
| `PATCH /api/bots/{bot}/chats/{chat}` | `{"name"}` |
| `DELETE /api/bots/{bot}/chats/{chat}` | move to the trash. A temporary chat is ended and removed instead: there is no trash for it |
| `POST /api/bots/{bot}/chats/{chat}/restore` | take it back out (undo). 409 `temporary` for a temporary chat that lives, 404 for one that has ended |
| `GET /api/bots/{bot}/chats/{chat}/messages` | info plus `"entries"` |
| `POST /api/bots/{bot}/chats/{chat}/messages/delete` | Since 0.14.4. Send `{"entries":["id"]}` with 1–1024 distinct saved entry IDs after confirmation. Returns `{"ok":true}`. An idle saved chat is required. A stale selection or busy chat returns 409. User and assistant messages and associated tool results become inert markers so later replies keep their parents. Existing summaries, branches, public snapshots, files and conflict archives are independent. |
| `PUT /api/bots/{bot}/chats/{chat}/model` | `{"model":"provider/id"}`; 409 while answering, 400 for a model not written that way |
| `PUT /api/bots/{bot}/chats/{chat}/thinking` | `{"thinking":"off|minimal|low|medium|high"}`: how much the model reasons in this chat from the next message on (the bot's profile keeps its own level, which new chats start with); 409 while answering, 400 for another word |
| `POST /api/bots/{bot}/chats/{chat}/fork` | `{"entry":"<id of a user message>"}` → 201 `{"chat":{…info},"text","attachments":[{"id","name","kind"}]}`: a new chat with the history before that message, and the message itself to put into the composer. 409 `busy` while the chat answers, 404 `not_found` for an unknown entry, 400 for one that is not a user message |
| `GET /api/bots/{bot}/chats/{chat}/tree` | `{"chats":[{"id","parent","depth","name","question","at","messages","modified","running","unread","gone"}]}`: the tree of branches the chat belongs to (`branch_tree` in `/api/info`), see "The tree" below. 409 `temporary` for a temporary chat |
| `POST /api/bots/{bot}/chats/{chat}/read` | `{"until":"<RFC 3339 time>"}`: everything up to then is read (`until` absent: now). Answers the chat info |
| `GET /api/bots/{bot}/chats/{chat}/export` | Downloads the transcript as Markdown (`format=md`, the default) or standalone HTML (`format=html`). HTML displays escaped message text and contains no scripts or external resources. `&tools=1` includes tool calls and results. Photos appear as `[photo: name]` and other attachments as `[file: name]`. Thinking is omitted. The response has `Content-Disposition: attachment` with a filename ending in `.md` or `.html`. An unsupported format returns 400. |
| `GET /api/unread` | `{"chats":[{"bot","bot_name","bot_role","chat","name","last_answer","last_preview"}]}`: the unread chats of all bots, newest first, for a client that checks in the background |
| `GET /api/bots/{bot}/chats/{chat}/commands` | the commands as the chat's pi reports them (starts it); use the bot's list for autocomplete |

**Branching.** Editing an earlier message never rewrites a chat: the
client puts the message into its composer, and when it is sent asks for a
fork at the original, gets a new chat (named after
the old one with " (branch)"; a branch of a branch counts up:
"Boats (branch 2)", "Boats (branch 3)") and the old text and files, opens it
and sends the changed message there. Asking for the fork only then is the
client's part: a change of mind leaves no chat behind, and a fork that is
refused (409 `busy` while the chat answers) leaves the edit in the
composer. The files of the message go along by the ids the history has.
The old chat stays as it was. Entry ids are in the history only, not in events: a client
that watched the message arrive loads `…/messages` first, best when the
editing begins: another client may write in the chat meanwhile. To ask an
older question again unchanged, fork at it and send the returned text.
Forking at the first message of a chat answers a chat that does not
exist yet as a file: it appears in the list with its first message,
like any new chat. It gets its name and the old chat's model with that
message. Nothing is copied for it, so the server itself remembers where
it came from, and `forked_from` names that chat like any other branch's
(a server without `branch_tree` leaves it out there). Until then
it is a draft exactly like the answer of `POST …/chats`: its stream
opens (with an empty history) and `…/messages` answers, no 404.
The `text` of a message that was sent as a prompt template
(`/nutrition an apple`) is that command again, as the history shows it
(see [Prompt templates in the history](#prompt-templates-in-the-history)):
"edit and branch" gives the person what they typed. A branch starts as
read.

**The tree.** `GET …/tree` answers all chats that belong together by
branching: the one asked about, what it was branched from, up to the
first, and everything branched off any of them. They come in the order
to draw them: every chat right before its branches, siblings by the
message they leave at (then by age),
with `depth` from 0 and the `parent` it left (empty for the first). The
names of branches are alike, and so is what was said before the branch;
`question` is therefore the message with which the chat goes its own way
(cut short), and `at` which of the user's messages that is, from 1 (0
and an empty `question`: nothing was said in the branch yet). `gone` is
true for a chat that was deleted while it still has branches: it holds
them together, has no name and cannot be opened. A chat without branches
is a tree of one. The tree is asked for when it is shown, not kept.

**Unread.** The server keeps one read mark per chat (there is one
person). A client that shows a chat's newest answer calls `…/read`;
chats that existed when the server first ran this level start as read.
`POST …/read` with `{}` or with no body at all is "up to now".
A mark only moves forward: an `until` earlier than the mark changes
nothing, and one in the future counts as now. Deleting a chat drops
its mark; a restored chat comes back as read. A chat that has no
answer yet is never unread.
`GET /api/bots` carries `"unread"` per bot, the number of its unread
chats, and `"unread_chat"`, the id of the most recently active of them
(absent: none, or a server before this field). Opening a bot leads to
`unread_chat` when there is one, however old it is; with a count and no
id, to `last_chat`. Only without unread chats does the clients' rule of
six hours apply: `last_chat` if it was active since, else a new chat.

### Temporary chats

A temporary chat is a chat that is not kept: "Temporary chat" in a
client, with the line **"Not saved on this server. Still sent to the
model provider."** shown for as long as it is open. It is a chat of a
bot like any other while it lives: the same stream, prompts, history,
model and thinking switches, slash commands, attachments, stop. The
differences are all in this section.

**Making one.** `POST /api/bots/{bot}/chats` with `{"temporary":true}`
answers 201 with the chat's info, `"temporary":true` and `"expires"`.
Unlike an ordinary new chat, which a client keeps as a draft of its own
until the first message, a temporary chat is made on the server when
the person chooses "New temporary chat": its id is needed for the
uploads, and its time runs from then. The create is refused with

- 403 `temporary_off` when the server makes none: it has no memory-only
  scratch space, it is still starting, or it is recording model
  requests for debugging (`ASSISTANTS_DEBUG_REQUESTS`), which would
  write the conversation to a disk. The `error` says which, in a
  sentence fit to show. `/api/info` has `"temporary":false` and the
  same sentence as `temporary_reason` then. The status is the one of
  refused credentials: tell them apart by `code`;
- 429 `temporary_limit` when 5 (the server's setting) are open already:
  "There are already 5 temporary chats. Close one of them first." The
  limit is global: it counts the open temporary chats of all bots
  together, on all devices, not per bot. A client offers "End the other
  temporary chats" with this answer (see the list below).

**Its name.** A temporary chat is called "Temporary chat" until it is
renamed with `PATCH`. It is not titled after its first message as
other chats are: the name is shown where the conversation is not (the
list below, an app bar, a window title), and a title made from what
was said would carry the conversation there.

**Which kind it is.** A client says of every open chat whether it is
saved or temporary, not of the temporary ones alone, and has the way to
the other kind in the same place: "Temporary" goes to the bot's open
temporary chat (the newest of `GET /api/temporary`) or makes one, and
"Saved" goes back to the saved chat that was open before, or to a new
one. Going there and back ends nothing, and the client says so. In its
list of chats the open temporary ones stand apart from the saved ones,
with a mark. In the terminal these are `/temp` and `/saved`.

**The open ones.** A temporary chat is reached by its id only, and a
client keeps that id in memory; a tab that crashed or an app that was
killed has lost it, while the chat lives on until its time is up and
counts against the limit. Two routes, the owner's like every route,
are the way back:

| Route | |
|---|---|
| `GET /api/temporary` | `{"chats":[{"bot","bot_name","bot_role","id","name","created","expires","running"}],"limit":5}`: the open temporary chats of all bots, oldest first, and how many may be open at once. Nothing of what was said is in it: no preview, no count of messages, and the `name` is "Temporary chat" unless the person renamed it. `running` is true while the bot answers in it. On a server that makes none: no chats, `limit` 0 |
| `DELETE /api/temporary` | end all of them, each as its own `DELETE` would (open streams get `closed` with `deleted`) → `{"ok":true,"ended":2}`, the number that were open |

Looking at the list moves no chat's end. A chat from the list is
opened like any chat by `bot` and `id`: the server serves its history
for as long as it lives. A client shows the list when a create answers
429 (by bot and `expires`, with "End" per row, "Open" and "End all")
and offers a quiet way to it whenever a chat is in it (a menu entry,
"2 temporary chats open"). This list is the one exception to "keep the
id in memory and nowhere else": it is asked for anew each time and
never stored.

**What it is not in.** `GET …/chats` never lists it, with or without
messages. It is not found by `GET …/search`, never `unread` (its
`unread` is always false, and `POST …/read` on it answers the info and
keeps no mark), not in `GET /api/unread`, and it does not count in the
bot's `chats`, `running` and `unread` or change its `last_preview`,
`last_role`, `last_chat` and `last_active`. A client reaches it by the
id it was given, or by the list of the open ones above, and by nothing
else: it keeps that id itself (in memory; do not write a temporary
chat into a local list of recent chats, an offline cache or a
notification).

**What works.** `GET …/chats/{chat}` and `…/messages` (the info has
`temporary` and `expires`), the stream (its opening's `chat` has both
as well, and a reload or a second device gets the whole history as for
any chat), `PATCH` (rename), `PUT …/model`, `PUT …/thinking`,
`GET …/commands`, and `GET …/export`. The user can download the transcript
as Markdown or HTML while the temporary chat is open.

**What is refused**, each with 409 `temporary` and a sentence:
`POST /api/shares` for it ("A temporary chat cannot be shared: a share
is a copy that is kept. Export it as Markdown to keep it yourself."),
`POST …/fork` ("A temporary chat cannot be branched: a branch would be
a chat that is kept.") and `POST …/restore`. Do not offer share, "edit
and branch" or "ask again" in a temporary chat. A scheduled task never
runs in one.

**Attachments.** A file for a temporary chat is uploaded with
`POST /api/uploads?chat=<chat id>`. It is stored with the chat and
removed with it; `GET /api/uploads/{id}` serves it while the chat
lives, with `Cache-Control: no-store` (do not keep it in a cache on
disk either), and answers 404 afterwards. The parameter is for
temporary chats only and strict: with an id that is not a live
temporary chat the upload is refused with 404 ("This temporary chat
has ended."; `temporary_ended` for an id the server remembers as one,
`not_found` otherwise), never stored elsewhere; an upload for an
ordinary chat is sent without it, as before. A prompt in a temporary
chat takes only attachments uploaded for that chat (others: an `error`
notice, "attachment … is not a file of this temporary chat: upload it
with ?chat=…"), and an ordinary chat does not find a temporary chat's
upload. The uploads of one temporary chat may be 25 MB together; more
is 413 `too_large` ("this temporary chat has no room for another file
(25 MB together)").

**Memory.** The bot reads its memory in a temporary chat and cannot
write it there with its file tools: a `write` or `edit` on `MEMORY.md`
or `memory/…` is a failed tool call whose text says so, and the bot is
told at the start that the chat is temporary. Asked to remember
something, it answers that it cannot in a temporary chat. The Bash
tool and Pi shell commands are disabled in temporary chats. The
working directory is the chat's scratch workspace. Its file tools
write there, and pictures are generated there. The result gives
`details.files` or `details.images` with a path of the form
`temporary/<chat>/<file>`. The existing file route serves those files
with `Cache-Control: no-store` while the chat is live, then returns 404.

**How it ends.** Three ways, and after each of them nothing of the
chat is left on the server:

- `DELETE …/chats/{chat}`: at once. No trash, no undo. The same
  happens to all of them with `DELETE /api/temporary`, and to a bot's
  when the bot is deleted (`DELETE /api/bots/{bot}`): closed with
  `deleted`, the scratch removed, out of the list of the open ones.
- Nothing was said in it for the server's time to live (60 minutes
  unless set otherwise). `expires` is that moment. It moves when a
  message is sent, when an answer is complete, when a file is uploaded
  for the chat and when its name, model or thinking level is changed;
  it does not move because a client looks at the chat or keeps its
  stream open. While the bot is answering the chat does not end.
  Whenever the moment moves, the stream says so with the event
  `{"type":"expires","expires":"2026-12-19T11:42:07Z"}`.
- The server stops or restarts: every temporary chat is gone with it.

A client that has the stream open gets `{"type":"closed","reason":"…",
"message":"…"}`: `deleted` ("This temporary chat has ended."),
`expired` ("This temporary chat has ended: nothing was said in it for
60 minutes.") or `lost` ("This temporary chat has ended: its scratch
space was lost.", after the agent container was restarted). Show the
`message`, keep what is on the screen readable if the client wishes,
and take the composer away; do not reconnect. From then on every route
of the chat answers 404 with the code `temporary_ended` and the `error`
"This temporary chat has ended." for as long as the server remembers
that the id was one (the last 64 that ended, until it restarts), and
404 `not_found` with the usual "Not found. It may have been deleted."
afterwards, as for any id it does not know. The stream's upgrade is
refused in the same way: the failed upgrade is an ordinary HTTP answer
with status 404 whose body is that JSON, `{"error":"This temporary
chat has ended.","code":"temporary_ended"}`, so a client that can read
the body of a refused upgrade has the sentence, and one that cannot (a
browser's `WebSocket`) asks `GET …/chats/{chat}` for it. On
`temporary_ended` a client shows the ended state, not "this chat no
longer exists", also when it comes back to the id after a reload; for
a chat it knows to be temporary it treats any 404 with a `code` as the
end as well. A prompt that was on its way gets an `error` notice with that
sentence and the code `temporary_ended`.

**`/clear` and `/new`.** `/clear` in a temporary chat is the client's,
as in any chat: `DELETE` the chat, then make a new temporary chat
(`POST` with `{"temporary":true}`) and open it. There is nothing to
restore, so no undo is offered. `/new` leaves the temporary chat open
and starts an ordinary draft.

**What the name promises**, for the line a client shows: the
conversation is not written to the server's disks, is in no list, and
is removed when the chat ends. It is still sent to the model provider
with every message, as in any chat, and to the web search when the bot
searches. It is not hidden from the bot's own tools while it lives.

An entry: `{"id","type","timestamp","message"}`. `type` is `message`
(the `message` is a pi message: role `user`, `assistant`, `toolResult`,
`bashExecution`, …), `custom_message`, or `compaction` (with `summary`).
System messages are left out. Message shapes are pi's (see pi's
`docs/message-types.md`), with two changes, in history and in events
alike:

An assistant message says who wrote it: `"provider":"ollama-cloud"` and
`"model":"gemma4:31b-cloud"`, pi's own fields, passed through unchanged
in history and in events. `provider/model` is the id of that model in
`GET /api/models`, where its `name` is; clients label each answer with
it, so a chat whose model was switched shows which model said what. (A
model that is no longer configured has no entry there: show the bare
`model` then.)

The server adds `"stats"` to an assistant message, the figures of that
one request to the model (an answer with tool calls is several
messages, each with its own):

```json
{"ttft_ms":820,"duration_ms":3650,"input_tokens":1528,"output_tokens":118,
 "tokens_per_second":41.7,"prefill_tokens_per_second":1863.4,"context_tokens":1646}
```

| Field | |
|---|---|
| `ttft_ms` | from the request's start to the first token (text, thinking or tool call). The start is the last event before the answer: the run or turn began, the user's message or a tool's result was complete |
| `duration_ms` | from the request's start to the end of the message |
| `input_tokens` | the whole prompt: pi's `usage.input + cacheRead + cacheWrite` |
| `output_tokens` | pi's `usage.output` |
| `tokens_per_second` | `output_tokens` over `duration_ms - ttft_ms`. Without `ttft_ms` it is over the whole `duration_ms`, the prompt's reading included, and so lower. Absent when less than 250 ms lie between the first token and the end: the provider then handed the answer over in one burst, and the time says nothing about the model |
| `prefill_tokens_per_second` | the prompt tokens the model had to read, `usage.input + cacheWrite` (what came from the provider's cache is not counted), over `ttft_ms` |
| `context_tokens` | `input_tokens + output_tokens`: the size of the context after this message. The newest one is the chat's context size; show it against the model's `context_window` |

A field that cannot be computed is absent, never 0: no usage from the
provider, no first token, a prompt served from the cache alone. A
message that ended in an error (`stopReason: "error"`) has no `stats`.
What the figures are worth:

- The server measures them as pi's events arrive, so `ttft_ms` holds
  the network and the provider's queue as well as the model reading the
  prompt. `prefill_tokens_per_second` is therefore a lower bound.
- In the **history** the times come from the session file: `duration_ms`
  is pi's own `durationMs`, and there is no `ttft_ms` and no
  `prefill_tokens_per_second` (pi stores no time of the first token, and
  the server keeps none). A client that watched an answer arrive shows
  more than one that loads it later.
- After a compaction the context is smaller by an amount nobody
  reports: the size is unknown until the next answer.
- The simulated models are paced on purpose; their figures are those
  of the simulated machine, not of the provider behind it.

- Image blocks carry no data: `{"type":"image","mimeType":"…","omitted":true}`.
  Nothing else of a tool's result is changed: its `details` pass
  through as the tool gave them, in the history (the `toolResult`
  message) and in events (`tool_execution_end`'s `result.details`)
  alike. Two fields of `details` are a contract with the clients:
  `images`, `[{"path","name"}]`, the pictures a tool left in the home
  (see [Pictures](#pictures)), and `files`, `[{"path","name"}]`, the
  files a tool wrote there (see
  [Deep research](#deep-research-and-files-the-bot-wrote)).
- A user message has its files as `"attachments":[{"id","name","kind"}]`
  (`kind`: `image`, `document`, `file`) and no image blocks. Load one
  with `GET /api/uploads/{id}`.

## Stream

`GET /api/bots/{bot}/chats/{chat}/stream?since=<seq>&epoch=<epoch>`
upgrades to a websocket. The server sends, in order:

1. **The opening.** Either

   ```json
   {"type":"history","chat":{info},"entries":[…],"model":"provider/id",
    "running":false,"seq":0,"epoch":"3f9a1c2e","client_ids":true}
   ```

   or, when `since` is of this `epoch` and still covered by the run in
   flight, `{"type":"resumed","running":true,"seq":N,"epoch":"…","run_started":"…","model":"…"}`,
   and the client keeps what it has (the chat's name included). With `running: true`, `entries` end
   where the run in flight began and `run_started` says when that was.
   `seq` counts within an `epoch`; a new epoch (the server restarted)
   always gets `history`. The opening's `seq` is the newest event there
   is, not where the client stands: the events that follow in step 2
   have numbers up to and including it, and none of them may be
   skipped. For `since`, keep the `seq` of the last *event* received, or
   the opening's when no event followed it (`running: false`).

   A run too long for the replay is still complete: `entries` then
   holds its first messages too, and the events begin after them.

   With `client_ids: true` a user message in `entries` has the
   `client_id` its sender gave it, as its events have (absent for one
   sent without an id, or longer than 14 days ago; `…/messages` has it
   as well). So a client knows what became of its own messages: one that
   is in `entries` has arrived; any other has not been read by the
   assistant, also when it was acked before the connection was lost.
   Show it as on its way and send it again under the same id.
   Temporary chats and older servers do not say `client_ids`: there only
   a prompt without an ack is sent again.

   After a `history`, and after a `resumed` with `running: false`, close
   the extension dialogs on screen: those that still wait come again as
   events. Send a Stop that could not be sent before only if the run is
   the same one (a `resumed`, or the same `run_started`): another device
   may have started the next.
2. **Events**, each `{"seq":N,"event":{…}}`: first those of the run in
   flight the client has not seen, then live ones. `event` is a pi event
   (pi's `docs/json.md`): `agent_start`, `message_start`,
   `message_update` (`assistantMessageEvent` with `text_delta`,
   `thinking_delta`, `toolcall_*`), `message_end`,
   `tool_execution_start|update|end`, `queue_update`,
   `compaction_start|end`, `auto_retry_start|end`,
   `session_info_changed`, `extension_ui_request`, and `agent_settled`,
   which ends a run. `agent_end` and `turn_end` arrive without their
   message lists. Notes on these:

   - `message_start` and `message_end` of an **assistant** message
     carry `"provider"` and `"model"`, as in the history (see Chats);
     its `message_end` also carries the `"stats"` described there, with
     the measured `ttft_ms`.

   - `message_update` carries the delta only, never the whole message
     so far; `message_end` carries the whole message.
   - `message_start` and `message_end` of a **user** message carry
     `"client_id"` when its sender gave one. Match a pending bubble by
     it, not by text: attachments are moved out of the text into
     `attachments`, and a prompt template comes back as the command
     only as far as the server can recognise it (below).
   - Show the work while it is done. A run may use tools for minutes
     before its first word of text: list its tool calls as they start,
     and fold them once the run has ended. `toolcall_start` names the
     tool (`toolName`) of the call the model begins to write and
     `toolcall_delta` brings its arguments: with a long one (the
     `write` of a report) nothing else comes for a minute or more, so
     say how much there is ("Writing… 4200 characters").
   - `queue_update` is `{"steering":["text",…],"followUp":["text",…]}`:
     the messages still waiting.
   - `extension_ui_request` is `{"id","method",…}`. Dialogs (`select`
     with `title` and `options`: strings; `confirm` with `title` and
     `message`; `input` with `title` and `placeholder`; `editor` with
     `title` and `prefill`) wait for a `dialog` answer. The others do
     not: `notify` (`message`, `notifyType`: `info`, `warning` or
     `error`), `setStatus` (below), `setTitle`, `setWidget`.

   The server adds events of its own:

   | Event | |
   |---|---|
   | `{"type":"starting"}` | the assistant's process is being started (a few seconds) |
   | `{"type":"model_changed","model":"provider/id"}` | after `/model` or `PUT …/model` |
   | `{"type":"thinking_changed","thinking":"high"}` | after `/thinking`, `/effort` or `PUT …/thinking`; show it as a quiet note |
   | `{"type":"user_shell","client_id":"…","message":{"role":"bashExecution","command":"ls","output":"…","exitCode":0}}` | a command of the user has ended (`POST …/shell`); `message` is what the history will hold. The client that sent this `client_id` shows the result already. No run follows, so a `starting` before it is over. A command that was cut off has `cancelled: true` and no output |
   | `{"type":"queue_cleared","steering":[…],"followUp":[…]}` | stop removed these queued messages; their author puts them back in the composer |
   | `{"type":"dialog_closed","id":"…"}` | this dialog is over: a client answered it, or it was cancelled |
   | `{"type":"run_chat","chat":"<chat id>"}` | in the chat of a missed-run question only: the run that was approved here has begun, and works in that chat. Open it, so that the work can be seen. It is said once and not replayed: a client that comes later finds the run in the lists |
   | `{"type":"expires","expires":"<RFC 3339 time>"}` | in a temporary chat only: the moment it ends has moved (a message, an answer, an upload, a switch); replace what the opening's `chat.expires` said |
   | `{"type":"error","code":"process_died","fatal":true,"message":"…","detail":"…"}` | the assistant's process died; the chat works again with the next prompt, the answer in flight is lost, and so are the messages that were queued: offer to send them again (the same `client_id` runs) |

3. **Notices** for this client only, without `seq`. An ack and the
   first events of the run it started may arrive in either order:

   | Notice | |
   |---|---|
   | `{"type":"ack","client_id":"…","disposition":"started"}` | the prompt was taken: `started` (a run began), `queued` (behind the run in flight), `handled` (an extension command took it: no run follows), `builtin` (the server ran it: no run follows) |
   | `{"type":"error","client_id":"…","code":"…","message":"…"}` | a command of this client failed |
   | `{"type":"ping"}` | every 25 s; a client that hears nothing for a minute reconnects |
   | `{"type":"pong"}` | answer to a client's `ping` |
   | `{"type":"closed","reason":"lagging"}` | the client fell too far behind: reconnect with `since` |
   | `{"type":"closed","reason":"deleted"}` | the chat was deleted |
   | `{"type":"closed","reason":"expired","message":"This temporary chat has ended: …"}` | a temporary chat ended: `expired` (nothing was said for its time to live), `lost` (its scratch space is gone), or `deleted`, which then has a `message` too. Show the `message`; the chat answers 404 from now on |

Remember the last `seq` and the `epoch` and pass both to reconnect.

**A chat is gone only when the server says so**: a 404 whose body is the
server's JSON with a `code`. While the server restarts, a reverse proxy
in front of it may answer 404 on its own, as text or as a page. That
says nothing about the chat: keep it on the screen, keep what is stored
of its history, and go on reconnecting. A stream that is closed before
its opening came is to be tried again too: the server does that when it
cannot read the history at the moment, instead of sending an empty one.

The client sends:

| Message | |
|---|---|
| `{"type":"prompt","client_id":"uuid","text":"…","attachments":["id",…],"follow_up":false}` | A message. While a run is in flight it is queued and steers the run (delivered after the current tool calls), or waits for the run's end with `follow_up: true`. The same `client_id` sent again to the same chat (after a lost connection, or hours later by a client that queued it while the server was away) is acked again, not run again: the server remembers delivered ids per chat for 14 days, across restarts. The id is not looked up across chats: the same id in another chat is a new prompt. An `error` with the `client_id` means the prompt was not taken and may be sent again. With `code: stopped` it was cancelled by a Stop, whoever pressed it, possibly after it had been queued: put the text back into the composer (sent again, it needs a new id). A prompt that was taken and never read, because the assistant's process or the server ended, is forgotten: its id runs when it is sent again. |
| `{"type":"local_result","id":"…","value":"…"}` | Terminal reply to its own outstanding laptop call (64 KiB maximum). |
| `{"type":"local_off"}` | End this connection's active laptop grant. |
| `{"type":"abort"}` | Stop: the run ends and the queue is cleared. A prompt of this chat that is still on its way is cancelled (`code: stopped`). |
| `{"type":"dialog","id":"…","value":"…"}` | answer an `extension_ui_request` of method `select`, `input` or `editor`; `"confirmed":bool` for `confirm`; `"cancelled":true` to dismiss |
| `{"type":"ping"}` | |

The stream opening advertises `local_tools: true` for terminal workspace
support. A terminal with local permission can send `local: true` on an
idle regular chat's prompt with a unique client ID. The grant belongs to
this prompt and WebSocket. The server sends only that connection
`{"type":"local_call","client_id":"…","id":"…","tool":"local_read","args":{"path":"notes"}}`.
These are private requests outside the sequence and replay log. Each
reply ID is single use. Up to 32 requests per run, 30 seconds per reply.
The approved folder path stays local. The five tools are `local_list`,
`local_search`, `local_read`, `local_write`, and `local_edit`. Results can
appear in normal tool history. Disconnect, abort, settlement or
`local_off` ends routing. Other prompts cannot steer a laptop run.
Web and Android display the tool events without participating.

`POST /api/bots/{bot}/chats/{chat}/shell` takes
`{"command":"ls","client_id":"…"}` (the id is optional) for a user's interactive server shell shortcut. Requires an idle regular
chat with Bash enabled. Runs via Pi in the bot's runner with a 90-second
timeout and returns Pi's `output`, `exitCode`, `truncated` and `cancelled`.
Pi records the command as a bash execution excluded from model context.
The clients of the chat get it as the event `user_shell`.
Clients must never automatically retry it. Laptop shell commands have no
server endpoint.

Several clients may use a chat at the same time. Their prompts reach the
assistant in the order in which the server received them; one that comes
during a `/compact` waits for its end. `/compact`, a model and a thinking
level are refused (`busy`) or put in order by the server, so that the
last `model_changed` and `thinking_changed` are what is in effect. All
clients should show the state from the events, not from what they sent.

Dialogs are cancelled when the last client disconnects; a dialog that
is no longer open answers with an error notice (without `client_id`:
a dialog answer has none).

Slash commands are prompts. `/compact`, `/model provider/id`,
`/thinking level` (also spelled `/effort`) and `/name title` are run by
the server (`builtin`); `/new` is the client's
(a new draft), and so is `/clear` (delete the current chat, which moves
it to the trash, then a new draft; offer `restore` as undo; in a
temporary chat: delete it, then a new temporary chat, no undo). `/tasks`
(also typed `/scheduled` or `/cron`) is the client's too and is not in
the server's command list: it opens the overview of the scheduled
tasks of the chat's bot, `/tasks all` that of all bots; a client adds
`/tasks` to its completion where the server has schedules (level 3),
and never sends it. Everything else in the command list is a prompt template
(`/remember`, `/memory`, `/bots`, `/nutrition`, `/research`,
`/deepresearch`), a skill
(`/skill:name`) or an extension command (`/macsim`).

A status line comes as `extension_ui_request` with `method: "setStatus"`,
`statusKey` and `statusText` (empty: cleared). The simulated models
report their pacing there (key `mac-studio-sim`), for example
`prefill ~24s`. The bots' own tools report under the key `assistants`:
`Making a picture…` while `generate_image` runs, and the progress of a
deep research run (`Searching source 3 of 25: heat pump cost`,
`Reading source 7 of 25: example.org`).

A status is **cleared** by the same event without a text: `statusText`
is absent (treat an empty string the same). The key `assistants` is
cleared when the tool call that set it ends (`web_search`, `web_fetch`
and `generate_image` clear it before their `tool_execution_end`,
whether they succeeded or failed), and once more when a deep research
run ends: it never stands while the model writes. The key
`mac-studio-sim` is set and cleared by the simulated model as it
goes. The server passes these events on and adds none of its own: a
client that joins a run gets them with the run's other events, in
order, and ends with the status that stands. A status whose process
died is never cleared by an event, so drop every status at the end of
a run (`agent_settled`, a fatal `error`) as well, and show a status
where the "is answering" state is shown.

### Prompt templates in the history

pi expands a prompt template before the text enters the chat, so the
session holds the template's text with the arguments in it. The server
gives such a user message back as it was typed, `/deepresearch why is
the sky blue` or `/nutrition`: in the history (`GET …/chats/{chat}`),
in the stream (`message_start` and `message_end` of the user message),
in `text` of `…/fork`, in the export and in shares, so that all of
them agree with what a client showed while it was sent. The shape of
a message does not change, only its text; attachments sent with the
command are in `attachments` as always.

A message is recognised when its text is exactly a template's body
with the arguments in the placeholders' place (`$@`, `$ARGUMENTS`,
`$1`…; the templates are the ones `GET /api/prompts` lists, read as
they are now). Three limits follow. A template that was edited or
deleted since the message was sent no longer matches: that message
keeps its expanded text. The arguments come back as pi joined them:
single spaces where the person typed several or a line break, and
without the quotes around a quoted argument. And a template with a
default or a slice (`${1:-x}`, `${@:2}`) or with next to no text of
its own is never recognised.

## Changes

`GET /api/events` (server 0.12.0, `events: true` in `/api/info`) is one
websocket per client that says what to load again. It has the
credentials and the origin rule of a chat's stream, carries no content,
and the client sends nothing.

| Message | |
|---|---|
| `{"type":"listening"}` | first; no change is missed from now on, so load once everything that is on the screen |
| `{"type":"changed","changes":[{"what":"chats","bot":"…"},{"what":"group"}]}` | see below; at most about three a second, the same change once |
| `{"type":"ping"}` | every 25 s; a client that hears nothing for a minute reconnects |

| `what` | Load again |
|---|---|
| `chats` | the chats of `bot`, and the list of bots, which shows its newest one: a run began or ended, a chat was made, named, imported, read, deleted or restored, or something else of the bot was changed |
| `bots` | the list of bots: one was made, changed or deleted |
| `group` | the group chat: a message, a turn's start or end, a setting |

Ignore a `what` you do not know. There is no resuming: after a lost
connection the next `listening` has everything loaded. Keep a slow poll
for a server without this stream and for the time without a connection.

## Schedules

A schedule sends a bot a prompt at set times. Every run starts a **new
chat** of that bot, named after the schedule's `title` (or the start of
its prompt) and the time of the run, "Morning news · 19 Dec 07:30". The
chat is an ordinary chat: it appears in the lists with its first
message, becomes unread with its answer (`unread`, `GET /api/unread`,
the bot's `unread` count), and carries `scheduled_by`, the schedule's
id. That is how results reach the person; there is no other
notification. Only these routes make or change a schedule: a bot has no
tool for it.

```json
{"id":"9f2c41d07a6be385","bot":"<bot id>","bot_name":"News",
 "title":"Morning news","prompt":"What happened overnight? Five headlines.",
 "rule":{"kind":"daily","time":"07:30"},
 "summary":"Daily at 07:30",
 "model":"ollama-cloud/kimi-k3:cloud",
 "thinking":"low",
 "enabled":true,"keep":30,"created":"2026-12-19T06:12:00Z",
 "next_run":"2026-12-20T07:30:00+02:00",
 "last_run":{"at":"2026-12-19T05:30:02Z","finished":"2026-12-19T05:30:41Z","status":"ok",
             "model":"ollama-cloud/kimi-k3:cloud","chat":"<chat id>"},
 "failures":0,"running":false}
```

| Field | |
|---|---|
| `title` | optional, up to 80 characters; names the chats of the runs |
| `prompt` | what the bot is asked each time, up to 8000 characters. It is sent like a typed message, so it may be a slash command of the bot (`/deepresearch …`, `/nutrition …`) |
| `rule` | when it runs, see below. Always a JSON object, in requests and answers: a client that lets the person type "daily 07:30" makes the object itself, and a string is a 400 |
| `model` | level 5. The model the chats of the runs use, an `id` of `GET /api/models`. Absent: the bot's model, as its profile names it **when a run starts** (not a copy from the day the task was made: give the bot another model and its tasks follow). A picker's first entry is that default, worded with the bot's present model ("Bot's default (currently Kimi K3)"); a list shows the model only when one is set |
| `thinking` | level 7. The thinking level the chats of the runs use: `off`, `minimal`, `low`, `medium` or `high`. Absent: the bot's level, as its profile names it **when a run starts** (not a copy from the day the task was made: give the bot another level and its tasks follow). `"off"` is a level of its own, not that default. A picker's first entry is that default, worded with the bot's present level ("Bot's default (currently high)"); a list shows the level only when one is set |
| `summary` | the rule in words, made by the server, for a list: "Daily at 07:30", "Weekdays at 08:00", "Mon, Fri at 18:05", "Every 6 hours", "Once on 24 Dec 2026 at 18:00" |
| `enabled` | on or off. The server switches a schedule off itself in two cases and says so in `disabled_by`: `"failures"` (three runs in a row failed) or `"done"` (a `once` rule has run, or its time was missed) |
| `keep` | how many result chats of this schedule are kept, 1 to 500, default 30. After a run, older ones go to the trash (as `DELETE` on the chat does). A result chat the person wrote in is theirs and is never removed: when its turn comes it is kept, and from then on it is not counted and no longer carries `scheduled_by` |
| `next_run` | the next planned run; absent while the schedule is off |
| `last_run` | absent before the first. `status` is `ok`, `failed` (the prompt was not taken, the assistant's process died, the model's request failed, or the server restarted during the run), `timeout` (no answer within the run timeout, 15 minutes by default: the run was stopped) or `skipped` (not started: a daily cap of the server was reached, or the time was missed by a day or more). `chat` is the chat the run made (absent when it did not get that far; the chat may have been deleted since). `error` says why, in words, for every status but `ok`. From level 5 on also `finished`, when the run ended (absent for `skipped` and for a run the server died in), and `model`, the model its chat was started with: the schedule's, or the bot's at that moment (absent for a run that was not started) |
| `failures` | failed and timed-out runs in a row; an `ok` run sets it to 0, a `skipped` one leaves it |
| `running` | a run of this schedule is in flight or waits for its turn (runs are made one at a time, over all bots) |
| `running_chat` | the chat of the run in flight, from before its prompt is sent until the run is over: link to it, its stream shows the work live. Absent while the run waits for its turn. The chat may have no answer yet, so `GET` on it can be a 404: open its stream |

The **Deep research** switch in the schedule editors represents the
leading `/deepresearch` command in `prompt`. For example, send
`{"prompt":"/deepresearch What happened overnight?","thinking":"high"}`.
Remove the command to switch back to a normal message. The command
counts toward the prompt limit and requires web access on the bot.
Thinking is independent of this switch.

**Rules.** `kind` is one of:

| Rule | Runs |
|---|---|
| `{"kind":"daily","time":"07:30"}` | every day at that clock time |
| `{"kind":"weekdays","time":"07:30","days":["mon","tue","wed","thu","fri"]}` | on those days of the week at that clock time; `days` are some of `mon tue wed thu fri sat sun`, at least one |
| `{"kind":"hours","hours":6}` | every N hours, N from 1 to 744, counted from when the schedule was made, last given a new rule, or last switched on |
| `{"kind":"once","at":"2026-12-24T18:00:00+02:00"}` | one time, then the schedule is off with `disabled_by: "done"` |

Clock times are in the server's time zone, which every list answer
names (`timezone`, also in `/api/info`). They hold across a change of
the clocks: "07:30" stays 07:30; a time the clocks skip in spring runs
an hour later that one night, a time that comes twice in autumn runs
once. The server answers rules in the spelling above and forgives
others on the way in: `"7:30"` and `"7.30"` for the time, `"Monday"`
or `"MON"` for a day, and for `at` a time without a zone
(`"2026-12-24T18:00"`, `"2026-12-24 18:00"`), which is then a clock time
of the server's zone. That is all the forgiving there is: spellings
inside the object. Fields of another kind are dropped. A `once` time
that is already past is refused ("That time is already past: pick a
later one."). In answers `at` is always RFC 3339 with the offset of
the server's zone at that moment (`"2026-12-24T18:00:00+02:00"`),
whatever offset or spelling it was sent with.

The `error` text of a 400 on these routes is a whole sentence that
names the fix ("Time is a clock time like "07:30"."), fit to show as
it is. The same holds for the errors of the avatar routes ("The avatar
is not a PNG, JPEG, GIF or WebP image.") and of picture generation.

A run starts within about 20 seconds after its time. Runs that fall
together are made one after the other.

| Route | |
|---|---|
| `GET /api/bots/{bot}/schedules` | `{"schedules":[…],"timezone":"Europe/Sofia","now":"2026-12-19T08:12:00+02:00","max_per_bot":20}`, oldest first. `now` is the server's time in that zone, for a client whose own clock or zone differs |
| `GET /api/schedules` | the same for all bots (each schedule has `bot`, `bot_name` and `bot_role`) |
| `POST /api/bots/{bot}/schedules` | `{"title","prompt","rule","enabled","keep","model","thinking"}` → 201 with the schedule. `prompt` and `rule` are required; `enabled` defaults to true, `keep` to 30, `model` to none (the bot's), `thinking` to none (the bot's). 400 `bad_request` with a sentence that names the fix for a rule that cannot be read, for the 21st schedule of a bot, for a `model` the server does not have or has no key for ("The server has no model x/y. Choose a model from the list, or none for the bot's default."), and for a `thinking` that is not one of the levels ("The thinking level is one of off, minimal, low, medium, high.") |
| `PUT /api/bots/{bot}/schedules/{id}` | the fields to change, same names → the schedule. A field that is not sent stays. A `rule` that differs from the stored one, or `enabled` going from false to true, plans the schedule anew from now and sets `failures` to 0; other edits leave `next_run` and `failures` as they are. That includes a `rule` equal to the stored one (after the spellings above are evened out) and `enabled: true` on a schedule that is on: a client may send the whole form back. `{"enabled":false}` switches it off. `{"model":""}` goes back to the bot's default; a `model` is checked as on `POST`, except the one the schedule already has, which may be sent back even when the server has lost it. `{"thinking":""}` goes back to the bot's default; `"off"` stays `"off"` |
| `DELETE /api/bots/{bot}/schedules/{id}` | `{"ok":true}`. The chats its runs made stay |
| `GET /api/bots/{bot}/schedules/{id}/runs` | level 5. `{"runs":[…],"max":50}`: the last runs of the schedule, newest first, each like `last_run`. The server remembers `max` of them per schedule, in the file the schedules are in; they go with the schedule when it is deleted. A run whose chat is not there any more (deleted, or removed by `keep`) has `chat_deleted: true` and no `chat`: show it without a link. A schedule that ran before the server kept a history has its last run only |
| `POST /api/bots/{bot}/schedules/{id}/run` | run it now, on or off, outside the plan (`next_run` does not move) → 202 with the schedule, `running: true`. The answer does not wait for the run: poll the list until `running` is false and read `last_run`. 409 `busy` when it is already running or waiting |

With full sync, a peer forwards **Run now** to the coordinator. A 202
confirms acceptance there. The peer shows `running` while waiting for
the result to sync. Open the coordinator for live progress. A 412
`conflict` means the saved task or last result differs. Wait for sync
before retrying. A 503 means forwarding is unavailable or unconfirmed.
Check the coordinator before retrying. Requests are never replayed.

An unknown schedule, or one of another bot, is 404 `not_found`.

What the server guarantees: a run that had started when the server
stopped is recorded as `failed` at startup, with `finished` set to the
time it was recovered. It is never made again. Older history entries
without `finished` keep their original timestamps. After the server
was away, each affected schedule records the missed slot as `skipped`
and advances its regular plan. The owner gets one unread question in
the bot's chats for the missed slots. Reply `run missed` in that chat
to queue one manual run, or `skip missed` to dismiss it. The server
acknowledges either reply as `builtin` and sends a notice in the chat.
When the approved run starts, the chat gets the event `run_chat`, which
leads to the chat it works in.
Deleting an unanswered question dismisses it. An answered question
cannot queue a second run. An approved run counts against the day's
caps like any chat, and at a cap it is `skipped`.

**A model that has gone.** When a schedule names a `model` and the
server no longer has it at the time of a run (it left the
configuration, or the key for its provider did), the run is `failed`
without a chat and without a model request, and `error` says so: "The
model x/y this task is set to cannot be used: The server has no model
x/y. Choose another model for the task, or the bot's default." The
server never answers with another model in its place. Such a run
counts like any failure: three in a row switch the schedule off
(`disabled_by: "failures"`). A schedule without a `model` cannot fail
this way; it runs with whatever the bot has.

## Pictures

**The bots' tool.** A bot with `images: true`, on a server whose
`/api/info` says `images.enabled`, has the tool `generate_image`. In
the stream and the history it looks like any tool call:

- the call (`toolcall_*`, `tool_execution_start`): name
  `generate_image`, arguments `{"prompt":"…","aspect":"square"}`.
  `aspect` is optional, one of `square`, `landscape` (4:3), `portrait`
  (3:4), `wide` (16:9), `tall` (9:16);
- the result (`tool_execution_end`'s `result`, the `toolResult`
  message): text for the model only, and
  `"details":{"images":[{"path":"bots/<bot id>/images/2026-12-19-a-red-bicycle.jpg","name":"2026-12-19-a-red-bicycle.jpg"}]}`.

`path` is relative to the agent's home, as `GET /api/files?path=` takes
it. A client shows every entry of `details.images` as a picture under
the tool call, from `GET /api/files?path=<path>&inline=image` (the
picture is a JPEG, sometimes a PNG, usually under 1 MB and 1024
pixels on its longer side or a little more; the file's ending follows
its type), with `GET /api/files?path=<path>` as its download. The
file stays in the bot's home, in `images/`. The model's answer after
it is one sentence about the picture and does not repeat the path:
clients need not look for one in the text.

A refusal is a failed tool call (`isError: true`) whose text says what
happened in plain words ("No picture was made. The daily limit of 20
pictures is used up. New pictures can be made again after midnight UTC
(in 5 h 12 min). …"); the model passes it on. While the picture is
being made (3 to 20 seconds) the status line `assistants` says
`Making a picture…`.

Pictures are capped per day over all bots together (`images.limit`)
and count against the day's money (`limits.cost_usd`); both start
again at `resets_at`.

**A profile picture from a prompt.** For the owner, in the bot editor;
it works whether the bot's own `images` is on or off, uses the same
model and counts against the same caps. These routes are for a bot
that exists; for one that is being created see below.

| Route | |
|---|---|
| `GET /api/bots/{bot}/avatar/prompt` | `{"prompt":"A profile picture for a personal assistant called \"Ada\". Its character: … A friendly portrait or emblem, …"}`: a suggestion made from the bot's name and persona as they are stored (no model is asked), to prefill the prompt box |
| `POST /api/bots/{bot}/avatar/generate` | `{"prompt":"…"}` (up to 4000 characters) → `{"preview":"<id>","mime":"image/png"}`. Takes 3 to 20 seconds; allow two minutes. Nothing is stored yet. "Try again" is the same call again; each call is one picture of the day's cap |
| `GET /api/bots/{bot}/avatar/preview/{id}` | the picture as it would be stored: a 256×256 PNG (the centre square of what was generated). Needs the credentials like every route. 404 once it is gone |
| `POST /api/bots/{bot}/avatar/use` | `{"preview":"<id>"}` → the bot, with a new `avatar_version`: the preview is now the avatar, exactly as `PUT …/avatar` would have stored it. 404 `not_found` for a preview that is gone |

Previews are kept in the server's memory for 15 minutes, at most 8 at
a time over all bots (the oldest go first), and are lost when the
server restarts: a client that gets 404 on `use` asks to generate
again. Errors of `generate`: 403 `images_off`, 429 `image_limit`,
`cost_limit` or `budget`, 422 `refused`, 502 `upstream`, 400
`bad_request` (an empty or too long prompt); the `error` text is fit to
show. Offer the feature only when `/api/info` says `images.enabled`.

**Before the bot exists** (level 5). The form for a new bot makes the
picture first and the bot afterwards:

| Route | |
|---|---|
| `POST /api/avatar/prompt` | `{"name","role","persona"}` as they stand in the form (all optional) → `{"prompt":"…"}`: the same suggestion, made from them |
| `POST /api/avatar/generate` | `{"prompt":"…"}` → `{"preview":"<id>","mime":"image/png"}`, with the errors, the time and the cost of the bot's own `generate` |
| `GET /api/avatar/preview/{id}` | the 256×256 PNG. Only previews made by the route above: a bot's preview is not served here, nor this one under a bot |

There is no `use` for such a preview. The client loads the PNG when it
shows it, keeps it, and after `POST /api/bots` sends it with
`PUT /api/bots/{bot}/avatar`, as it would a picture from a file: what
the person saw is what is stored, however long the form stayed open.
When that `PUT` fails the bot exists without a picture: say so (the
picture can be set in the editor), do not create the bot again. On a
server before level 5 a client offers a picture from a file in the form
and the generated one only in the editor.

## Browser and vault

Level 6. A bot with `browser: true` has the `browser` tool: a headless
browser in a pod of its own that only the server talks to. It opens
pages that need JavaScript, clicks, fills forms, downloads files and
takes screenshots. Each chat has its own browser session (cookies and
all); it ends with the chat (delete, `/clear`, the end of a temporary
chat, deleting the bot) or after 20 minutes without use. Offer the
switch only where `/api/info` says `browser: true`, and show
`browser_reason` otherwise.

An active answer can make up to 64 browser tool calls. The server
serializes calls for a chat and admits up to four at once, including
the current call. A call refused at either limit returns an explanation
to the bot. The next answer gets a fresh allowance. A confirmation
already waiting for the person can still be resolved.

**Sending needs a yes.** When a click or a form would send data (a
POST, a form, a request a script makes with a body), the browser holds
it and the server asks the person in the chat. What happens without
asking is the bot's `browser_submit`:

| `browser_submit` | |
|---|---|
| `ask` (default) | every send is asked |
| `allow-domains` | sends to the hosts in `browser_domains` (and their subdomains) go through; all others are asked |
| `allow-all` | nothing is asked |

`browser_domains` are plain host names (`example.org`; no scheme, path
or wildcard; at most 50; 400 otherwise). After a saved login was used
in a chat, that chat asks for every send whatever the bot's policy
says. A scheduled run has nobody to ask: a send that would be asked is
refused at once and the bot says so in its answer.

The question comes on the chat's [stream](#stream) as a server event
(it has a `seq` like every event and is replayed to a client that
joins the run):

```json
{"seq":41,"event":{"type":"browser_confirm","id":"9c1f…","kind":"submit",
 "text":"The page wants to send this to https://example.org/form (POST):\n- Name: Ada\n- Email: ada@example.org\n",
 "requests":[{"origin":"https://example.org","path":"/form","method":"POST",
              "fields":[{"label":"Name","value":"Ada"},{"label":"Email","value":"ada@example.org"}]}],
 "expires_at":"2026-12-19T10:02:00Z","expires_in_seconds":110}}
```

`text` is the whole question in words and is enough for a dialog;
`requests` is the same, structured, for a client that wants to lay it
out (where to, and each field with its label; a password field comes
as dots with `"masked":true`, never with its value). A request may also
have `"files":["report.pdf"]`, the names of the files a file field
sends, and `"other_fields":["csrf","newsletter"]`, the names (never the
values) of what the request carries that the browser did not type:
show them as "Also in the request, not typed by the browser: …". All
of these strings are the page's: show them as plain text. `kind` is `submit`,
`mail` or `login`. A `mail` question has a single `recipient` and
the complete email in `text`, including To, Subject and the plain-text body.
Display it in full without truncation. Each email needs a new explicit yes
for its own question ID, including retries. No response, a stopped run,
revoked permission or a scheduled run cannot authorize sending.
Approval permits one submission. Only the tool result reports acceptance
by the mail server. A `login` question asks whether a saved login may be typed
into the page that is open; it has no `requests` but
`"login":{"label","origin","username"}`. Show `origin` prominently in
both kinds: it is where the data goes.

The person answers with

`POST /api/bots/{bot}/chats/{chat}/confirmations/{id}` and the body
`{"answer":"yes"}` or `{"answer":"no"}` → `{"ok":true}`.

Anything but those two words is 400. 404 with the code
`confirmation_gone` means the question is not waiting any more (another
client answered, or it expired): close the dialog. Only a signed-in
client can answer; the bot cannot. The question ends with

```json
{"seq":44,"event":{"type":"browser_confirm_closed","id":"9c1f…","answer":"yes"}}
```

where `answer` is `yes`, `no`, `expired` (nobody answered by
`expires_at`: that counts as no, also when no client was connected) or
`aborted` (the run was stopped or the chat ended). Close the dialog on
this event whoever answered. One tool call can ask several times in a
row (a form that sends twice): each is its own `browser_confirm`.
`GET /api/bots/{bot}/chats/{chat}/confirmations` →
`{"confirmations":[…]}` lists what waits right now, in the shape of the
event without `type` and `expires_in_seconds`: for a client that opens
a chat outside its stream (a notification).

`GET /api/confirmations` → `{"confirmations":[…]}` lists what waits in
**every** chat at once. Each entry has the same shape, plus `bot_id`
and `chat_id` naming where it waits. The per-chat route's shape is
unchanged. A client watching all its chats uses this one request
instead of asking each chat; a server from before the route answers
404, and the client falls back to the per-chat route. Like answering,
it is only for a signed-in client.

While the browser works, the status line (key `assistants`) says
`Browser: opening example.org…`, `Browser: waiting for your
confirmation…` and the like.

**Files.** What the browser downloads is written to the bot's home
under `bots/{bot}/browser/downloads/` and named in the tool result's
`details.files`, `[{"path","name"}]`; a screenshot goes to
`bots/{bot}/browser/screenshots/` and is named in `details.images`. A
client shows both as it shows generated pictures and the files of a
deep research run (`GET /api/files?path=`). In a temporary chat they go
to the chat's scratch, are gone with it, and `details` names none. The
bot can attach a file of its home to a file field of a page; that is a
send like any other and is asked.

**The vault** keeps logins for sites: a label, the sites it is for, a
user name and a password, and optionally a one-time-code (TOTP) seed.
A bot may use the entries listed in its
`vault` field, and only in the browser: it asks for a login by label,
the server asks the person (`kind: "login"`, once per chat and entry),
and types the password into the page itself, and only when the page
that is open is exactly one of the entry's `origins`. When a field asks
for a one-time code and the entry has a seed, the server derives the
current six-digit RFC 6238 code (SHA-1, 30-second step) and types that
into the page the same way. Neither password, seed nor generated code
reaches the bot, the model, the chat or a file of the home, and
**no route returns any of them**: they can be set and replaced, not read.

An entry: `{"id","label","origins":["https://example.org"],"username","notes","totp":false,"created","updated"}`.
`totp` says whether a one-time-code seed is configured; the seed itself
is never listed. Web, terminal and Android show the configured state
and offer a write-only setup key. Leaving that field empty keeps the
stored seed. A separate remove action clears it.

| Route | |
|---|---|
| `GET /api/vault` | `{"entries":[…]}`, by label |
| `POST /api/vault` | `{"label","origins":[…],"username","password","notes","totp_secret"}` → 201 and the entry. `label` (at most 60 characters), one to five `origins` and `password` (at least 4 characters: a shorter one could not be kept out of what the model sees, so it is refused with 400) are required. `totp_secret` is optional: the base32 seed an authenticator shows, at least 10 bytes of key (spaces and lower case are accepted); 400 if it is not that |
| `PUT /api/vault/{id}` | change the fields sent; a `password` that is absent or `""` keeps the stored one. An absent `totp_secret` keeps the stored seed, `""` clears it, and a new seed replaces it; an edit never needs to send it back |
| `DELETE /api/vault/{id}` | delete it; it is taken off every bot's `vault` list |

An origin is a scheme, a host and a port: `https://example.org`. An
address with a path is cut down to it; `http` and `https` only; no
wildcards. The match is exact: a login for `https://example.org` is
not typed into `https://www.example.org`, `http://example.org` or
`https://example.org.evil.test`. If a site redirects from one host to
another, both hosts belong on the login: the match is of the page that
is open. Errors are 400 with a sentence to
show, 404 for an entry that is gone. A copy of a bot
(`POST …/duplicate`) starts without saved logins. `/api/info` says
`vault: true` where the server has one.

## Deep research, and files the bot wrote

`/deepresearch <question>` is a prompt template like `/research`: the
client sends it as a prompt, and it needs a bot with `web`.
`/deepresearch --depth N <question>` asks for N pages. The run
that follows plans sub-questions, searches, reads pages, takes a note
after each, writes a report and answers with a short summary that
names the report. It can take many minutes. What a client sees:

- tool calls: `web_search` (`{"query"}`), `web_fetch` (`{"url"}`, and
  optionally `"max_chars"`), `research_note` (`{"text"}`: the bot's own
  note on the page it just read. The notes are the findings as they
  come up: show their text while the run goes on), and at
  the end `write` (`{"path","content"}`) for the report;
- the status line `assistants`: `Searching source 3 of 25: …` and
  `Reading source 7 of 25: example.org`, each for as long as that
  tool call runs. A run may use a fixed number
  of sources (25 unless the server says otherwise; every search and
  every page counts); when they are used up, the tools answer "Source
  limit reached: write the report now." and the run goes on to the
  report. The report must rest on pages that were read: until three
  were fetched, or until the `--depth N` the user asked for (never
  more than half the cap; fewer when the cap is under six: half of
  it), the `write` of the report is a failed tool call ("You have
  read 0 pages. Read at least 3 before the report: …") and the run
  goes on reading.
  A page that could not be fetched is a failed `web_fetch` and no
  source; the result of one that was read has
  `"details":{"url":"…","requested_url":"…","source":3}`. The URL for
  the report is the final address of the first fetch for that source.
  Redirects and same-origin canonical aliases share a number and each
  fetch still uses a web call.
- Each run uses a fresh 16-digit hexadecimal identifier (`<run>`) for
  both files, so repeated questions keep separate notes and reports.
  The two files are `bots/<bot id>/research/<date>-<topic>-<run>-notes.md`
  (the notes, with the address of each source used) and
  `bots/<bot id>/research/<date>-<topic>-<run>.md` (the report, in Markdown,
  ending with "## Sources", the numbered list of the pages that were
  read). That section is always there and always written by the
  server's extension from the pages really fetched, whatever the model
  wrote; when fewer pages could be read than a report needs, it ends
  with a line that says so ("Only 1 source could be read.").

**Files the bot wrote (`details.files`).** The result of every
successful `write` or `edit` tool call on a file in the agent's home
carries `"details":{…,"files":[{"path":"bots/<bot id>/research/2026-12-19-heat-pumps.md","name":"2026-12-19-heat-pumps.md"}]}`,
in the stream (`tool_execution_end`'s `result.details`) and in the
history (the `toolResult` message) alike. `path` is relative to the
home, as for `details.images`. Files of the bot's memory (`MEMORY.md`,
`memory/…`) are left out: clients show those in their own way. This is
not special to deep research: any file a bot writes for the person
(a draft, a list, a report) arrives this way.

A client shows these as **file chips under the answer** of the run,
next to the source chips: one chip per distinct `path` among the tool
results of that answer (a file written twice is one chip), labelled
with `name`, opening the client's file viewer on
`GET /api/files?path=<path>` (a Markdown file is shown as text or
rendered, as the file browser does). The notes file of a deep research
run appears among them only if the bot used `write` or `edit` on it;
normally it does not.

The summary of a deep research run names the report in its text, as
the path relative to the bot's own directory
(`research/2026-12-19-heat-pumps.md`). Clients do not have to find
that in the text: the chip is the link. A client that wants the name
in the text to be a link as well may make one where the text holds,
verbatim, the `name` of a `details.files` entry of the same answer or
that entry's `path` without its `bots/<bot id>/` prefix; nothing else
in an answer is turned into a file link.

## Shares

A share is a public, read-only copy of a chat or of some of its
messages, behind a link nobody can guess. It is a snapshot: what is
said in the chat later is not in it, and deleting the chat does not
remove it. Info:
`{"id","path","url","title","created","expires","bot","bot_name","bot_role","chat","messages","photos"}`.
`bot_name` and `bot_role` are the bot's name and role as they are now
(as they were when the share was made, for a bot that is gone), so that a list over all bots can say
whose chat a share is.
`path` is `/s/<id>`; `url` is the whole address when the server knows
its public one (`ASSISTANTS_PUBLIC_URL`), otherwise absent: the client
then puts `path` behind the address it talks to itself. `expires` is
absent for a share that stays. `messages` is the number of messages
in the share; `photos` is a boolean: pictures were copied into it.

| Route | |
|---|---|
| `POST /api/shares` | `{"bot","chat","entries":["<id>",…],"title","expires_days","photos"}` → 201 info. `entries` absent: the whole chat; otherwise those messages, in the chat's order (to share one answer a client sends its entry and that of the question before it). `title` absent: the chat's name. `expires_days` 0 or absent: stays until revoked. `photos` true: the pictures of the shared messages are copied into the share (default false: they appear as "[photo]"). 409 `busy` while the chat answers, 403 `shares_off` when the server has shares switched off, 413 `too_large` over 5 MB of text |
| `GET /api/shares` | `{"shares":[…]}`, newest first, expired ones left out |
| `DELETE /api/shares/{id}` | revoke: the link answers 404 from then on |

An entry id that is not in the chat is 404; a selection without any
user or assistant text is 400. With shares switched off all three
routes answer 403 `shares_off`. The parts of one answer (a model that
used tools writes several messages) are joined into one message of
the share, so `messages` can be smaller than the number of entries
sent.

Entry ids are in the history only: a client that watched a message
arrive loads `…/messages` first, as for a fork.

The public side needs no credentials and sets no cookie:

| Route | |
|---|---|
| `GET /s/{id}` | the page that shows the share |
| `GET /s/{id}/data.json` | `{"title","created","bot_name","bot_role","messages":[{"role","text","model","photos":[n,…]}]}`: user and assistant text only. No tool calls, no thinking, no file paths, no ids of the chat or bot |
| `GET /s/{id}/photo/{n}` | a copied picture |

`model` is the display name of the model that answered (the `name` of
`GET /api/models`, not `provider/id`; the bot's name when the message
names no model), absent on user messages.
An unknown, revoked or expired id is 404 on all three. They are rate
limited per source address (429 with `Retry-After`; far above what
reading a share needs).

A share never holds what tools did, the bot's memory or persona, or
attachments other than pictures. `/api/info` has `"shares":true` when
they are on (`ASSISTANTS_SHARES=off` turns the routes off and every
link answers 404).

## Oura

These optional owner routes use the same authentication as bot settings.
Existing clients select `oura` through the usual bot skills list.
`GET /api/info` includes `oura` (app configured) and, when supported,
`oura_authorized` (tokens stored). Neither tests live access.

| Owner request | Body or response |
|---|---|
| `GET /api/oura` | Returns `{"configured":false,"authorized":false}` before setup |
| `PUT /api/oura` | Send `{"client_id":"…","client_secret":"…","redirect_uri":"…"}`. Changing credentials clears previous tokens |
| `GET /api/oura/authorize-url` | Returns `{"url":"…"}` for browser consent. Only the latest state is valid for up to ten minutes or until restart |
| `POST /api/oura/exchange` | Send `{"code":"…","state":"…"}` from the redirect query. Both writes return `{"ok":true}` on success |

The private `POST /tools/oura` route checks the chat ticket, caller and
current bot skill. It accepts `{"days":1,"health":false}` by default.
The result's `text` contains JSON with `start_date`, `through` and arrays
of daily activity and workout readings. The range is 1–14 days ending
today in the schedule timezone. Health mode adds the profile and other
collections listed in [setup](OURA-INTEGRATION.md). Individual 403s
produce an error object in place of that collection.

## Uploads, models, files, skills

| Route | |
|---|---|
| `POST /api/uploads` | multipart field `file`, up to 25 MB (more: 413 `too_large`) → 201 `{"id","name","kind","mime","size"}`. With `?chat=<id>` the file is for that [temporary chat](#temporary-chats) and kept with it (404 when the id is not a live temporary chat: `temporary_ended` or `not_found`); `kind` is `image`, `text`, `document` (PDF, docx, …: converted to text for the bot; `"extracted":false` when no text was found, usually a scan) or `file` |
| `GET /api/uploads/{id}` | the file: an image with its type, anything else as a download; immutable (a temporary chat's: `no-store`, and 404 once the chat has ended) |
| `GET /api/models` | `{"models":[{"id","name","provider","vision","reasoning","simulated","available","reason","context_window","web_builtin"}]}`. A model without `vision` gets no image: the bot is told it cannot see it, so warn before sending. `available: false`: the server has no key for the provider. `simulated`: paced like a Mac Studio, slow on purpose. From 0.5.0 on also where the model is hosted (see below): `"host":{"id","label","short","kind"}`, `"hosted"`, `"hosted_short"` |
| `GET /api/settings` | `{"editor_keys":"standard","sidebar_hidden":false,"theme":"system","theme_light":"light","theme_dark":"dark"}`: the person's preferences, kept on the server so that they follow to every client, browser and address |
| `PUT /api/settings` | the fields to change, for example `{"editor_keys":"vi"}` → the settings as they are now; a field that is not sent stays. 400 for an `editor_keys` that is not `standard`, `vi` or `helix`, and for a theme the server does not know |
| `GET /api/files?path=` | the agent's home: a directory as `{"path","entries":[{"name","dir","size","modified"}]}`, a file as a download. `temporary/<chat>/<file>` serves a [temporary workspace](#temporary-chats) file while the chat lives, with `no-store`. With `&inline=image` a file that is a PNG, JPEG, GIF or WebP by its content (up to 20 MB) is served with its type for display; anything else is 415 `not_image`. An SVG is never served inline: clients fetch its text and draw it themselves |
| `GET /api/skills`, `GET /api/prompts` | `{"skills":[{"name","content"}]}`, `{"prompts":[…]}` |
| `PUT /api/skills/{name}`, `PUT /api/prompts/{name}` | `{"content"}` |
| `DELETE /api/skills/{name}`, `DELETE /api/prompts/{name}` | |

Where a model is hosted: every model selector shows it beside the
model's name, in the row and in the chosen state. The server makes the
words, in one place, so that a further host needs no change in a
client: `host` is `{"id":"openrouter","label":"OpenRouter API",
"short":"OpenRouter","kind":"cloud"}`; `kind` is `cloud` (somebody
else's computers, over their API) or `local` (a machine of the
owner's; none yet), and a client must show a kind or an id it does not
know like any other. `hosted` is the line to show ("Ollama API"; for a
simulated model both facts: "OpenRouter API, paced like a Mac Studio
M5 Max 64GB"), `hosted_short` the same where room is tight
("OpenRouter"; "OpenRouter · simulated Mac"). The fields are additive
and need no API level: a server before 0.5.0 sends none, and a client
then makes the line from `provider` and `simulated` itself ("Ollama
API" for `ollama`, "OpenRouter API" for `openrouter`, the provider's
name for another).

Settings: every client reads them after sign-in and writes a setting
when the user changes it. `editor_keys` is the key set of the text
boxes (the message box; in the web UI the other editors too). A client
may keep a copy to start with (the web UI does, per browser) and may
let a local configuration win for its machine (the terminal client's
`editor_keys` in its config file), but the server's value is the one
that is shared. `sidebar_hidden` is the web UI's: its side panel with
bots and chats is folded away on a wide screen. `theme` is `system`
(follow the device) or the name of a theme; `theme_light` and
`theme_dark` (level 5) are the themes `system` uses while the device
is light and while it is dark. The themes are the same in every
client: `testdata/themes.json` has their names, whether each is a
light or a dark one, and their colours, and [commands.md](commands.md)
says how they are chosen. Before level 5 the only names were `light`
and `dark` and there were no `theme_light` and `theme_dark`: a client
that talks to such a server keeps another choice for itself. 400 for a
name that is no theme, and for a light theme as `theme_dark` (or the
other way round). A client that reads a name it does not know keeps
its own choice.

## Server timeline and synchronization

These additions are optional at level 7. A client on an older server can
hide the controls on 404. Use the usual authenticated API. The private
replication listener is separate and never used by clients.

Chat websocket event envelopes include `event_id` (UUID) and `recorded_at`
(UTC RFC 3339 with fractional seconds). Replay keeps both values. A run
can add `run_id` and a journaled chat can add `origin` (installation UUID).
The existing `seq` remains the live replay cursor. Server control maps
include a send-time `recorded_at`. Historical Pi timestamps remain intact.

* `GET /api/timeline?chat=ID&before=N` returns `{origin,dropped,events}`
  or 404 when journaling is off. Both filters are optional. The newest
  100 observations in local arrival order come first. Full sync includes peer events with their original `origin` and `recorded_at`. The sequence is local to the server answering the request. Use the last `origin_sequence` as
  the exclusive upper bound for the next page. Each observation has
  `origin_sequence`, `origin`, `recorded_at`, `event_id`, `kind` and optionally
  `bot`, `chat`, `run_id`, `parent_event_id` and `duration_us`. The dropped
  count covers this process lifetime. See [retention](synchronization.md).
* `GET /api/sync` returns `role` (`off`, `coordinator` or `peer`) and `origin`
  (empty without a journal). On the coordinator, `peer`, `last_contact`,
  `last_sync`, `sent`, `received`, `deferred`, `running`, `offline` and
  `conflicts` describe the latest pass and outstanding decisions.
  A zero date means no such pass since startup. A pass can finish
  with conflicts. Treat null conflicts as empty. Up to 101 are shown.
* `POST /api/sync` requests one pass. Each conflict has `id`, `key`,
  `local` and `remote` revisions and an optional `proposal`. Each revision
  includes `hash` (empty for absence), `clock` (origin to count) and
  `changed_at` (observation time). Local always means the coordinator.
* `GET /api/sync/{id}` adds `local_text`, `remote_text` and `choices`.
  The text fields contain memory, persona or user and assistant prose.
  A profile choice selects the entire portable profile. Full-sync records
  expose no prose. Inspect the settings or data on both servers before
  choosing a copy.
  Offer only the actions listed in `choices`, an array of strings.
  Older servers omit this field. In that case infer `local` and `remote`
  for sides with a nonempty hash, plus `edit` for `memory/`, `profile/`
  and `chat/` when both sides exist. Uploads (`upload/`) have no choices.
  An empty array requires manual reconciliation.
* `POST /api/sync/{id}` accepts `{"choose":"local"}`, `{"choose":"remote"}`
  or `{"choose":"edit","text":"…"}`. Edits replace memory or the local
  persona, or append a reviewed note to the local chat. Never select
  an absent side. Both POSTs return `{"ok":true}` on success. A 409
  calls for a status refresh and a fresh review. Objects can already have
  moved when a pass or resolution is interrupted.

### Persistent sync warnings

Since 0.14.1, authenticated `GET /api/info` also returns
`sync_conflicts` (number of unresolved objects) and `sync_peer` (boolean).
If the journal cannot be read, `GET /api/info` still returns 200 and omits
`sync_conflicts`. Keep the last known count for that server until a new
count arrives.
`GET /api/sync` returns the same total as `conflict_count`, including
objects beyond the review list limit. The peer persists the last count
received over private replication. Its count may be stale while offline.
Older servers omit these fields.

An interactive terminal command can request the count on a normal API
response with `X-Assistants-Sync-Notice: 1`. A server with synchronization
enabled can then send `X-Assistants-Sync-Conflicts` as a decimal integer.
Keep warnings visible until a successful refresh reports zero. Reviewing
a conflict, switching views or losing connectivity does not resolve it.
Other objects continue syncing.
