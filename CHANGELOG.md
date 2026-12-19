# Changelog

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
