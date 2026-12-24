# Plan: a second install on a Raspberry Pi

Status: a plan, nothing is built yet. Written 2026-12-24 from the code and
the Helm chart; nothing has been run on ARM.

The goal is a second install on a Raspberry Pi 4 (8 GB) with Rocky Linux 9,
in Podman containers and without Kubernetes, beside an install in a cluster.
The Pi is normally the active one, so the cluster can stay off. Both hold the
data, only one is active, and the clients use one address for both.

## How the two work together

1. **One active, one standby.** The standby shows chats read-only, takes no
   messages and runs no scheduled tasks.
2. **The user chooses which is active**, with a button or
   `assistants activate <name>`, at least to start with. No automatic
   takeover: when only the link between the two fails, both would become
   active, and that is what creates conflicts.
3. **Normal switch.** The active one finishes its answers, stops and syncs
   the rest; then the other takes over. No conflicts are possible.
4. **Forced switch**, when the active one is dead. Each takeover raises a
   number. An install that returns with a lower number becomes standby by
   itself. The user is notified (ntfy and in the clients) of the takeover,
   and again when the old one returns, with any conflicts it brings.
5. **The reverse proxy in front does the routing.** A new address, `/active`,
   answers 200 only on the active install. A proxy that checks its backends
   (relayd, for one) then follows the user's choice.
6. **On the LAN** the Pi is the entry, as it is always on: its Caddy serves
   the Pi, or passes on to the cluster when that is active.

## Sync

7. From the active to the standby every few minutes when both are up, and at
   each switch. An install that was off catches up before it can become
   active.
8. Included: chats, memory, bots, schedules, read marks, prompt ids
   (`acks.json`), shares and saved logins. Not included: caches, sockets and
   temporary chats.
9. Conflicts can only follow a forced switch. Both sides are compared with
   the last common state:
   - A chat that changed on both sides: keep both, the second as a copy. An
     LLM never rewrites a chat.
   - Memory and persona text: the LLM merges by itself. If both sides changed
     the same passage, both old versions are kept, and the user gets a note
     with a way to restore them.
   - Read marks: the newest wins.
   - Schedules and settings: the user decides.
   - Saved logins: the user decides. They never go to an LLM.

## Changes in this repository

10. Active and standby, `/active`, the sync and a page for conflicts. This is
    the largest part, larger than the move to ARM.
11. Images for arm64. The Fedora base is pinned to an amd64 digest in both
    Dockerfiles, and `deploy/seccomp/assistants-browser.json` lists only x86
    (`SCMP_ARCH_AARCH64` is missing; check the syscall names too). The Go code
    needs no port as far as reading it shows: the users per bot already
    support arm64.
12. `deploy/quadlet/`: the pods, networks, volumes and limits of the chart as
    systemd Quadlet files, tests like `tests/chart_test.py`, and an install
    document. `server` and `agent` stay in one pod: the bots reach the LLM
    proxy on `127.0.0.1:8081`. The `run` recipe in the Justfile is the
    starting point.

## On the Pi

13. 64-bit Rocky Linux 9 on a 128 GB microSD card, the memory cgroup switched
    on, SELinux enforcing. The size is plenty; wear and sudden failure of the
    card are the risk. So: a high-endurance card, logs in memory, no swap on
    the card, images built elsewhere. The sync is the only backup: if the
    card dies while the cluster is off, what was written since the last sync
    is lost.
14. Rootful Podman, with nftables in place of the chart's NetworkPolicies:
    the agent and the browser reach the internet and DNS, not the LAN. This
    is the main security risk and gets a test of its own. The Pi runs nothing
    else, since the agent container is hostile.
15. The same password and `ASSISTANTS_VAULT_KEY` as the other install, as
    Podman secrets for the server only. With another key the saved logins
    cannot be read.
16. The web search (SearXNG) and ntfy run here too. Mail needs a mail bridge
    of its own that runs on ARM; until then there is no mail while the cluster
    is off.
17. The limits of all containers add up to about 6 GB. Check the Pi's memory
    with `free -h` first.

## Order

18. Build the ARM images, then run `just runner-test`, `just browser-test`
    and `just e2e-security` on the Pi.
19. A trial on a hostname of its own with empty data; measure memory and
    answer times.
20. Active, standby and sync, tested with copies of the data, including a
    forced switch and a conflict.
21. The first real sync, then the proxy and the LAN's DNS. Restoring the Pi
    from the other install is tried once before the Pi becomes the usual one.

## Open: how to deploy on the Pi

- **Quadlet** (recommended, and assumed above). Podman is part of Rocky Linux
  9, systemd starts and restarts everything, and pods, secrets and SELinux
  labels work as in `just run`. A configuration management tool copies the
  files and restarts the units.
- **Docker Compose.** One familiar file, but Docker comes from a package
  source of its own, and it writes firewall rules by itself, which is awkward
  for the rule that the bots cannot reach the LAN. It has no pods: `server`
  and `agent` would share a network with `network_mode: service:server`.

Either way the images must come from a registry that is up while the cluster
is off, or be copied to the Pi over ssh.
