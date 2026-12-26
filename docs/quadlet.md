# Installing the fallback with Quadlet

Use a dedicated x86-64 Linux guest with rootful Podman (tested with
6.1.4), cgroup v2, SELinux enforcing and systemd. The [plan](vm-plan.md)
explains the one-writer rule. Always start with empty trial data.

## Prepare the guest

1. Load each image separately. Tag the server, browser, SearXNG and ntfy
   images respectively as `localhost/assistants:fallback`,
   `localhost/assistants-browser:fallback`, `localhost/assistants-search:fallback`
   and `localhost/assistants-ntfy:fallback`. Check the image IDs before
   starting. The units never pull. Keep the 2 GiB agent and 1536 MiB
   browser limits on a 5 GiB VM.
2. Install a oneshot `assistants-fence.service` that remains active after
   applying the guest firewall. Reserve the subnet in
   [assistants.network](../deploy/quadlet/assistants.network), or change
   it and the fence together. Check the actual subnet on existing networks.
   Permit established replies, pod DNS, required peers and public egress.
   Block new private, link-local and guest-host connections for both IP
   families except explicitly required services. Apply before starting
   containers. The server and agent share the network namespace. An
   exception for the server also admits bots, so keep authentication on
   the browser and other internal services.
3. Create rootful Podman secrets through stdin. Use the same
   `assistants-password` and `assistants-vault-key` as the primary.
   Provide `assistants-ollama`, `assistants-openrouter`,
   `assistants-browser-token` and `assistants-search-secret`. See
   [configuration](configuration.md) for provider selection. Remove a
   disabled provider's Secret line. Never put secrets in unit files.
4. Copy `deploy/seccomp/assistants-browser.json` into `/etc/assistants/`.
   Put SearXNG settings with JSON enabled at
   `/etc/assistants/searxng-settings.yml`. Create
   `/var/lib/assistants/searxng` owned by 977:977.
5. Precreate empty Podman volumes named `assistants-home`,
   `assistants-run`, `assistants-config` and `assistants-ntfy`.
   Set their **top-level** owners to 1000:1000, 1000:1000, 1001:1001 and
   10001:10001 respectively. Use mode 0750 except 0755 for config.
   Never recursively chown a restored home. The temporary volume is tmpfs.
6. Install the .target under `/etc/systemd/system/` and the remaining
   [Quadlet files](../deploy/quadlet/) under `/etc/containers/systemd/`.
   Adjust UTC, provider caps and the search engines to match the primary.
   Disable the previous startup unit. Run `systemctl daemon-reload`.
7. Terminate trusted HTTPS on the guest. Proxy the app to 127.0.0.1:18480
   and ntfy to 127.0.0.1:18481 with separate origins, WebSocket upgrades,
   unbuffered streaming and long read timeouts. Avoid logging URL paths.
   Arrange certificate renewal independently of a failover. Set
   `ASSISTANTS_PUBLIC_URL` to the guest URL, and both `NTFY_BASE_URL` and
   `ASSISTANTS_CONFIRM_PUSH_ORIGIN` to the HTTPS relay origin. Verify trust
   from the server container and the phone. Follow the [phone setup](install.md).
   Leave mail disabled until an independent bridge is available.

## Exercise and stop

Start manually with `systemctl start assistants.target`. Check all five
services and both pods. A target can be active while a service is failing.
Wait for HTTPS `/healthz`, then check authenticated `/api/info` without
logging the token. Check bot isolation, public connectivity, search and
relay delivery. Stop with `systemctl stop assistants.target`. Wait for
`podman ps` to show the stack has gone before touching the data.
Leave the target disabled at boot.

## Restoring a snapshot

Explicitly archive home and config only, preserving numeric owners, modes
and links. Exclude caches, sockets, temporary chats and storage sentinels.
A live copy may span writes. Reject failed transfers and compare the
offline restore with its archive. Keep the trial volumes separate.

For a real takeover confirm the primary cannot write or restart. With the
target stopped, use a fresh pair of Podman volumes. Restore both directory
trees into their mountpoints, preserving top-level modes and numeric owners.
Set the `VolumeName` in the installed home and config .volume files to
the new names. Stop the old volume units, reload systemd, then start the
target. Check the actual mounts, a known chat and vault access. Disable
scheduled jobs on the old host until failback is complete.

For failback, drain and stop the guest. Back up the stopped primary,
restore the guest's home and config to separate staging directories there,
verify ownership and contents, retain required storage sentinels and
switch both directories before restarting the primary. Keep the old data
until validation passes. Rehearse this on disposable storage first.
