# Fallback VM handoff

Updated 2026-12-26. Read the [plan](vm-plan.md) and
[installation instructions](quadlet.md). Site addresses, credentials
and configuration management commands belong in the operator notes.

## Current state

The cluster is the only writer. The guest is up. Its manual
`assistants.target` is stopped and the legacy oneshot is disabled.
The reverse proxy and guest firewall remain active. No containers
should be running on the idle fallback.

* The original oneshot gained a stop path. Its stop and start were
  tested before switching to Quadlet.
* The new target manages five containers and two pods. The runner
  switches uid, so systemd signals it as its owner during shutdown.
  The final stop left zero running containers and zero failed units.
* Trial volumes are separate from the restored snapshot. The trial
  used the same login password and vault key as the cluster. HTTPS
  health and authenticated info returned version 0.13.1 with the
  browser, bot users and vault enabled. Public connectivity worked
  and a private connection timed out. Search and browser health passed.
* An explicit copy of home and config was restored to unused Podman
  volumes and compared against the successful archive. A reverse copy
  to disposable storage also matched. The first transfer exited with
  an error and was discarded. The live snapshot can be stale or span
  concurrent changes. Neither the restored stack nor a failback to
  the cluster has been run.
* A test subscriber received a message from the server through the
  guest's HTTPS ntfy relay. Phone trust, registration and a real
  approval remain unverified. Mail stays off while its bridge depends
  on the cluster.

## Checks and remaining work

`just test` passed. The runner and browser test binaries were built
on the controller and run with the Justfile restrictions on the guest,
using its preloaded images. Both passed. The browser test recipe uses
2 GiB and the deployed browser has 1536 MiB.

The security suite was directed to the trial HTTPS origin with credentials
inherited from the environment, with local development logs disabled.
It did not pass. Seven tests failed on the default model. With OpenRouter
Qwen, the walls and session-file checks passed. Image route, planted
instruction, bot separation and both temporary chat checks failed.
The browser fixture and separate migration check skipped. A later
isolated temporary chat cleanup run passed with OpenRouter Gemma.
Keep the full suite marked unresolved. No test used the restored data.

Before takeover, confirm the cluster cannot restart, select a verified
pair of volumes, and follow the [manual procedure](quadlet.md).
Keep a separate backup before any reverse copy. Do not start the
trial expecting the restored chats to appear automatically.
