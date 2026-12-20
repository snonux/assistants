# Bots, memory, skills and models

A bot's profile (name, persona, model, tools, skills, colour, picture)
is edited in the web UI or the Android app. Its memory is plain Markdown
in its own directory: `MEMORY.md` is an index it reads before every
answer, `memory/*.md` are topic files it opens when they matter. You can
read and edit all of it under "What … remembers".

Skills (`agent/skills/`) teach a bot a procedure and are switched on per
bot: `nutrition`, `research`, `bots` (asking the other bots). Prompts
(`agent/prompts/`) are the slash commands: `/remember`, `/memory`,
`/bots`, `/nutrition`, `/research`, `/deepresearch`. Both can be edited
in the web UI; your own survive upgrades, and built-in ones you have
not touched are updated with the image. The `mcp` skill enables calls to the
[synthetic MCP fixture](mcp.md) when the server has it enabled.

The [Oura skill](OURA-INTEGRATION.md) lets any bot you enable read the
owner’s activity, workouts and health summaries. Readings can enter chat
history and go to the bot’s model provider. OAuth credentials stay on
the server.

`/deepresearch <question>` reads pages, keeps notes and writes a
report. `/deepresearch --depth N <question>` asks for N pages; without
`--depth` the run still asks for three. N is held to half the source
cap (`ASSISTANTS_RESEARCH_SOURCES`, chart `research.maxSources`),
because the other half of that cap is searches. Local and simulated
models follow that page count.

## Models

`agent/pi/models.json` lists the models; every model selector says
where a model is hosted, in the row and for the chosen one ("gemma4
31B · Ollama API", "… · OpenRouter API, paced like a Mac Studio M5 Max
64GB" for a simulated one), and shows which see
images, which think, and which have no API key on this server. The
server makes those words (`host` in `GET /api/models`), so a further
host needs no change in a client. A model
without vision is told that it cannot see an attached picture, instead
of guessing.

The `mac-studio-sim/…` models are the same cloud models paced like a Mac
Studio M5 Max with 64 GB running them locally: a wait before the first
token that grows with the conversation, then about 35 tokens per second.
They are for finding out what local hardware would feel like before
buying it. `/macsim` in a chat shows and changes the pacing.

## Read-only Proton Mail

Enable the `mail` skill on each bot that may read the owner's mailbox.
Open a new chat after enabling it. Disabling it blocks subsequent tool calls
in existing chats too. Ask for unread counts, recent mail, a sender or
subject search, or the text of a specific message. A grant covers all
selectable folders. There is no send, delete, move or mark-read operation.

The model provider receives the returned mail. Normal chats can retain
it, and bots with the `bots` skill can read saved conversations. Use a
temporary chat to avoid retaining the conversation on the server.

Set `ASSISTANTS_MAIL_CONFIG` on the **server container only** from a
Secret. It contains one JSON object with `host`, integer `port` (default
1143), `user`, `password` (the Bridge-generated IMAP password) and
`certificate` (the single pinned Bridge PEM certificate including newlines).
For Helm, add a server `env` entry using `valueFrom.secretKeyRef`.
Allow the pod to reach the Bridge IMAP port. After credential or certificate
rotation, update the Secret and restart the server. Keep this configuration
out of the agent, shared volumes, git and chat.

The server uses Python 3's standard library (included in the image),
STARTTLS, read-only mailbox selection and BODY.PEEK. Search returns up to
20 headers. Reading fetches at most the first 128 KiB and returns up to
12,000 characters of plain text or text extracted from HTML. Large or
attachment-heavy messages can have incomplete or missing text.

## Sending Proton Mail

Sending requires a separate `mail-send` skill and server opt-in with
`ASSISTANTS_MAIL_SEND=1`. The server uses the same pinned certificate and
account as above. Configure `smtp_port` in the same JSON object if the
Bridge STARTTLS port differs from 1025. Allow access to that port and
enable the browser service for its approval registry.

Each plain-text message has one recipient. Review the full email and
choose Send within two minutes. No browser allowlist, prior approval or
scheduled job can authorize submission. Cancelling or ignoring the prompt
leaves the message unsent. If submission is uncertain, check Sent before
requesting a new attempt.
