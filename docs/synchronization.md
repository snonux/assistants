# Synchronization and activity history

Synchronization is opt-in. The coordinator initiates a two-way scan on
startup and one minute after each pass. The peer accepts requests on a
private mutual TLS listener. Each installation owns its own storage.
Selecting a server in a client changes where the next interaction goes.
It never promotes the peer or triggers a transfer. Scheduled execution
stays on the coordinator even during an outage.

## Before pairing

**The first scan transfers existing data both ways.** Back up both
installations first. Check that the peer contains only the intended data.
Keep experiments and old trial volumes disconnected. Use independent
homes and configs. Keep one writer for each volume. Keep the existing
login and vault keys provisioned separately on each server.

Run `just sync-test` on a development laptop with Podman and OpenSSL.
It creates disposable isolated pods and synthetic conversations. It
checks both directions, conflicting edits, preservation of chat branches,
review, timestamps and a coordinator restart. No provider is needed.

## Storage and transport

Give each server a dedicated, local, persistent filesystem for SQLite
WAL. Set `ASSISTANTS_JOURNAL_DIR` to an absolute private directory
(mode 0700, server UID 1001). This alone enables the timeline. Keep the
mount outside home, config, temporary storage and runner sockets.
Never mount it or TLS material into the agent. Protect the volume and
backups as private user data. SQLite contains plaintext archived
conflicts and the latest agreed memory and profiles. Monitor free space.
Conflict archives have no automatic expiry.

Issue distinct certificates from a dedicated CA for these two servers.
Each needs a DNS subject alternative name and the appropriate TLS
usage (client for coordinator, server for peer). Mount PEM files only
on the server. Set the following variables on both.

| Variable | Value |
| --- | --- |
| `ASSISTANTS_SYNC_CERT` | Own certificate file |
| `ASSISTANTS_SYNC_KEY` | Own private key file |
| `ASSISTANTS_SYNC_CA` | Trusted pair CA file |
| `ASSISTANTS_SYNC_PEER_NAME` | DNS name on the opposite certificate |

Set exactly one role variable. The peer uses
`ASSISTANTS_SYNC_LISTEN=:9443`. The coordinator uses
`ASSISTANTS_SYNC_PEER=https://peer.example.org:9443`. Use a private
route reachable only from the coordinator. Keep the replica port out
of public ingress. Normal browser and phone URLs remain unchanged.

On Quadlet, use site drop-ins for the server container and pod. For
example, after provisioning the host directories and the server's
environment file, add the following settings. Substitute the host's
private address for the documentation address.

```ini
# assistants-server.container.d/sync.conf
[Container]
Volume=/var/lib/assistants/journal:/journal:Z
Volume=/etc/assistants/pair:/sync-tls:ro,Z
Environment=ASSISTANTS_JOURNAL_DIR=/journal/private
Environment=ASSISTANTS_SYNC_LISTEN=:9443
Environment=ASSISTANTS_SYNC_CERT=/sync-tls/tls.crt
Environment=ASSISTANTS_SYNC_KEY=/sync-tls/tls.key
Environment=ASSISTANTS_SYNC_CA=/sync-tls/ca.crt
Environment=ASSISTANTS_SYNC_PEER_NAME=coordinator.example.org

# assistants.pod.d/sync.conf
[Pod]
PublishPort=192.0.2.1:9443:9443
```

On Helm, set `journal.existingClaim` to a separate local claim with
a root writable by UID 1001. The server creates `/journal/private`.
Set `journal.peer` to the private HTTPS URL, `journal.peerName` to the
peer certificate name and `journal.tlsSecret` to a Secret with
`tls.crt`, `tls.key` and `ca.crt`. If needed for NetworkPolicy, supply
`journal.peerCIDR` as a single /32 or /128 and `journal.port` as the
matching TCP port. Both containers share pod networking. The server
alone receives the client certificate and key.

Enable the peer first and verify its role. Enable the coordinator
only when ready to transfer. Check `assistants sync now` on the
coordinator. Verify the expected bots and chats by switching servers.
During an outage, choose the peer manually. After reconnecting, check
the deferred count and resolve conflicts before resuming the same
conversation on the other installation.

To pause transfers, stop the coordinator's replication by removing
its peer setting and restarting that server. Keep the peer in peer
mode to suppress scheduled jobs. Keep both journals. Restore each
journal together with its own data from a consistent, stopped backup.
Copying a journal between installations duplicates the origin ID.
A changed partner identity requires operator investigation.

## Scope and conflicts

* Both modes copy the profile identity, persona, model, thinking, accent,
  saved Pi sessions (including tool calls, results and usage), memory
  Markdown and uploads. The default mode keeps permissions local and
  gives incoming bots restricted tools.
* **Full replication** requires `ASSISTANTS_SYNC_FULL=1` on both servers
  (`journal.full: true` in Helm), the same explicitly provisioned
  `ASSISTANTS_VAULT_KEY`, and the same trust in both administrators.
  Upgrade both binaries before enabling it. Mismatched modes stop the
  coordinator. The first independent settings and permissions records
  use the coordinator's values. Check grants before enabling the pair.
* Full mode also copies avatar PNGs and versions, tools, skill selections,
  browser and submit policies, login grants, skills and prompt documents,
  settings, group chat and its options, schedules and run history, read
  marks, branch origins, completed Direct import receipts, delivered
  message IDs, public snapshots and their revocations, and regular files
  in each bot's workspace. Link revocation can take until the next
  successful pass. Each host owns its usage counter. Limits use the sum
  of both counters for the UTC day as of the most recent exchange.
  Simultaneous offline use can exceed a limit.
* The vault travels as authenticated ciphertext. The receiving server
  verifies it before replacing the file or changing memory. Separate
  login edits merge by ID. Conflicting edits to one login require owner
  review. The model never reviews the vault, grants or other extra records.
* Replication is asynchronous. Wait for a clean pass before switching.
  Temporary chats, active processes, pending approvals, browser cookies,
  device credentials, provider keys, OAuth sessions, dotfiles, symlinks
  and installation identity stay local. Provision integrations separately.
  Only the coordinator runs the schedule timer. Switching servers does
  not cancel a running action.
* With full sync on both servers, **Run now** on the peer uses a
  separate long poll on the same private connection as sync. The
  coordinator checks the bot, task ID and revision against its own
  copy before queuing the task. Wait for changes to sync first. An
  offline peer never queues a run for later. If the reply is lost,
  check past runs on the coordinator before trying again. The peer
  shows the request as running until the next result syncs, the peer
  restarts or the run timeout plus two minutes elapses. A pending
  indicator expiring has no effect on the coordinator's queue.
* A pass inventories up to 50,000 objects per side. The transfer limit
  is 32 MiB per object, subject to smaller application limits. Active
  chats, memory of busy bots, incomplete sessions and oversized objects
  can be deferred. So can files and directories a bot closed to the
  server, and objects the other side refuses (a new chat of a bot that
  was deleted there). The rest of the pass goes on. Investigate
  persistent deferrals before relying on the peer. The coordinator's
  server log names deferred objects and reports why a pass failed.
  It skips unchanged entries on consecutive passes. Keep this log
  private. The system reads the dataset each pass.
* Each observed content change advances that origin's revision counter.
  A descendant can replace an unchanged ancestor. Equal bytes combine
  counters. Concurrent changes and deletion against existing content
  require review. Read marks advance to the latest observation. A deletion does
  not erase a peer's surviving copy. For a removed file, delete on both installations.
  Message deletion edits a session, so it travels in that session.
  Vault and share revocations travel as explicit updates. Conflicting upload bytes require manual recovery.
* The coordinator archives both versions at detection. Review requires
  both servers online. An intervening edit invalidates the decision.
  Keeping either chat retains the other as a sibling. Editing appends
  a note to the coordinator history and preserves the peer history.
  The next pass carries the sibling across. Changes commit per object.
  After interruption, check both sides and run another pass.

### Automatic conflict resolution

Set `ASSISTANTS_SYNC_AUTO_MODEL` on the coordinator (Helm
`journal.autoModel`) to an OpenRouter model. Use the existing server key.
Leave the draft reviewer unset. This is off by default. **Enabling it
allows the coordinator to send private text to OpenRouter and apply
decisions without approval**, including conflicts already awaiting review.

The model selects an existing version. It cannot supply replacement text,
run tools or choose an absent side. If one side removed an item, only
existence flags go to the model. The surviving copy can reappear on both
servers. To remove an item permanently, delete it on both while sync is
paused. A concurrent chat keeps its other history as a separate branch.
Both originals are archived in the coordinator journal.

For two surviving versions the comparison uses chat prose after common
lines, or portable profile fields or memory with the last agreed version.
It excludes tool records, thinking blocks, images and uploads. Each
decision rechecks both revisions. The timeline records `sync.auto.local`
or `sync.auto.remote` on success. Failed decisions stay visible for manual
review and are retried on later passes. The daily limit is ten attempts
per UTC day. Upload conflicts and comparisons above 64,000 bytes require
manual review. They are not sent and do not count towards the limit.

### Optional model drafts

Set `ASSISTANTS_SYNC_REVIEW_MODEL` on the coordinator (Helm
`journal.reviewModel`) to an OpenRouter model with its server key
configured. This **sends private text to the provider**. Leave both model settings
unset to keep all reviews manual. Eligible inputs include persona or
memory text with the last agreed text when available, or user and
assistant chat prose. These can contain sensitive material. Tool
records, images and thinking blocks are excluded.

The reviewer has no tools and cannot approve a change. It attempts
one draft per newly detected eligible conflict, with a ceiling of ten
attempts per UTC day. Empty, deleted or oversized inputs, exhausted
budget and provider failure leave manual review available. Read the
draft before applying it. Edited profiles retain other coordinator
fields. A model has no authority over permissions or schedules.

### Activity history

Server observations use UTC, stable event IDs and an installation-local
sequence. With full sync each server sends batches of up to 512 original
events over the private connection. The receiver commits events and its
cursor together and never sends imported events back. Each event keeps
its source and UTC timestamp. Page in local arrival order.
The timeline covers chat and tool boundaries, prompt and
dialog actions, RPC sends and responses, selected API mutations,
schedule runs and replication events. It excludes temporary chats,
raw payloads and incremental token and tool deltas. Streaming deltas
still carry timestamps. The feed retains about 100,000 rows. A bounded
asynchronous queue can lose recent observations on crash or overload.
The dropped count resets on restart. Use the [API](API.md#server-timeline-and-synchronization)
for pagination and the [terminal commands](terminal.md#sync-and-timeline)
for review.

## Mail relay

Both servers must run 0.14.5 or later with full sync enabled. Enable
only for a trusted peer. The coordinator trusts the peer to check the
live chat ticket and collect the owner's approval for each exact draft.
Both servers check the current bot's skill, and the coordinator validates
the draft again. Removing a grant on either host blocks that operation.

* Keep the pinned Bridge certificate and account in
  `ASSISTANTS_MAIL_CONFIG` on the coordinator alone. Set
  `journal.mailRelay: true` in its Helm values or set
  `ASSISTANTS_SYNC_MAIL=1` on its server process.
* Set `ASSISTANTS_SYNC_MAIL=1` on the peer's server. To allow approved
  submissions set `ASSISTANTS_MAIL_SEND=1` on both servers.
  Keep all of these settings out of the agent container.

The coordinator polls the peer using the same private mutual TLS and
paired identity as sync. Requests and replies stay in memory and run
independently of the journal pass. A chat may still record its tool
results. Mail requires a reachable coordinator and a running Bridge.
The coordinator works on up to four requests at once. There is no offline
outbox. If a submission loses its acknowledgement,
check Sent before making another attempt.
