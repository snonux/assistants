# The web UI

Open the server's address and sign in with the password. Everything
below works the same in the other clients where they have it; the
commands themselves are in [commands.md](commands.md).

Open the server's address and sign in with the password. Bots on
the left, their chats below, the conversation on the right; on a phone
one pane at a time. Attach files by button, paste or drag and drop; type
`/` for commands. A message sent while the bot answers is queued; Stop
ends the run and gives queued text back. A failed upload can be tried
again on its chip. Where the browser has speech recognition (Chrome,
Edge, Safari), a microphone button dictates into the message box; the
browser does the recognising, not this server. Under a message of yours
are its buttons: copy it, ask it again, or edit it. Editing never
rewrites a chat: the message comes back into the box, what followed it
is dimmed, and when you send it, it goes on in a branch, a new chat that
ends before the original ("Branched from …" at the top links to the chat
it came from). Until then nothing is made, and Esc or Cancel gives back
what the box held. Up in the empty message box marks your last message;
Up and Down go through the others, Enter edits the marked one. Asking the
last question again sends it once more; an older one is asked in a
branch.

A chat that has branches says so at the top ("3 branches"). The button,
"Branches of this chat…" in the chat's menu, and `/branches` open the
tree: every chat of it below the one it left, each with the message it
goes its own way with, since their names are alike. A click, or the
arrows and Enter, go there. A deleted chat keeps its place in the tree
while it has branches.

## Switching servers

Use the **Switch server** globe next to the sidebar menu, or the
**Switch server** button on the sign-in or connection error screen.
Enter the primary and secondary servers' addresses, including the scheme and
port if needed. Use trusted HTTPS addresses. **Save** records them
without leaving the page. **Open primary** or **Open secondary** saves
the settings and opens the selected site at its home page.

Each site has separate browser storage. Set up both sites once and
bookmark them so you can also open the secondary if the primary page
cannot load. Sign in with the same password on each. The app leaves
the old chat and session cookie on the original site. It never switches
automatically. Only switch after the operator has made the other server
the sole writer.

## While it works

While an answer is being written, its worklog stands open: one line per
step (what it searched, which page it read, the notes it took), each as
it happens. When the answer is complete the steps fold into one line,
"Searched the web 4 times · read 9 pages · took 9 notes", which a click
opens again. Under them a line says what goes on right now, with the
size of a long file while it is written ("Writing… 4200 characters").

## Pictures

An SVG document in an answer's code block is shown as a
picture, with its source, an SVG and a PNG download under it. It is
drawn as an image, never as part of the page, and a document that is
too large or declares entities stays code. Pictures a tool made in the
bot's home appear under its tool line. A bot whose profile has "May
generate pictures" on makes a picture when asked for one ("Made a
picture", while it works "Making a picture…"); the switch cannot be
moved on a server that makes no pictures. A click on any picture, a
photo of a message, a generated one or an SVG, opens it large over the
page (Esc or a click closes it; a button downloads the file, a JPEG as
`.jpg`). Next to "Change picture" in the bot editor, "Generate
picture…" makes a profile picture from a prompt, suggested from the
bot's name and persona: Generate, look at the preview, try again or
use it. The usage line counts the day's pictures ("3 of 20 pictures").

## Scheduled tasks

`/tasks` in a chat (also `/scheduled`, `/cron`), or
"Scheduled tasks" in a chat's menu and in the bot editor, lists the
bot's tasks, with a switch to those of all bots (`/tasks all`, or the
link in the side panel's foot). A task is a message the bot is sent daily at a
time, on chosen days of the week, every N hours or once; clock times
are in the server's time zone, which the page names. Each task shows
its rule, the next run, "Watch it work" while it runs, how the last run
went with a link to its chat, a switch, "Run now", Edit and Delete; one the server switched off says
why ("Switched off after three failures", "Done"). Every run is a new
chat: it has a small clock in the chat list and "From the scheduled
task …" under its head. A task runs with the model its bot has at that
time, unless its editor names one ("Bot's default (currently …)" is the
first entry); when that model is gone from the server the run fails
and says so, rather than answering with another. "Past runs" lists the
last 50 runs of a task: when, how it went, the model, how long it
took, and the chat. A run that was missed while the server was off is
asked about in the bot's chats; reply `run missed` there, and the page
goes to the chat of the run when it starts.

In the task editor, turn on **Deep research** for a report with sources.
The bot needs web access. **Thinking** sets a separate level for this
task. Choose **High** for more reasoning or **Bot’s default** to follow
the bot’s settings. Changing either option keeps the next run time.

## Files and deep research

A file the bot wrote for you (a report, a
list) is a chip under its answer; it opens in the bot's files page,
Markdown rendered, with a download. The back arrow returns to the
chat you opened it from, including after a visit to **All files**.
When you open Files from the bot editor, the arrow returns there. `/deepresearch <question>` (also a suggestion in an empty
chat of a bot with web access) reads many pages and writes such a
report; the status line says which source it is at.

## Reading aloud

Where the browser has speech synthesis, every answer
has a speaker button (again, or Esc, stops it), and "Read answers
aloud" in the side panel reads each answer as it is written, sentence
by sentence; "Voice" beside it picks the voice and the speed. These are
choices of the browser they are made in. Code is not read out ("code
block"), nor are addresses.

## The chat's menu

The dots in the head export the chat as Markdown,
with or without what the tools did, prints it (the browser's print
dialog saves a PDF: the conversation alone, without the page around
it), and shares it. Sharing makes a public, read-only link to a copy of
an answer with its question, or of the whole chat, for a time you
choose; "Shared links" in the side panel lists them and revokes them.
(Only where the server has shares on.)

## Unread

A chat with an answer you have not seen has a dot in the
list, its bot too, and the tab's title starts with their number.
Opening the chat marks it read, in every client. Opening a bot with such
chats opens the most recent of them, however old it is. The usage line under
the lists shows today's cost where the providers report it.

`/clear` starts the conversation over with an empty context (the old
chat goes to the trash; Undo brings it back and opens it again). Picking another model in
a chat that has messages asks whether to continue with it or to start
fresh: fresh is a new chat with an empty context, and the earlier
messages stay on screen above a line, so they can still be copied. All
three clients do both.

## Temporary chats

The head of every chat has the switch "Saved | Temporary". It says what
the chat is, and goes to the other kind: "Temporary" to the bot's open
temporary chat, or into a new one (what stands in the message box of a
new chat goes along), "Saved" back to the saved chat that was open
before. The temporary chat stays open meanwhile, and the side panel
lists the open ones above the bot's saved chats, under "Temporary · not
saved", with the time each has left. `/temp` and `/saved` do the same,
and Ctrl+Shift+L or "New temporary chat" in the chat's menu always
start a new one.

A temporary chat is not kept: it is among no saved chats and in no
search, and the server removes it, with the files sent in it, when it
ends. A line under the
dashed head says so for as long as it is open, "Temporary chat · Not
saved on this server. Still sent to the model provider.", with the time
it has left (60 minutes after the last thing said, unless the server is
set otherwise) and "End now". It cannot be shared or branched, so only
its last question can be asked again; the menu still exports it as
Markdown and prints it, which is how you keep one yourself. `/clear`
ends it and opens a new temporary chat, without an Undo. When it has
ended, here or on another device, the message box gives way to the
server's sentence, "New temporary chat" and "Back to chats". The
browser keeps nothing of it either: no draft text, and its id only in
the address, so a reload shows it again while it lives. Where the
server makes no temporary chats right now, "Temporary" is greyed and a
click says why.

## Who answered, and how fast

Under each answer a quiet line names the
model that gave it (a chat's model can be switched), its speed in
tokens per second, the time to the first token and how fast the prompt
was read; the chat's head (the status line in the terminal) shows how
full the context is, as `12.3k / 128k (10%)`. The server measures, so
all clients show the same. The first token waits for the network and
the provider too: the prompt speed is a lower bound. An answer loaded
from the history has its tokens per second over the whole request and
no first-token time.

## Group chat

"Group chat" at the top of the sidebar (or `/group`) opens the room with
all bots. Messages stand close together: a name and a time once, and
under it what the same sender adds within five minutes. Enter sends,
Shift+Enter is a new line, a click on an `@name` addresses that bot. The
gear opens the settings (docs/API.md, "Group chat"); each change is saved
at once and holds for all clients.

## Sidebar

On a wide screen the button at the left of the head, or
Ctrl+\, hides the list of bots and chats and shows it again; this too
is kept on the server.

The lists and the group chat change at once with what happens in other
windows and on other devices. With a server that is away, or older, they
are read every few seconds.

## Keys

`?` (outside a text box) lists them: Ctrl+Shift+O starts a new
chat, Ctrl+Shift+L a temporary one, Ctrl+K goes to the search of the bot's chats, Ctrl+\ folds the
sidebar, `/` goes to the message box and Esc stops the answer.

## Thinking

Next to the model in the chat's head is the thinking level
of this chat, for models that reason; `/thinking low` (or `/effort`)
does the same and completes its levels. A change leaves a quiet line in
the conversation ("Thinking: low"). The bot's own level, which new chats
start with, is in its profile.

## Menu and commands

The sidebar holds the bots, the open bot's chats
with their search, and "New chat". Everything else is in the menu at
its top (☰), in three groups (This bot, All bots, App), each entry with
its slash command and its shortcut; the arrow keys, Home, End and a
letter move in it, Escape closes it. Every entry is also a command of
the message box: `/settings`, `/newbot`, `/theme`, `/keys vi`, `/help`
for all of them ([commands.md](commands.md)). `?` opens the same help with
the keyboard shortcuts first; type to search commands and shortcuts
together.

## Budget and theme

The sidebar's foot shows today's requests and
tokens against the day's caps, in amber from 80 % of either. `/theme`
(or "Theme…" in the menu) chooses the colours: System, Light, Dark, or
one of the named themes (Solarized, Cyber, Retro Future, Paper, …),
with a preview while you move through the list. The choice is kept on
the server like the editor keys (the browser keeps a copy to start
with, so the page does not flash in the other theme).

## Editor keys

`/keys` (or "Editor keys…" in the menu) has a choice of Standard, Vi or Helix
keys for the message box and the persona, memory, skill and prompt
editors. The choice is kept on the server, so it is the same in every
browser and device after signing in (the browser keeps a copy to start
with). The box starts in insert mode and
returns to it after sending; Esc leaves insert mode, Enter sends from
normal mode too, and an indicator shows the mode and a pending count.
Undo, redo and one register (also copied to the clipboard) are its own.

- Vi: `h j k l w b e W B E 0 ^ $ gg G f t F T ;` with counts; `i a I A o O`,
  `x X D dd d`, `s S C cc c`, `yy Y y`, `p P`, `r J ~ u Ctrl-r .`;
  objects `iw aw i" a" i( a( i[ a[ i{ a{`; visual `v V` with `d x y c s`.
- Helix: `h j k l w b e W B E f t F T gh gl gs gg ge x % ; Alt-;` select,
  `v` extends; `i a I A o O d D c y p P r u U J ~`; `mi` `ma` with `( [ { " ' w`.

## Sync and timeline

After signing in, open **Switch server** and choose **Sync and timeline**.
Inspect recent local events. On the coordinator, choose **Sync now** or
review a conflict. Read both versions and any draft before confirming
a choice. [Synchronization](synchronization.md) is optional.

A red banner above both panes stays visible while conflicting items are
paused. Select it to open the sync screen. Resolve conflicts on the
coordinator. The banner clears after a successful refresh reports none.

### Delete a saved message

Use the trash icon under your message or an answer and confirm. Wait for
the answer to finish first. Reopen the chat if two live messages look
identical. Deleting a message also removes its associated tool results.
Later replies, shared copies and other branches stay. The change reaches
the other server through session sync.
