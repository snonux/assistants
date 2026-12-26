# Plan: a fallback install on a Linux VM

On 2026-12-26 the [Quadlet installation](quadlet.md) ran on trial
volumes over HTTPS. A separate snapshot was restored and compared offline.
The cluster remains the only writer. See the [handoff](vm-handoff.md)
for test results and outstanding work.

The goal is a second install on an amd64 Linux VM, in Podman containers
and without Kubernetes. The images are already amd64: both Dockerfiles
pin a Fedora digest of that arch, and `deploy/seccomp/assistants-browser.json`
lists the x86 syscalls Chromium's sandbox needs. The Go runner already
builds for linux/amd64.

## How the two work together

1. **The cluster is normally active.** The VM is off, or idle with a
   copy of the data. Clients use the cluster address.
2. **The user starts the fallback** when the cluster is down: start the
   VM if it is not running, then point the clients at the VM. No
   automatic takeover. When only the link between the two fails, both
   would become active, and that is what creates conflicts.
3. **The same password and `ASSISTANTS_VAULT_KEY`.** With another key
   the saved logins cannot be read. The password is the one login of
   every client.
4. **One writer.** While the VM is answering, the cluster install stays
   stopped. Two pods on the same session files is what the chart's
   Recreate strategy already refuses.
5. **Coming back.** When the cluster returns, the VM finishes its
   answers and stops. What was written on the VM has to reach the
   cluster before the cluster becomes the writer again. Until that copy
   exists, a fallback run is a separate set of chats.

## Data

6. A first trial uses empty volumes: bots, chats and memory start from
   nothing. That is enough to see that the stack answers.
7. A real fallback needs the cluster's home and config volumes: chats,
   memory, bots, schedules, shares and saved logins. Caches, sockets
   and temporary chats stay behind.
8. Copying those volumes while the cluster is up is a snapshot, already
   stale when the cluster later goes down. A copy at the start of an
   outage needs the cluster's disks to still be readable. Restoring the
   cluster from the VM is the reverse copy, tried once before the VM is
   trusted with real chats.
9. Active, standby and a sync every few minutes are later work, larger
   than bringing the stack up. Until then the user copies, and two
   writers are avoided by hand.

## Changes in this repository

10. `deploy/quadlet/`: the pods, networks, volumes and limits of the
    chart as systemd Quadlet files, tests like `tests/chart_test.py`,
    and an install document. `server` and `agent` stay in one pod: the
    bots reach the LLM proxy on `127.0.0.1:8081`. The `run` recipe in
    the Justfile is the starting point.
11. The browser pod keeps its own Quadlet, the seccomp profile, a
    read-only root and the capabilities the chart gives it. Only the
    server talks to it, with the browser token.

## On the VM

12. 64-bit Rocky Linux, the memory cgroup switched on, SELinux
    enforcing. Rootful Podman. systemd starts and restarts the units.
    The VM runs nothing else, since the agent container is hostile.
13. Size the guest for the chart's limits: 512 MiB server, 3 GiB agent,
    2 GiB browser, plus SearXNG and ntfy. Those limits add up to more
    than 5 GiB. Leave the hypervisor host enough RAM to keep routing
    and its other work. Check with `free -h` on the guest and on the
    host before the first start of the stack.
14. nftables in place of the chart's NetworkPolicies: the agent and the
    browser reach the internet and DNS, not the LAN. The server also
    reaches the browser daemon, SearXNG, and the mail bridge if one is
    running. This is the main security risk and gets a test of its own.
15. The password, the API keys, the browser token and the vault key are
    Podman secrets for the server only. The browser pod gets the
    browser token and nothing else. The agent container gets no secret
    environment.
16. The web search (SearXNG) and ntfy run on the VM too. The cluster's
    copies of those are down with the cluster. Mail needs a mail bridge
    that is up while the cluster is down; until then there is no mail
    on the fallback.
17. Images are on the VM's disk before an outage. The cluster registry
    may be down with the cluster. Copy them over ssh, or pull them from
    a registry that stays up.
18. Put TLS in front of the server port. The cluster already terminates
    HTTPS; the fallback needs the same, or the clients that expect it
    will refuse.

## Decided: Quadlet, not Docker Compose

Podman is part of Rocky Linux, systemd starts and restarts everything,
and pods, secrets and SELinux labels work as in `just run`. A
configuration management tool copies the files and restarts the units.
Docker would come from a package source of its own, it writes firewall
rules by itself, which is awkward for the rule that the bots cannot
reach the LAN, and it has no pods.

## Still to verify

The offline restore and reverse-copy rehearsal do not exercise a live
cutover. Check client trust and phone delivery, resolve the outstanding
end-to-end failures and arrange an independent mail bridge before
depending on the fallback. Refresh the snapshot explicitly before use
when the primary is reachable.
