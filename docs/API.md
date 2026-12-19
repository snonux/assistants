# assistants API, level 4

One API for the web UI, the Android app and the terminal client. JSON
everywhere.

`GET /api/info` says what the client talks to and whether it can work:

```json
{"name":"assistants","api":4,"version":"0.4.2",
 "ready":true,
 "providers":{"ollama":true,"openrouter":true},
 "usage":{"day":"2026-12-18","requests":212,"tokens":4100000,"cost_usd":0.41,"images":3},
 "limits":{"requests":3000,"tokens":30000000,"cost_usd":5,"images":20},
 "resets_at":"2026-12-19T00:00:00Z",
 "shares":true,
 "temporary":true,
 "images":{"enabled":true,"model":"google/gemini-3.1-flash-lite-image","used":3,"limit":20},
 "timezone":"Europe/Sofia"}
```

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
`ready` is false until the starter bot exists (a fresh install needs a
few seconds). With no provider `true`, no bot can answer. A limit of 0
means no cap.

## Authentication

There is one secret, the server's password. (The header and the login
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

## Bots

A bot: `{"id","name","persona","model","thinking","web","images","skills":[…],"disabled_tools":[…],"accent":"#rrggbb","created","avatar_version"}`.
`model` is `provider/id`. `thinking` is `off|minimal|low|medium|high`.
`web` gives the bot `web_search` and `web_fetch` (and with them
`/deepresearch`). `images` (default false) gives it the
`generate_image` tool; it has an effect only where `/api/info` says
`images.enabled`, so show the switch disabled otherwise. Both are set
with `POST` and `PATCH` like every other field.

| Route | |
|---|---|
| `GET /api/bots` | `{"bots":[…]}`, oldest first; each with `chats`, `running` (chats answering now), `last_active`, `last_preview`, `last_role`, `last_chat` |
| `GET /api/bots/{bot}/commands` | `{"commands":[{"name","description","argument_hint","source"}]}`: the slash commands, read from files (no process starts) |
| `POST /api/bots` | create; only `name` is required |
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
`model` applies to new chats; an existing chat keeps its model until it
is switched (`PUT …/model` or `/model`).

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
| `PUT /api/bots/{bot}/chats/{chat}/model` | `{"model":"provider/id"}`; 409 while answering, 400 for a model not written that way |
| `PUT /api/bots/{bot}/chats/{chat}/thinking` | `{"thinking":"off|minimal|low|medium|high"}`: how much the model reasons in this chat from the next message on (the bot's profile keeps its own level, which new chats start with); 409 while answering, 400 for another word |
| `POST /api/bots/{bot}/chats/{chat}/fork` | `{"entry":"<id of a user message>"}` → 201 `{"chat":{…info},"text","attachments":[{"id","name","kind"}]}`: a new chat with the history before that message, and the message itself to put into the composer. 409 `busy` while the chat answers, 404 `not_found` for an unknown entry, 400 for one that is not a user message |
| `POST /api/bots/{bot}/chats/{chat}/read` | `{"until":"<RFC 3339 time>"}`: everything up to then is read (`until` absent: now). Answers the chat info |
| `GET /api/bots/{bot}/chats/{chat}/export?format=md` | the chat as Markdown, as a download (`Content-Disposition` with a name made from the chat's). `&tools=1` adds what the tools did. Photos appear as `[photo: name]`, other attachments as `[file: name]`. `format` absent is `md`; another format is 400. Thinking is never exported. The answer always has `Content-Disposition: attachment; filename="….md"` |
| `GET /api/unread` | `{"chats":[{"bot","bot_name","chat","name","last_answer","last_preview"}]}`: the unread chats of all bots, newest first, for a client that checks in the background |
| `GET /api/bots/{bot}/chats/{chat}/commands` | the commands as the chat's pi reports them (starts it); use the bot's list for autocomplete |

**Branching.** Editing an earlier message never rewrites a chat: the
client asks for a fork at that message, gets a new chat (named after
the old one with " (branch)"; a branch of a branch counts up:
"Boats (branch 2)", "Boats (branch 3)") and the old text and files, opens it with
them in the composer, and the user sends as usual. The old chat stays
as it was. Entry ids are in the history only, not in events: a client
that watched the message arrive loads `…/messages` first. To ask an
older question again unchanged, fork at it and send the returned text.
Forking at the first message of a chat answers a chat that does not
exist yet as a file: it appears in the list with its first message,
like any new chat. It gets its name and the old chat's model with that
message, and it has no `forked_from` (nothing was copied). Until then
it is a draft exactly like the answer of `POST …/chats`: its stream
opens (with an empty history) and `…/messages` answers, no 404.
The `text` of a message that was sent as a prompt template
(`/nutrition an apple`) is that command again, as the history shows it
(see [Prompt templates in the history](#prompt-templates-in-the-history)):
"edit and branch" gives the person what they typed. A branch starts as
read.

**Unread.** The server keeps one read mark per chat (there is one
person). A client that shows a chat's newest answer calls `…/read`;
chats that existed when the server first ran this level start as read.
`POST …/read` with `{}` or with no body at all is "up to now".
A mark only moves forward: an `until` earlier than the mark changes
nothing, and one in the future counts as now. Deleting a chat drops
its mark; a restored chat comes back as read. A chat that has no
answer yet is never unread.
`GET /api/bots` carries `"unread"` per bot, the number of its unread
chats.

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

**The open ones.** A temporary chat is reached by its id only, and a
client keeps that id in memory; a tab that crashed or an app that was
killed has lost it, while the chat lives on until its time is up and
counts against the limit. Two routes, the owner's like every route,
are the way back:

| Route | |
|---|---|
| `GET /api/temporary` | `{"chats":[{"bot","bot_name","id","name","created","expires","running"}],"limit":5}`: the open temporary chats of all bots, oldest first, and how many may be open at once. Nothing of what was said is in it: no preview, no count of messages, and the `name` is "Temporary chat" unless the person renamed it. `running` is true while the bot answers in it. On a server that makes none: no chats, `limit` 0 |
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
`GET …/commands`, and `GET …/export?format=md`: the Markdown copy goes
to the person, who may keep by hand what the server does not.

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
something, it answers that it cannot in a temporary chat. (What the
bot does with its shell is not fenced; see `docs/design.md`.) Files it
writes because the person asked for a file, and pictures it makes, are
kept in its home as always and arrive in `details.files` and
`details.images`.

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
a chat it knows to be temporary it treats a plain 404 as the end as
well. A prompt that was on its way gets an `error` notice with that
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
| `tokens_per_second` | `output_tokens` over `duration_ms - ttft_ms`. Without `ttft_ms` it is over the whole `duration_ms`, the prompt's reading included, and so lower |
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
    "running":false,"seq":0,"epoch":"3f9a1c2e"}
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
   | `{"type":"queue_cleared","steering":[…],"followUp":[…]}` | stop removed these queued messages; their author puts them back in the composer |
   | `{"type":"dialog_closed","id":"…"}` | another client answered this dialog |
   | `{"type":"expires","expires":"<RFC 3339 time>"}` | in a temporary chat only: the moment it ends has moved (a message, an answer, an upload, a switch); replace what the opening's `chat.expires` said |
   | `{"type":"error","code":"process_died","fatal":true,"message":"…","detail":"…"}` | the assistant's process died; the chat works again with the next prompt, the answer in flight is lost |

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

The client sends:

| Message | |
|---|---|
| `{"type":"prompt","client_id":"uuid","text":"…","attachments":["id",…],"follow_up":false}` | A message. While a run is in flight it is queued and steers the run (delivered after the current tool calls), or waits for the run's end with `follow_up: true`. The same `client_id` sent again to the same chat (after a lost connection, or hours later by a client that queued it while the server was away) is acked again, not run again: the server remembers delivered ids per chat for 14 days, across restarts. The id is not looked up across chats: the same id in another chat is a new prompt. An `error` with the `client_id` means the prompt was not taken and may be sent again. |
| `{"type":"abort"}` | Stop: the run ends and the queue is cleared. A prompt of this chat that is still on its way is cancelled (`code: stopped`). |
| `{"type":"dialog","id":"…","value":"…"}` | answer an `extension_ui_request` of method `select`, `input` or `editor`; `"confirmed":bool` for `confirm`; `"cancelled":true` to dismiss |
| `{"type":"ping"}` | |

Dialogs are cancelled when the last client disconnects; a dialog that
is no longer open answers with an error notice (without `client_id`:
a dialog answer has none).

Slash commands are prompts. `/compact`, `/model provider/id`,
`/thinking level` (also spelled `/effort`) and `/name title` are run by
the server (`builtin`); `/new` is the client's
(a new draft), and so is `/clear` (delete the current chat, which moves
it to the trash, then a new draft; offer `restore` as undo; in a
temporary chat: delete it, then a new temporary chat, no undo). Everything else in the command list is a prompt template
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
 "enabled":true,"keep":30,"created":"2026-12-19T06:12:00Z",
 "next_run":"2026-12-20T07:30:00+02:00",
 "last_run":{"at":"2026-12-19T05:30:02Z","status":"ok","chat":"<chat id>"},
 "failures":0,"running":false}
```

| Field | |
|---|---|
| `title` | optional, up to 80 characters; names the chats of the runs |
| `prompt` | what the bot is asked each time, up to 8000 characters. It is sent like a typed message, so it may be a slash command of the bot (`/deepresearch …`, `/nutrition …`) |
| `rule` | when it runs, see below. Always a JSON object, in requests and answers: a client that lets the person type "daily 07:30" makes the object itself, and a string is a 400 |
| `summary` | the rule in words, made by the server, for a list: "Daily at 07:30", "Weekdays at 08:00", "Mon, Fri at 18:05", "Every 6 hours", "Once on 24 Dec 2026 at 18:00" |
| `enabled` | on or off. The server switches a schedule off itself in two cases and says so in `disabled_by`: `"failures"` (three runs in a row failed) or `"done"` (a `once` rule has run, or its time was missed) |
| `keep` | how many result chats of this schedule are kept, 1 to 500, default 30. After a run, older ones go to the trash (as `DELETE` on the chat does). A result chat the person wrote in is theirs and is never removed: when its turn comes it is kept, and from then on it is not counted and no longer carries `scheduled_by` |
| `next_run` | the next planned run; absent while the schedule is off |
| `last_run` | absent before the first. `status` is `ok`, `failed` (the prompt was not taken, the assistant's process died, the model's request failed, or the server restarted during the run), `timeout` (no answer within the run timeout, 15 minutes by default: the run was stopped) or `skipped` (not started: a daily cap of the server was reached, or the time was missed by a day or more). `chat` is the chat the run made (absent when it did not get that far; the chat may have been deleted since). `error` says why, in words, for every status but `ok` |
| `failures` | failed and timed-out runs in a row; an `ok` run sets it to 0, a `skipped` one leaves it |
| `running` | a run of this schedule is in flight or waits for its turn (runs are made one at a time, over all bots) |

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
| `GET /api/schedules` | the same for all bots (each schedule has `bot` and `bot_name`) |
| `POST /api/bots/{bot}/schedules` | `{"title","prompt","rule","enabled","keep"}` → 201 with the schedule. `prompt` and `rule` are required; `enabled` defaults to true, `keep` to 30. 400 `bad_request` with a sentence that names the fix for a rule that cannot be read, and for the 21st schedule of a bot |
| `PUT /api/bots/{bot}/schedules/{id}` | the fields to change, same names → the schedule. A field that is not sent stays. A `rule` that differs from the stored one, or `enabled` going from false to true, plans the schedule anew from now and sets `failures` to 0; other edits leave `next_run` and `failures` as they are. That includes a `rule` equal to the stored one (after the spellings above are evened out) and `enabled: true` on a schedule that is on: a client may send the whole form back. `{"enabled":false}` switches it off |
| `DELETE /api/bots/{bot}/schedules/{id}` | `{"ok":true}`. The chats its runs made stay |
| `POST /api/bots/{bot}/schedules/{id}/run` | run it now, on or off, outside the plan (`next_run` does not move) → 202 with the schedule, `running: true`. The answer does not wait for the run: poll the list until `running` is false and read `last_run`. 409 `busy` when it is already running or waiting |

An unknown schedule, or one of another bot, is 404 `not_found`.

What the server guarantees: a run that had started when the server
stopped is recorded as `failed` and never made again; after the server
was away, a schedule runs at most once for all the times it missed,
and not at all for a time missed by 24 hours or more (`skipped`); a
run counts against the day's caps like any chat, and at a cap it is
`skipped` rather than started.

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
model and counts against the same caps. Only for a bot that exists:
create the bot first.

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

## Deep research, and files the bot wrote

`/deepresearch <question>` is a prompt template like `/research`: the
client sends it as a prompt, and it needs a bot with `web`. The run
that follows plans sub-questions, searches, reads pages, takes a note
after each, writes a report and answers with a short summary that
names the report. It can take many minutes. What a client sees:

- tool calls: `web_search` (`{"query"}`), `web_fetch` (`{"url"}`, and
  optionally `"max_chars"`), `research_note` (`{"text"}`: the bot's own
  note on the page it just read; show it like any tool call), and at
  the end `write` (`{"path","content"}`) for the report;
- the status line `assistants`: `Searching source 3 of 25: …` and
  `Reading source 7 of 25: example.org`, each for as long as that
  tool call runs. A run may use a fixed number
  of sources (25 unless the server says otherwise; every search and
  every page counts); when they are used up, the tools answer "Source
  limit reached: write the report now." and the run goes on to the
  report. The report must rest on pages that were read: until three
  were fetched (fewer when the cap is under six: half of it), the
  `write` of the report is a failed tool call ("You have read 0 pages.
  Read at least 3 before the report: …") and the run goes on reading.
  A page that could not be fetched is a failed `web_fetch` and no
  source; the result of one that was read has
  `"details":{"url":"…","source":3}`, its number in the report;
- two files in the bot's home: `bots/<bot id>/research/<topic>-notes.md`
  (the notes, with the address of every page read) and
  `bots/<bot id>/research/<date>-<topic>.md` (the report, in Markdown,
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
`{"id","path","url","title","created","expires","bot","bot_name","chat","messages","photos"}`.
`bot_name` is the bot's name as it is now (as it was when the share was
made, for a bot that is gone), so that a list over all bots can say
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
| `GET /s/{id}/data.json` | `{"title","created","bot_name","messages":[{"role","text","model","photos":[n,…]}]}`: user and assistant text only. No tool calls, no thinking, no file paths, no ids of the chat or bot |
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

## Uploads, models, files, skills

| Route | |
|---|---|
| `POST /api/uploads` | multipart field `file`, up to 25 MB (more: 413 `too_large`) → 201 `{"id","name","kind","mime","size"}`. With `?chat=<id>` the file is for that [temporary chat](#temporary-chats) and kept with it (404 when the id is not a live temporary chat: `temporary_ended` or `not_found`); `kind` is `image`, `text`, `document` (PDF, docx, …: converted to text for the bot; `"extracted":false` when no text was found, usually a scan) or `file` |
| `GET /api/uploads/{id}` | the file: an image with its type, anything else as a download; immutable (a temporary chat's: `no-store`, and 404 once the chat has ended) |
| `GET /api/models` | `{"models":[{"id","name","provider","vision","reasoning","simulated","available","reason","context_window","web_builtin"}]}`. A model without `vision` gets no image: the bot is told it cannot see it, so warn before sending. `available: false`: the server has no key for the provider. `simulated`: paced like a Mac Studio, slow on purpose. |
| `GET /api/settings` | `{"editor_keys":"standard","sidebar_hidden":false,"theme":"system"}`: the person's preferences, kept on the server so that they follow to every client, browser and address |
| `PUT /api/settings` | the fields to change, for example `{"editor_keys":"vi"}` → the settings as they are now; a field that is not sent stays. 400 for an `editor_keys` that is not `standard`, `vi` or `helix` |
| `GET /api/files?path=` | the agent's home: a directory as `{"path","entries":[{"name","dir","size","modified"}]}`, a file as a download. With `&inline=image` a file that is a PNG, JPEG, GIF or WebP by its content (up to 20 MB) is served with its type for display; anything else is 415 `not_image`. An SVG is never served inline: clients fetch its text and draw it themselves |
| `GET /api/skills`, `GET /api/prompts` | `{"skills":[{"name","content"}]}`, `{"prompts":[…]}` |
| `PUT /api/skills/{name}`, `PUT /api/prompts/{name}` | `{"content"}` |
| `DELETE /api/skills/{name}`, `DELETE /api/prompts/{name}` | |

Settings: every client reads them after sign-in and writes a setting
when the user changes it. `editor_keys` is the key set of the text
boxes (the message box; in the web UI the other editors too). A client
may keep a copy to start with (the web UI does, per browser) and may
let a local configuration win for its machine (the terminal client's
`editor_keys` in its config file), but the server's value is the one
that is shared. `sidebar_hidden` is the web UI's: its side panel with
bots and chats is folded away on a wide screen. `theme` is `system`
(follow the device), `light` or `dark`; 400 for another word.
