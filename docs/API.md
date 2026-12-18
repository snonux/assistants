# assistants API, level 1

One API for the web UI, the Android app and the terminal client. JSON
everywhere.

`GET /api/info` says what the client talks to and whether it can work:

```json
{"name":"assistants","api":1,"version":"0.2.0",
 "ready":true,
 "providers":{"ollama":true,"openrouter":false},
 "usage":{"day":"2026-12-18","requests":212,"tokens":4100000},
 "limits":{"requests":3000,"tokens":30000000},
 "resets_at":"2026-12-19T00:00:00Z"}
```

`GET /healthz` answers `ok` without credentials: the server is up
(behind a reverse proxy with its own login it is the proxy that answers
first).

A client checks `api` before it uses something added in a later level.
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
does not answer), `stopped`, `process_died`, `failed`. Wrong passwords
are throttled per source: after ten in a row the next guesses are
refused with 401 for a few seconds each, the right one too. The 401 of a
reverse proxy's basic auth has no JSON body and a `WWW-Authenticate`
header: that is how a client tells the two doors apart.

## Bots

A bot: `{"id","name","persona","model","thinking","web","skills":[…],"disabled_tools":[…],"accent":"#rrggbb","created","avatar_version"}`.
`model` is `provider/id`. `thinking` is `off|minimal|low|medium|high`.

| Route | |
|---|---|
| `GET /api/bots` | `{"bots":[…]}`, oldest first; each with `chats`, `running` (chats answering now), `last_active`, `last_preview`, `last_role`, `last_chat` |
| `GET /api/bots/{bot}/commands` | `{"commands":[{"name","description","argument_hint","source"}]}`: the slash commands, read from files (no process starts) |
| `POST /api/bots` | create; only `name` is required |
| `GET /api/bots/{bot}` | one bot |
| `PATCH /api/bots/{bot}` | change the fields sent |
| `DELETE /api/bots/{bot}` | move the bot, its chats and memory to the trash |
| `POST /api/bots/{bot}/duplicate` | copy profile and avatar (not chats or memory) |
| `GET /api/bots/{bot}/avatar` | PNG, or the logo SVG for a bot without a picture (`avatar_version` 0: a client may draw the initial on `accent` instead); `ETag` is `avatar_version` |
| `PUT /api/bots/{bot}/avatar` | body: a PNG, JPEG, GIF or WebP up to 8 MB; stored as 256×256 PNG |
| `GET /api/bots/{bot}/memory` | `{"files":[{"name":"MEMORY.md","content":"…","version":"…"},{"name":"memory/x.md",…}]}` |
| `PUT /api/bots/{bot}/memory` | `{"name","content","if"}` → `{"ok":true,"version":"…"}`; an empty topic file is deleted. `if` is the `version` the editor loaded (`"new"` for a file it believes does not exist): the bot writes these files too, and when the file has changed since, the answer is 409 `conflict` and nothing is written. Reload, show both texts, save again; `?force` (or no `if`) overwrites. |
| `GET /api/bots/{bot}/search?q=` | `{"hits":[{"chat_id","chat_name","entry_id","role","when","snippet"}]}` |

A profile edit reaches a chat when its pi process next starts: at once
for idle chats, after the run for a chat that is answering. A changed
`model` applies to new chats; an existing chat keeps its model until it
is switched (`PUT …/model` or `/model`).

## Chats

A chat is a pi session. Info: `{"id","name","created","modified","preview","last_preview","last_role","messages","model"}`;
in lists also `running` and `run_started`.

A chat appears in the list with its first message. Clients keep "new
chat" as a draft of their own and create the chat when the user sends.

| Route | |
|---|---|
| `GET /api/bots/{bot}/chats` | `{"chats":[…]}`, newest first |
| `POST /api/bots/{bot}/chats` | create an empty chat, returns its info |
| `GET /api/bots/{bot}/chats/{chat}` | info |
| `PATCH /api/bots/{bot}/chats/{chat}` | `{"name"}` |
| `DELETE /api/bots/{bot}/chats/{chat}` | move to the trash |
| `POST /api/bots/{bot}/chats/{chat}/restore` | take it back out (undo) |
| `GET /api/bots/{bot}/chats/{chat}/messages` | info plus `"entries"` |
| `PUT /api/bots/{bot}/chats/{chat}/model` | `{"model":"provider/id"}`; 409 while answering, 400 for a model not written that way |
| `GET /api/bots/{bot}/chats/{chat}/commands` | the commands as the chat's pi reports them (starts it); use the bot's list for autocomplete |

An entry: `{"id","type","timestamp","message"}`. `type` is `message`
(the `message` is a pi message: role `user`, `assistant`, `toolResult`,
`bashExecution`, …), `custom_message`, or `compaction` (with `summary`).
System messages are left out. Message shapes are pi's (see pi's
`docs/message-types.md`), with two changes, in history and in events
alike:

- Image blocks carry no data: `{"type":"image","mimeType":"…","omitted":true}`.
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

   - `message_update` carries the delta only, never the whole message
     so far; `message_end` carries the whole message.
   - `message_start` and `message_end` of a **user** message carry
     `"client_id"` when its sender gave one. Match a pending bubble by
     it, not by text: a prompt template arrives expanded, and
     attachments are moved out of the text into `attachments`.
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
   | `{"type":"queue_cleared","steering":[…],"followUp":[…]}` | stop removed these queued messages; their author puts them back in the composer |
   | `{"type":"dialog_closed","id":"…"}` | another client answered this dialog |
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

Remember the last `seq` and the `epoch` and pass both to reconnect.

The client sends:

| Message | |
|---|---|
| `{"type":"prompt","client_id":"uuid","text":"…","attachments":["id",…],"follow_up":false}` | A message. While a run is in flight it is queued and steers the run (delivered after the current tool calls), or waits for the run's end with `follow_up: true`. The same `client_id` sent again (after a lost connection) is acked again, not run again. |
| `{"type":"abort"}` | Stop: the run ends and the queue is cleared. A prompt of this chat that is still on its way is cancelled (`code: stopped`). |
| `{"type":"dialog","id":"…","value":"…"}` | answer an `extension_ui_request` of method `select`, `input` or `editor`; `"confirmed":bool` for `confirm`; `"cancelled":true` to dismiss |
| `{"type":"ping"}` | |

Dialogs are cancelled when the last client disconnects; a dialog that
is no longer open answers with an error notice (without `client_id`:
a dialog answer has none).

Slash commands are prompts. `/compact`, `/model provider/id` and
`/name title` are run by the server (`builtin`); `/new` is the client's
(a new draft), and so is `/clear` (delete the current chat, which moves
it to the trash, then a new draft; offer `restore` as undo). Everything else in the command list is a prompt template
(`/remember`, `/memory`, `/bots`, `/nutrition`, `/research`), a skill
(`/skill:name`) or an extension command (`/macsim`).

A status line comes as `extension_ui_request` with `method: "setStatus"`,
`statusKey` and `statusText` (empty: cleared). The simulated models
report their pacing there (key `mac-studio-sim`), for example
`prefill ~24s`.

## Uploads, models, files, skills

| Route | |
|---|---|
| `POST /api/uploads` | multipart field `file`, up to 25 MB (more: 413 `too_large`) → `{"id","name","kind","mime","size"}`; `kind` is `image`, `text`, `document` (PDF, docx, …: converted to text for the bot; `"extracted":false` when no text was found, usually a scan) or `file` |
| `GET /api/uploads/{id}` | the file: an image with its type, anything else as a download; immutable |
| `GET /api/models` | `{"models":[{"id","name","provider","vision","reasoning","simulated","available","reason","context_window","web_builtin"}]}`. A model without `vision` gets no image: the bot is told it cannot see it, so warn before sending. `available: false`: the server has no key for the provider. `simulated`: paced like a Mac Studio, slow on purpose. |
| `GET /api/files?path=` | the agent's home: a directory as `{"path","entries":[{"name","dir","size","modified"}]}`, a file as a download |
| `GET /api/skills`, `GET /api/prompts` | `{"skills":[{"name","content"}]}`, `{"prompts":[…]}` |
| `PUT /api/skills/{name}`, `PUT /api/prompts/{name}` | `{"content"}` |
| `DELETE /api/skills/{name}`, `DELETE /api/prompts/{name}` | |
