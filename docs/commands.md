# Slash commands and themes

Everything the menus of a client reach can be typed into the message
box as a slash command, with the same names in the web UI, the
terminal client and the Android app. The list lives once, in
`testdata/commands.json`; each client's table is checked against it by
a test, and so is this page (`internal/tui/commands_test.go`).

- Typing `/` lists the commands and filters while you type; `/help`
  lists all of them with one line each (`/help word` searches).
- The help is searched by typing, and one search covers all of it: the
  commands with their other names and lines, and in the web UI and the
  terminal client the bot's own commands and the keyboard shortcuts too.
  It forgives typing mistakes (`shedule`), missing letters (`kbd`) and
  words written as one (`newchat`); every word typed has to be found, and
  the best match comes first. The rules are the same in the three clients
  and tested against `testdata/help_search.json`.
- A command without its argument opens the list to pick from: `/model`,
  `/bot`, `/theme`, `/keys`.
- A command the server cannot serve (too old, or the feature is
  switched off) is listed all the same and says why.
- The clients run these commands themselves; they are never sent to the
  bot. `/model <id>` and `/effort <level>` are set by the server.
  Anything else that starts with `/` is one of the bot's own commands
  (its prompts and skills: `/remember`, `/deepresearch`, …).
- In the web UI the same entries are in the menu at the top of the
  sidebar (☰), grouped as below, each with its command and shortcut.

## This chat

| Command | What it does | Clients |
|---|---|---|
| `/new` | Start a new chat | all |
| `/temp` | Start a temporary chat: nothing of it is kept on the server — needs API level 4, temporary chats available | all |
| `/saved` | Back to this bot's saved chats, out of a temporary one (which stays open) (also `/kept`) — needs API level 4 | all |
| `/branches` | The tree of this chat's branches: go to any of them (also `/tree`) — needs API level 2, a server that knows the tree | all |
| `/clear` | Delete this chat and start a fresh one (it can be brought back) (also `/delete`) | all |
| `/rename [name]` | Give this chat another name | all |
| `/model [provider/id]` | The model of this chat; without one, the list to pick from | all |
| `/effort [off\|minimal\|low\|medium\|high]` | How much the model reasons in this chat (also `/thinking`) | all |
| `/search [words]` | Search the chats of this bot | all |
| `/export` | Save this chat as Markdown — needs API level 2 | all |
| `/share` | A public link to this chat — needs API level 2, share links switched on | all |

## This bot

| Command | What it does | Clients |
|---|---|---|
| `/settings` | The settings of this bot: name, persona, model, picture, skills | all |
| `/mem` | What this bot remembers: read and edit its memory | all |
| `/tasks [all]` | Scheduled tasks of this bot (all: of every bot) (also `/schedules`, `/scheduled`, `/cron`) — needs API level 3 | all |
| `/browser [on\|off]` | The browser of this bot: on or off, what it may send without asking, its saved logins — needs API level 6, a server with a browser | all |
| `/files` | The files the bots have written | all |

## All bots

| Command | What it does | Clients |
|---|---|---|
| `/bot [name]` | Switch to another bot; without a name, the list | all |
| `/newbot [name]` | Create a bot | all |
| `/group` | The group chat: one room with all bots — needs a server with the group chat | all |
| `/skills` | The skills: what the bots know how to do | all |
| `/prompts` | The prompts: the bots' own slash commands | all |
| `/shares` | The public links, to open or revoke them — needs API level 2, share links switched on | all |
| `/vault` | Saved logins: the sites the bots may sign in to (also `/logins`) — needs API level 6, a server with a vault | all |
| `/temps` | The temporary chats that are open: go back to one, or end it — needs API level 4 | all |
| `/usage` | Today's requests, tokens, cost and pictures against the limits | all |

## App

| Command | What it does | Clients |
|---|---|---|
| `/keys [standard\|vi\|helix]` | The editor keys of the message box | all |
| `/theme [name]` | The colours of this app; without a name, the list with a preview | all |
| `/speak [on\|off]` | Read answers aloud | all |
| `/sidebar` | Hide or show the list of bots and chats | all |
| `/shortcuts` | The keyboard shortcuts | Web, Terminal |
| `/server` | The server this app talks to | Android |
| `/logout` | Sign out on this device | all |
| `/about` | The version of this app and of the server | all |
| `/help [word]` | All commands, with one line each | all |

## Terminal client

| Command | What it does | Clients |
|---|---|---|
| `/end` | End this temporary chat now | Terminal |
| `/undo` | Bring back the chat that was cleared | Terminal |
| `/edit` | Edit a message you sent, in a branch | Terminal |
| `/editor` | Write the message in $EDITOR | Terminal |
| `/lcd [path\|-]` | Show or change the local working directory | Terminal |
| `/workspace [path\|status\|off]` | Manage laptop file access for this chat | Terminal |
| `/attach <path>` | Attach a file | Terminal |
| `/later <text>` | Send after the answer in flight | Terminal |
| `/retry` | Send again what failed or got no answer | Terminal |
| `/discard` | Drop the message that was not sent | Terminal |
| `/copy` | Choose a message, code block or link to copy | Terminal |
| `/open [n]` | Show a picture of this chat in the viewer | Terminal |
| `/save [file] [n] [path]` | Write a picture or a file of this chat to disk | Terminal |
| `/view [n]` | Read a file an answer wrote | Terminal |
| `/quit` | Leave the terminal client (also `/exit`) | Terminal |

Where the clients differ: `/sidebar` on the phone opens the drawer of
the bot's chats; `/server` exists only in the Android app (the other
clients are given their server when they start); `/shortcuts` only
where there is a keyboard. The terminal client keeps its older forms
too (`/bot edit | new | duplicate | delete | avatar`, `/temp list`,
`/schedules`).

## Themes

`/theme` opens the list with a live preview (Escape, or Cancel on the
phone, puts back what was worn); `/theme <name>` sets one. The themes
and their colours are the same in all three clients, from
`testdata/themes.json`; a test in each client holds its table to that
file and checks every theme for WCAG AA contrast.

| Name | `/theme …` | Kind |
|---|---|---|
| Light | `light` | light |
| Dark | `dark` | dark |
| Solarized Light | `solarized-light` | light |
| Solarized Dark | `solarized-dark` | dark |
| Cyber | `cyber` | dark |
| Retro Future | `retro-future` | dark |
| Terminal Green | `terminal-green` | dark |
| Amber CRT | `amber-crt` | dark |
| Polar | `polar` | dark |
| Ember | `ember` | dark |
| Paper | `paper` | light |
| High Contrast Light | `high-contrast-light` | light |
| High Contrast Dark | `high-contrast-dark` | dark |
| Midnight | `midnight` | dark |

**System** follows the light or dark setting of the device, and you
choose which theme it wears for each: `/theme system paper midnight`
(a light and a dark theme, in any order), or the two rows under
"System" in the list. Light and Dark are the looks the clients always
had.

Where the choice is kept:

- **Web UI and Android**: with the account, on the server
  (`/api/settings`: `theme`, `theme_light`, `theme_dark`), the way the
  editor keys are. Choose Cyber in the browser and the phone wears it
  too. Each keeps a local copy for the first paint and for a server
  that is older than 0.5.0, which knows only light, dark and system: a
  named theme then stays on that device.
- **Terminal client**: on the machine, in `config.toml` (`theme`,
  `theme_light`, `theme_dark`), not with the account: what suits a
  browser says nothing about a terminal, whose own colours are the
  default here. With `system` and the two defaults the client looks
  exactly as before (the terminal's colours); any other choice paints
  the whole screen, in true colour where the terminal has it and in the
  nearest of 256 colours otherwise. `NO_COLOR` switches all of it off.

The public share page keeps its own neutral look whatever the theme.
