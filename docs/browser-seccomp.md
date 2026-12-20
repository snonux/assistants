# The browser pod and seccomp

The browser pod (`browser.enabled` in the chart) runs Chromium with its
own sandbox: every page is rendered in a process that Chromium locks
into empty namespaces. To build that sandbox without privileges
Chromium needs three things the container runtime's default seccomp
profile refuses: `unshare` and `clone` with namespace flags, and
`chroot`. Under the default profile the browser does not start.

The chart has three answers, `browser.seccomp`:

| Value | The pod runs with | Chromium's sandbox | Needs |
|---|---|---|---|
| `localhost` (default) | the profile of this repository: the runtime's default plus the three calls | on | the profile file on every node the pod can land on |
| `unconfined` | no seccomp filter | on | nothing; fine for a single-node or lab cluster |
| `runtimeDefault-nosandbox` | the runtime's default filter | **off** | nothing; the last resort |

In all three the daemon starts as uid 0 with the capabilities to set
browser IDs, manage scratch ownership, and stop Chromium processes.
Each bot's Chromium runs as its own unprivileged user without
capabilities. The container keeps `allowPrivilegeEscalation: false`
and a read-only root filesystem, and the pod's NetworkPolicy lets it
reach the internet and DNS only.

Which to choose: `localhost` wherever you can put a file on the nodes.
`unconfined` gives up the syscall filter of this one pod but keeps the
sandbox between a web page and the container, which is the wall that
matters most here. `runtimeDefault-nosandbox` keeps the filter and gives
up that wall: a page that exploits the renderer is then in the
container under that bot's unprivileged UID. The daemon logs a warning
at every start in this mode.

## Installing the profile (`localhost`)

The profile is `deploy/seccomp/assistants-browser.json`. The kubelet
reads Localhost profiles from its seccomp directory, by default
`/var/lib/kubelet/seccomp/`; the chart's `browser.seccompProfile` is the
path below it (default `profiles/assistants-browser.json`).

On every node that may run the pod:

```sh
sudo mkdir -p /var/lib/kubelet/seccomp/profiles
sudo install -m 0644 deploy/seccomp/assistants-browser.json \
    /var/lib/kubelet/seccomp/profiles/assistants-browser.json
```

k3s uses the same path unless the kubelet was given another
`--root-dir`. No restart is needed: the file is read when the container
starts. Then:

```sh
helm upgrade --install <release> deploy/helm/assistants \
    --set browser.enabled=true --set browser.image.repository=<registry>/assistants-browser \
    ...
```

If the file is missing on the node the pod lands on, the container
stays in `CreateContainerError` with "cannot load seccomp profile".
Install the file there, or pin the pod to the nodes that have it.

The profile is generated, not written by hand: `tools/mkseccomp.py`
takes the default profile of the container runtime and adds the three
calls. Render it again when the runtime's default changes much (a new
major version of containerd or CRI-O), and install the new file.

## The Secret

With the browser the chart reads two more keys from
`secret.existingSecret`:

- `browser-token` (required): 32 or more random characters, for example
  `openssl rand -hex 32`. The server container and the browser pod get
  it; the agent container does not.
- `vault-key` (optional): the key the saved logins are encrypted with.
  Without it the server generates one and keeps it on the config
  volume, beside the vault; see [configuration.md](configuration.md).

## Checking

`kubectl logs deploy/<release>-browser` says at start which Chromium it
found and warns when the sandbox is off. `GET /api/info` on the server
answers `"browser": true` once the server is configured for the
daemon, and the server's log says "the browser daemon answers" when it
reached it. `ASSISTANTS_BROWSER_ALLOW_HOSTS` is a development switch
that lifts the browser's address rules; the chart refuses to render it.
