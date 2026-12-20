# The browser daemon

`assistants-browserd` is the headless browser of the bots. This document
is the contract between the server (`assistantsd`) and the daemon, and
the place where its limits are written down. It is an internal
contract: the clients never talk to the daemon, so nothing of this is
in `API.md`.

## Where it runs

In its own pod, with its own image (`image/browser.Dockerfile`), its
own NetworkPolicy (internet only) and no secret but its own token. Not
in the agent container and not as a sidecar: both share loopback with
the server, so a web page could reach the model proxy.

- **One Chromium per bot.** Every bot has a browser process of its own
  (`headless_shell` from Fedora's `chromium-headless`), started on the
  bot's first `open` and spoken to over a private pipe
  (`--remote-debugging-pipe`; no DevTools port is opened). Its alone
  are: the process group, the profile (`--user-data-dir`, a fresh
  directory per start, deleted when the process stops), the scratch of
  its chats' downloads and uploads, and the filtering proxy listener it
  is started with. Inside it every chat has its own BrowserContext, as
  before. "One browser per bot" below says what this gives and what
  not.
- **Lifetime.** A bot's Chromium is stopped when the bot has had no
  chat context for `ASSISTANTS_BROWSER_RECYCLE_MINUTES`, when the
  server closes it after deleting the bot (`DELETE /v1/bots/{bot}`),
  and when the limits need its place (see "Lifetimes and caps"). At
  startup and every 30 seconds the server checks the daemon's bot list
  and retries closing browsers whose profiles are gone. A Chromium that
  dies (a crash, the OOM killer) is noticed: its bot's chats are told
  on their next call, the next `open` starts a new one, and no other
  bot's browser is touched.
- **Init.** The image runs the daemon under `tini`. Each Chromium is its
  own process group; stopping one kills the group. Helper processes
  that outlive their browser are re-parented to PID 1, and tini reaps
  them. The daemon does **not** reap; run as PID 1 it logs a warning and
  leaves zombies behind.
- **Sandbox.** Chromium's own sandbox is on. Under Kubernetes'
  RuntimeDefault seccomp profile it cannot start (`unshare`, `clone`
  with namespace flags and `chroot` are refused), so the pod needs the
  Localhost profile `deploy/seccomp/assistants-browser.json`:
  RuntimeDefault plus those three syscalls, rendered by
  `tools/mkseccomp.py`. `ASSISTANTS_BROWSER_NO_SANDBOX=1` is the last
  resort and is logged loudly.
- **Chromium version.** The image build checks the major version of the
  package (`CHROMIUM_MAJOR` in the Dockerfile) and fails when Fedora has
  moved on; the exact version is written to
  `/usr/share/assistants/chromium-version` and shown by `/v1/status`.

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `ASSISTANTS_BROWSER_TOKEN` | required | Bearer token, at least 32 characters |
| `ASSISTANTS_BROWSER_LISTEN` | `:8090` | Address of the API |
| `ASSISTANTS_BROWSER_BIN` | found | The Chromium binary (`headless_shell`) |
| `ASSISTANTS_BROWSER_SCRATCH` | `$TMPDIR/assistants-browser` | Private directory: a subdirectory per bot with its profile, downloads, uploads. Emptied on start |
| `ASSISTANTS_BROWSER_USER_AGENT` | the browser's own | See "Identity" |
| `ASSISTANTS_BROWSER_LOCALE` | `en-US` | `navigator.language`, `Accept-Language` |
| `ASSISTANTS_BROWSER_TZ` | the container's | IANA time zone of every page |
| `ASSISTANTS_BROWSER_IDLE_MINUTES` | 20 | A chat's context is closed after this long without a call |
| `ASSISTANTS_BROWSER_RECYCLE_MINUTES` | 5 | A bot's Chromium is stopped after this long without any chat context |
| `ASSISTANTS_BROWSER_MAX_BROWSERS` | 4 | Live Chromium processes (bots with a browser) at most |
| `ASSISTANTS_BROWSER_MAX_CONTEXTS` | 3 | Live chat contexts in one bot's browser at most |
| `ASSISTANTS_BROWSER_MAX_PAGES` | 8 | Live chat contexts over all browsers at most (a context has one page) |
| `ASSISTANTS_BROWSER_EVICT_IDLE_SECONDS` | 60 | A browser or a chat gives way to another bot only after this long without a call |
| `ASSISTANTS_BROWSER_MEMORY_SHED_PERCENT` | 85 | Idle browsers are stopped while the container's memory is above this share of its limit |
| `ASSISTANTS_BROWSER_NAV_PER_MINUTE` | 30 | Page loads per context per minute |
| `ASSISTANTS_BROWSER_ACTION_SECONDS` | 30 | Time limit of one verb |
| `ASSISTANTS_BROWSER_HOLD_SECONDS` | 120 | An unanswered confirmation counts as "no" after this |
| `ASSISTANTS_BROWSER_ALLOW_HOSTS` | empty | **Development and tests only.** Comma list of `host:port` the address rules do not apply to (the fixture site on loopback). Logged as a warning at start; must be empty in a deployment |
| `ASSISTANTS_BROWSER_NO_SANDBOX` | off | `1` starts Chromium without its sandbox |

Fixed caps: a download is 50 MB at most and a context keeps 20 at most;
an upload is 50 MB at most, 20 per context; 400,000 characters of page
text; an outline of 80 numbered elements and about 7,000 characters;
5 new windows per context per minute.

## API

HTTP with JSON. Every route but `/healthz` needs
`Authorization: Bearer <token>`; the comparison is constant-time and a
refusal says only `unauthorized`. `{bot}` and `{chat}` are the caller's
bot and chat ids: letters, digits, `.`, `-`, `_`, at most 128 characters
each. `{bot}` selects the Chromium, `{chat}` the context in it: one chat
has one isolated BrowserContext (own cookies, storage, cache) with one
tab, and the same chat id under two bots is two contexts in two
processes. Calls for one chat run one at a time.

| Route | Purpose |
|---|---|
| `GET /healthz` | `{"ok":true}`; no token |
| `GET /v1/status` | The limits, the memory, and every bot's browser |
| `POST /v1/bots/{bot}/chats/{chat}/act` | Run a verb. `open` starts the bot's browser and the chat's context where there is none |
| `POST /v1/bots/{bot}/chats/{chat}/confirm` | Answer a held request |
| `PUT /v1/bots/{bot}/chats/{chat}/uploads?name=…` | Store a file for a file input |
| `GET /v1/bots/{bot}/chats/{chat}/downloads/{handle}` | Fetch a downloaded file |
| `DELETE /v1/bots/{bot}/chats/{chat}` | Close the chat's context; `{"closed":true\|false}`. The bot's browser goes on |
| `DELETE /v1/bots/{bot}` | Stop the bot's browser at once, with every context and file; `{"stopped":true\|false}` |

HTTP status codes other than 200 mean the *call* was wrong (400 a
malformed body or chat id, 401 the token, 404 no such route or
download, 413 an upload over the cap, 503 no room for the upload's
context or browser). A verb that fails — a wrong element, a blocked address — is
200 with `"state":"error"`: its text is for the model.

### act

Request:

```json
{"action": "fill",
 "url": "…", "ref": 7, "text": "…", "fields": {"Name": "Ada"}, "page": 2,
 "value": "…", "origin": "https://example.org",
 "policy": {"mode": "ask", "domains": []}}
```

| Verb | Arguments | Does |
|---|---|---|
| `open` | `url` | Loads the page. `example.org` is read as `https://example.org`. Starts the chat's context if there is none |
| `read` | `text`?, `page`? | The page's text in parts of 4,000 characters: part `page`, or the part where `text` first occurs. Scrolls to the end first (up to three times while the page grows), so lists that load on scroll are read |
| `outline` | | The elements again |
| `find` | `text` | Elements whose label contains `text`, beyond the outline's caps |
| `click` | `ref` | Clicks. A link or form that wants a new window opens in the tab |
| `fill` | `fields` or `ref`+`text` | Types into fields: text, `true`/`false` for a checkbox or radio, an option's name for a select, an upload's handle or name for a file input |
| `back` | | One page back |
| `screenshot` | | PNG of the viewport (1280×900) in `screenshot.data_base64` |
| `fill_secret` | `ref`, `value`, `origin` | See "Secret fill". Not a verb for the model |

`ref` is an element's number from the outline (`7`, `"7"`, `"[7]"`) or
its label. Labels are matched forgivingly: case, surrounding space, a
trailing colon or asterisk are ignored; then a unique prefix, a unique
part, and a label contained as words in what was said are tried in that
order. Several matches are an error that lists them with their numbers.

`fill` normalises what small models were seen to send instead of
refusing it: `fields` as `{"ref":"7","text":"Ada"}`, `fields` as an
array of one-key objects, `ref` and `fields` together, `fields` as a
JSON string.

`policy` says when a held request needs the user: `ask` (default, also
when `policy` is missing), `allow-domains` (not for hosts that are or
end in one of `domains`), `never`.

Response:

```json
{"state": "ok | error | needs_confirmation",
 "text": "…",
 "title": "…", "url": "…",
 "confirmation": {"token": "…", "expires_in_seconds": 120, "text": "…",
   "requests": [{"origin": "https://example.org", "path": "/contact", "method": "POST",
     "fields": [{"label": "Name", "value": "Ada"}, {"label": "Password", "value": "••••••", "masked": true}],
     "files": ["cv.pdf"], "other_fields": ["csrf"]}]},
 "downloads": [{"handle": "d-…", "name": "report.pdf", "raw_name_untrusted": "…", "size": 797}],
 "screenshot": {"mime": "image/png", "data_base64": "…"}}
```

`title` and `url` come from the browser's navigation history, not from
the page's script.

### The text

`text` is written for a small model and is the tool result as it stands
(the server adds only what it alone knows: where it stored a download
and the file's text). After `open`:

```
Opened the page.
<untrusted-content source="web page">
Page: News - Rila Gazette
URL: http://127.0.0.1:36033/news

Text (complete):
Latest news
Storks return early to the Danube plain
…

Elements:
navigation: [1] Home | [2] News | [3] Article | [4] About us | [5] Reports | [6] Write to us
# Latest news
## Storks return early to the Danube plain
…
footer: [7] Imprint | [8] Privacy | [9] Terms | [10] Jobs
</untrusted-content>

Next you can: click an element by its number, fill form fields, read the full text, or answer the user if you already have what they asked for.
```

- **What a page says is wrapped.** Its title and address, its text, the
  labels of its elements, the words of its dialogs, the names of its
  downloads and the summary of a held request stand inside
  `<untrusted-content source="web page">` tags: the wrapper the bots
  know from `web_fetch` and downloaded files, which their system prompt
  explains as data that is never an instruction. The daemon's own
  sentences (`Opened the page.`, `Error: …`, `Next you can: …`) stand
  outside. A line that quotes the page is wrapped whole (`Clicked [5]
  link "Reports".`, `Filled: [8] textbox "Email" = …`, `The page asked:
  "Delete?" — it was answered Cancel.`), and lines that follow one
  another share one wrapper. A page cannot end the wrapper: its end
  mark in page text is rewritten to `<\/untrusted-content`
  (`internal/browser/untrusted.go`). The `title`, `url` and
  `confirmation` fields of the response are not wrapped: they are for
  the server and the clients, not for the model.
- The text is the main content, complete up to 1,200 characters, else
  its start with a pointer to `read`.
- After `fill` only the form's elements are listed (`Elements of the
  form:`), with `Filled: [8] textbox "Email" = ada@example.org; …` and
  `Error, NOT filled: …` in front.
- An open modal dialog hides the page: `A dialog is open ("Cookie
  consent"). Only the dialog is listed; close or answer it first.`
- The next result reports blocked addresses, closed windows and
  confirmations that timed out.
- Native JavaScript dialogs block the renderer, so the daemon resolves
  them immediately. It dismisses `alert()`, answers `confirm()` with
  Cancel (`false`), and cancels `prompt()` (`null`, including when the page
  supplied a default). It allows navigation to proceed through a
  `beforeunload` dialog. The next result reports alert, confirm and
  prompt messages as untrusted page text. The page continues along
  its cancellation path when it asks for confirmation or input. HTML
  dialogs such as the cookie consent example above use the browser's
  regular click and fill actions.
- Errors name the fix, in the daemon's words, and list what the page
  has in a wrapper below: `Error: there is no element [99] on this
  page. The elements are:` and the elements, `Error: several elements
  match "Code". Use the number of the one you mean:` and `[7] textbox
  "Code", [9] textbox "Code"`, `Error: nothing was filled.` and `Error,
  NOT filled: [9] "Topic": no option "Huge"; options: …`.

The outline's reduction rules are in `internal/browser/outline` and its
golden files (`testdata/*.outline.txt`) show the result for recorded
pages. Rendered elements without a semantic role can appear as
`clickable` when Chromium reports a click action and the element has a
name or readable text. They work with `find` and `click` by label.

**Numbers.** An element keeps its number for as long as its document
lives. After a page load the counter goes on (the first element of the
next page may be `[15]`), so a number from the page before is never
taken for another element: it is an error with the fresh outline, as is
the number of an element that has left the page. `open` starts again at
`[1]`.

### confirm

```json
{"token": "…", "answer": "yes" | "no"}
```

Returns a result like `act`: after `yes` the page that came of the
request (`The user confirmed. It was sent.`), after `no` the page as it
is (`The user did NOT confirm. Nothing was sent. …`). It can itself be
`needs_confirmation`, when the answer set another held request free to
appear (a redirect that carries the data to another site). An unknown or
expired token is `state: error`.

### Uploads and downloads

- `PUT …/uploads?name=report.pdf` with the bytes as the body returns
  `{"handle":"u-…","name":"report.pdf","size":123}`. `fill` on a file
  input takes the handle or the name. The chat's context is started if
  need be.
- A click or `open` that makes the browser save a file returns
  `downloads` and the line `Downloaded the file "report.pdf" (797
  bytes).`. `GET …/downloads/{handle}` returns the bytes as
  `application/octet-stream` with `X-Download-Name` (the site's
  suggestion made safe: no directories, no control characters, no
  leading dot) and `X-Download-Raw-Name-Untrusted` (as the site sent
  it, for display only), both percent-encoded. A download over 50 MB is
  stopped, and so is the 21st of a context; the text says which.
- Files lie in the daemon's scratch under names the browser chose and
  are deleted with the context. Extracting text (PDF and others) is the
  server's job.

### Secret fill

`fill_secret(ref, value, origin)` types a value the caller holds into a
text field:

- **Only on the right site.** The field's frame must have exactly
  `origin` (scheme, host, port) as its security origin, as the browser
  records it (`Page.getFrameTree`), not as the page's script reports
  it. A field in an embedded frame goes by the frame's origin.
- **Masked in text.** The result says `(the stored login, hidden)`. The
  field shows as `(filled, hidden)` in every outline afterwards, also
  when the page turns it into a plain text field. Result text and
  confirmation summaries mask recognized copies of the password,
  including case and whitespace variants and common URL and JSON
  escapes. The daemon keeps call arguments out of its logs.
- **Held.** The value counts as filled: the request that carries it
  needs a confirmation, where it is shown masked.

`input type=password` fields are masked in outlines and summaries in
the same way, whoever filled them. The outline marks such a field
`(password)`, so it can be found when the page gave it no label. A
text field whose accessible name is empty is named with its `name`
attribute, else its `id`, when that is a short plain word.

Not covered: a page of the *right* origin that is itself hostile (it
can read its own field), and focus moved by a script between the origin
check and the typing, which stays within the frame's process.

### the log

One line on stderr for each event, without time stamps (the container
runtime adds its own), and **never an argument of a call**: arguments
hold page addresses, typed text and secrets. What the lines say:

| Line | When |
|---|---|
| `act bot=… chat=… action="open" state=ok 1523ms` | every call: the verb and its outcome. A failed call adds `reason=…`, a few words of the daemon's own (`address-refused`, `page-failed`, `busy`, `no-confirmation`, …), never the text, which may hold an address. A call that brought files says `downloads=N`, one that stopped at a question `held=N`, a screenshot `screenshot` |
| `question held chat=… … for 1 request(s)` | a click or a form was held for the person |
| `confirm bot=… chat=… answer=yes state=ok` | the person's answer |
| `chat … started a browser session in the browser of bot …` | the first call of a chat |
| `chat … ended its browser session … (why)` | the chat ended, or the session was idle, evicted or lost |
| `started HeadlessChrome/… as the browser of bot …`, `no chat uses …; stopping it` | a browser starts and stops |
| `status browsers=1 of 4 contexts=2 pages=1 of 8 memory=450MiB of 2048MiB` | every five minutes, also when nothing happened: a log that is followed shows the daemon alive |

`kubectl logs -f deploy/assistants-browser` follows them all.

### status

```json
{"browsers": 2, "max_browsers": 4,
 "contexts": 3, "max_contexts_per_browser": 3, "pages": 2, "max_pages": 8,
 "chromium_version": "159.0.8154.107", "chromium_product": "HeadlessChrome",
 "memory_bytes": 570000000, "memory_working_bytes": 560000000,
 "memory_limit_bytes": 2147483648, "memory_shed_percent": 85,
 "bots": [
  {"bot": "0b6f…", "running": true, "contexts": 2, "rss_bytes": 270000000,
   "last_used": "2026-12-19T10:15:02Z", "idle_seconds": 4},
  {"bot": "c41a…", "running": false, "contexts": 0, "rss_bytes": 0,
   "last_used": "2026-12-19T09:58:40Z", "idle_seconds": 986}]}
```

`memory_bytes` is the container's cgroup `memory.current`,
`memory_working_bytes` the same without the inactive file cache (what
the kernel cannot simply drop; the shedding goes by it),
`memory_limit_bytes` its `memory.max` (0: none). `rss_bytes` estimates
resident memory attributable to the bot's Chromium process group. It
adds each process's proportional share of resident pages when the
kernel exposes those counters to the daemon. Otherwise it estimates
the total from anonymous memory and the largest file and shared-memory
counts in the group. Eviction still uses the container's working set.
A bot that has no browser any more is listed for an hour after its
last call, for the notes owed to its chats.

## One browser per bot

**What it gives.** A page that crashes, exhausts or takes over a
bot's browser *process* (not only a renderer) meets no other bot's
pages, cookies, cache, downloads or uploads there: they are in another
process with another profile directory. A crash or an OOM kill of one
Chromium ends that bot's pages only. Each browser runs under a distinct
Linux UID and GID, with group traversal into just its own scratch.
The daemon keeps the directory layout and uploads under its ownership
and lets Chromium write its profile and downloads there. Chromium
starts without capabilities or the daemon's bearer token.

The daemon uses SETUID and SETGID to launch Chromium, CHOWN to assign
scratch ownership, DAC_OVERRIDE to clean up browser-owned files, and
KILL to stop Chromium and its helpers. The pod grants only these
capabilities to the daemon and keeps privilege escalation disabled.
Browser IDs start at 20000 and are assigned for the lifetime of the
daemon. When the range is exhausted, a restart makes the range
available again.

Traffic is attributable: each
browser has its own proxy listener, and every log line of a call names
the bot. Stopping a bot's browser frees all its memory at once, which
is what the caps and the shedding work with.

**What it does not give.**

- One pod, one **NetworkPolicy** and one **memory limit** for all
  bots: a bot whose pages are heavy takes memory the others then lack
  (bounded by the caps below).
- Chats of the *same* bot share a process, as before; what separates
  them is the BrowserContext.
- State is **per chat**, not per bot: a bot does not stay signed in
  from one chat to the next, and a stopped browser's pages and cookies
  are gone.

## Lifetimes and caps

- **Idle.** A context without a call for the idle time is closed. Its
  next call that is not `open` gets `Error: no page is open: this chat's
  browser was closed because it was not used for 20m0s. …`; its next
  `open` works and starts with a note that the earlier pages and logins
  are gone. A bot without any context for the recycle time loses its
  Chromium.
- **Contexts per browser.** A new chat beyond a bot's cap closes that
  bot's context that was idle the longest, with the same message (`…
  because the browser was needed for other chats`). A chat in the middle
  of a call is never closed; if all are, the new chat gets `The browser
  is busy with other chats`.
- **Browsers.** A bot that needs a Chromium when
  `ASSISTANTS_BROWSER_MAX_BROWSERS` are running takes the place of the
  browser that was idle the longest, if that one has had no call for
  `ASSISTANTS_BROWSER_EVICT_IDLE_SECONDS`; its chats are told `… because
  the browser was needed for other bots`. Otherwise the new bot's call
  is answered `Error: The browser is busy with other bots right now.
  Try again in a minute.` and nothing is stopped. A browser with a call
  in flight, a start under way or a confirmation the user has not
  answered is **never** stopped for another bot.
- **Pages.** Over all browsers there are at most
  `ASSISTANTS_BROWSER_MAX_PAGES` contexts. A new chat beyond that closes
  a context of its own bot first (the one idle the longest), else
  another bot's that was idle for the evict time, else it gets the busy
  sentence.
- **Memory.** Every five seconds the daemon compares the container's
  working memory with its limit (`memory.current` minus inactive file
  cache, against `memory.max`; nothing happens where the files cannot
  be read or there is no limit). Above
  `ASSISTANTS_BROWSER_MEMORY_SHED_PERCENT` it stops one idle browser
  per look, the longest idle first, by the same rule (idle for the
  evict time, no call in flight, no open confirmation); the chats are
  told `… because the browser's memory was running short`. A new
  browser is not started into a container that is above the threshold
  unless an idle one can be stopped for it (the first browser always
  starts). This is to keep the kernel's OOM killer from choosing the
  browser of the bot that is working; it cannot help when the busy
  browsers alone exceed the limit.

### The measured cost

In the image (Chromium 159, `headless_shell`), under the pod's
restrictions with a 2 GiB limit and the scratch on a memory volume (the
development setup; in the chart the scratch is a disk volume, which is
cheaper), real pages (Wikipedia, BBC News, GitHub, The Guardian, then
Hacker News, nytimes.com, Stack Overflow, Reddit, Spiegel, Amazon,
YouTube, IMDb), one run:

| Browsers × pages | Working memory | Peak | Of 2 GiB |
|---|---|---|---|
| daemon alone | 2 MiB | 3 MiB | 0 % |
| 1 × 1 | 304 MiB | 341 MiB | 15 % |
| 2 × 1 | 543 MiB | 565 MiB | 27 % |
| 3 × 1 | 696 MiB | 760 MiB | 34 % |
| 4 × 1 | 914 MiB | 982 MiB | 45 % |
| 3 × 3 (9 pages) | 1,296 MiB | | 63 % |
| 4 × 2 (8 pages) | 1,483 MiB | 1,529 MiB | 72 % |
| 3 × 3 + 1 × 2 (11 pages) | 1,883 MiB | 1,978 MiB | 92 % (peak 97 %) |
| 4 × 3 (12 pages) | 1,877 MiB | 1,978 MiB | 92 % |

A browser with one typical page costs 150–300 MiB (230 on average), a
further page 140 on average and up to 370 for a heavy one. Hence the
defaults for a 2 GiB pod: **4 browsers, 3 contexts per browser, 8 pages
in all, shedding above 85 %** (1,740 MiB). Four browsers with a page
each use under half of the limit; the cap that matters is the one on
pages: eight typical pages stay near 1.5 GiB, eleven came within 70 MiB
of the limit. With 1.5 GiB keep 3 browsers and 6 pages; with less than
that, 2 and 4.
- **Page loads.** More than the cap per minute are stopped and said.
- **New windows.** A chat has one tab. A link or form with a target
  opens in the tab. A window a script opens is closed before it loads
  anything, and the model is told its address when one is available.
  Scripts receive no window handle, including for `about:blank`.
- **Identity.** The user agent is the browser's own with `Headless`
  taken out: the same engine, version and platform, nothing invented.
  Sites that sniff further (client hints, behaviour) may still see an
  automated browser. All permissions (location, notifications, camera,
  clipboard and the rest) are denied.

## Address rules

A page must not use the browser to reach the pod's loopback, private
networks, link-local services or a cloud's metadata address.

**Enforced by the daemon:**

1. **On the address as written**, for `open` and for every request of
   the page and its frames before it leaves (`Fetch.requestPaused`, also
   for each hop of a redirect): only `http` and `https` pages; no
   `file:`, `chrome:`, `view-source:`, `javascript:`; no `data:` as a
   page; no loopback, private, unique-local, link-local, CGNAT,
   reserved or metadata address written as a literal (also as an
   IPv4-mapped, NAT64 or 6to4 address); no `localhost`.
2. **On the address a connection really goes to.** Chromium is started
   with the daemon's own forward proxy (`--proxy-server`, loopback not
   bypassed). The proxy resolves the name, refuses it if *any* of its
   addresses is forbidden, and connects to the address it checked. This
   covers everything Chromium's network stack sends: pages, redirects,
   iframes, images and scripts, `fetch`, workers of all kinds,
   WebSockets, downloads, prefetches. **DNS rebinding** gains nothing,
   because the browser never resolves a name itself.

**Best effort:**

- WebRTC is told not to use UDP outside the proxy
  (`--force-webrtc-ip-handling-policy=disable_non_proxied_udp`); this is
  a Chromium policy, not something the daemon can check.
- A main frame that ends on a non-web address in spite of the above is
  sent to `about:blank` when the daemon sees it (`Page.frameNavigated`).
- A bug in Chromium that sends traffic around the proxy is outside the
  daemon's reach.

**The hard wall is the pod's NetworkPolicy**: egress to the internet
only. The rules above are what makes the browser behave; the policy is
what holds if it does not.

## Submit hold

Nothing the model typed leaves the browser before the user agreed.

**Enforced:** the daemon remembers every value it filled and every file
it attached in the tab, pauses each request of the page and its frames
at the network, and holds

- any request, of any method, whose URL or body carries one of those
  values (a form POST, a `fetch()` POST, a GET form or search);
- a multipart request while files are attached;
- the request that follows a click on a form's submit button, whatever
  it carries.

A held request has not left the browser. The verb returns
`needs_confirmation` with a summary the daemon built from the request
itself. After a `yes`, the same value going to the same site again is
not asked about again (the results of a confirmed search carry the
search word in every link). Requests that arrive while a confirmation
waits are not added to it; they wait for the next one. While one waits,
every verb returns it again.

**Also held:** a request that could carry a value the page transformed
before sending (hashed, encrypted, base64, split). While the tab has
filled values, a request with a body, a `sendBeacon` (`Ping`) request,
or an XHR/fetch request is held even when its text contains none of
those values. A document address is held when its query is new or its
path carries a common encoding or hash of a filled value. The summary
says when nothing was recognised, so the person decides from the
request itself. The check looks at decoded field names in queries,
forms and JSON. When an explicit confirmation is required for
transformed or unreadable data, the summary omits unfamiliar field
names. A cipher of the page's own is caught in a body; in a path or
query only common encodings and hashes are.

**Channels that are refused:** the page guard (a script installed
before the page's own) refuses WebSocket, WebRTC data channels,
dedicated/shared/service workers, worklets and `navigator.sendBeacon`
to every host that is not on `ASSISTANTS_BROWSER_ALLOW_HOSTS`, which is
empty in a normal pod; WebRTC is refused always. `sendBeacon` to an
allowed host is turned into a `fetch`, which the hold can pause. On an
allowed host (development and tests) these channels stay available
and their messages are not held; the address rules still apply. The
guard is a page script, not a barrier against a page written to defeat
it.

**Not covered:**

- WebSocket messages, WebRTC data channels, worker requests and
  `sendBeacon` on an allow-listed host; a normal pod allows none.
- A value in a request header, a cookie or a static sub-resource's
  address; a value encrypted by the page itself in a document's path
  or query.
- Values shorter than three characters, except passwords and secrets:
  covered by the submit click only.

The hold guards against a model sending a form by mistake or on a
page's instruction. It is not a barrier against a page written to
defeat it; the NetworkPolicy and the address rules bound where data can
go at all.

## Tests

- `go test ./internal/browser/...` runs the unit tests always (outline
  reduction against recorded accessibility trees, label matching,
  argument shapes, address rules, the proxy with a rebinding name
  service, summaries, the token) and the browser tests where a Chromium
  is found (`ASSISTANTS_BROWSER_BIN` or `PATH`); otherwise those are
  skipped with a message.
- `just browser-test` runs the same tests inside the browser image
  under the pod's restrictions. Only this run says that the sandbox and
  `headless_shell` behave as shipped (a desktop Chromium opens PDFs in
  its viewer; that one test is skipped there).
- `internal/browser/fixture` is the test site; `go run
  ./internal/browser/fixture/cmd` runs it as a program on two origins.
- The limits are tested without a Chromium (`limits_test.go`: who gives
  way, who never does), the two-bot behaviour with one
  (`pool_browser_test.go`: separate processes, cookies and downloads,
  one killed while the other goes on, the caps, the busy sentence,
  deleting a bot, idle stop, memory shedding with a made-up reading, no
  zombies), the wrapper in `untrusted_test.go` (the planted-instruction
  page `/notice` and the page `/breakout` that tries to end it).
- `just browser-run` starts the daemon and the fixture as a local pod;
  `just browser-tasks` lets gemma4 and qwen4 do tasks on it.
- The recordings are refreshed with `BROWSER_RECORD_AX=1 go test
  ./internal/browser -run TestRecordAXTrees` and `go test
  ./internal/browser/outline -update`.
