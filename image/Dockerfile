# assistants: one image for both containers of the pod.
#
#   assistantsd        the server (API, web UI, LLM proxy); uid 1001, holds the secrets
#   assistants-runner  runs the bots' pi processes, each bot under a uid of
#                      its own (20000 and up); it is started as uid 0 with
#                      the capabilities SETUID and SETGID only, becomes uid
#                      1000 at once and holds no secret
#
# Build from the repository root: podman build -f image/Dockerfile -t assistants .
#
# The base is Fedora 45, pinned by digest (linux/amd64); pass
# --build-arg BASE=... for another arch or a newer release.
ARG BASE=registry.fedoraproject.org/fedora@sha256:ca742fa57dc370e20ea71d18b362d94fef383e25defe303612d5ce40ecb58160

FROM ${BASE} AS build
# TypeScript is pinned with its comment: bump both together.
ARG TYPESCRIPT_VERSION=6.0.2
RUN dnf install -y golang nodejs-npm && npm install -g "typescript@${TYPESCRIPT_VERSION}"
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The web UI's scripts are compiled first: the server embeds web/dist.
RUN tsc -p web && CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /out/ ./cmd/...

FROM ${BASE}
# pi is pinned: the RPC protocol, the session format and the extension
# API this program relies on are pi's, and are tested against this
# release (internal/pirpc/testdata is a transcript of it).
ARG PI_VERSION=1.10.0

LABEL org.opencontainers.image.title="assistants" \
      org.opencontainers.image.description="Personal LLM bots with a web UI, an Android app and a terminal client" \
      org.opencontainers.image.source="https://git.buetow.org/assistants" \
      org.opencontainers.image.licenses="MIT"

RUN <<'EOS'
set -eu
# tini reaps what the bots' bash leaves behind. The rest is the bots'
# toolbox: poppler-utils and pandoc also convert uploaded documents.
dnf install -y --setopt=install_weak_deps=False \
    nodejs-npm tini bash git curl jq ripgrep fd-find python3 poppler-utils pandoc ImageMagick \
    less file findutils procps-ng tar unzip which hostname
npm install -g "@earendil-works/pi-coding-agent@${PI_VERSION}"
npm cache clean --force
dnf clean all
rm -rf /var/cache/dnf /var/cache/libdnf5
# Two accounts, so that the kernel keeps the bots away from the server:
# its environment, its files and the Secret mounted for it. The bots'
# own users (one per bot, so that the kernel keeps them away from each
# other too) have no entry here: they are numbers the runner hands out
# (internal/runner/users.go), and nothing in the image needs their names.
useradd --create-home --uid 1000 --shell /bin/bash agent
useradd --no-create-home --uid 1001 --shell /sbin/nologin assistantsd
# The server reads the bots' home (chat history, memory) as a member of
# the agent's group, which no bot is in. It never writes there; the pod
# mounts the home read-only for it. The runner sets the modes of this
# and the other mount points when it starts (internal/runner/layout.go).
chmod 0750 /home/agent
# Mount points with their owners; a fresh volume takes them over.
install -d -o agent -g agent /run/assistants
# The runner creates the per-bot scratch under this mount point.
install -d -o agent -g agent -m 0751 /run/assistants-scratch
# The scratch of the temporary chats: the pod mounts a memory-only
# volume here. Without one the server makes no temporary chats (this
# directory is on a disk, and it checks).
install -d -o agent -g agent -m 0750 /run/assistants-temp
install -d -o assistantsd -g assistantsd /config
EOS

COPY --from=build /out/assistantsd /out/assistants-runner /out/assistants /usr/local/bin/
# The baked configuration: pi's models and extensions, default skills
# and prompts. assistantsd copies it to the config volume on start.
COPY agent/ /usr/share/assistants/agent/
COPY LICENSE /usr/share/licenses/assistants/LICENSE

ENV ASSISTANTS_HOME=/home/agent \
    ASSISTANTS_CONFIG=/config \
    ASSISTANTS_RUNNER_SOCKET=/run/assistants/runner.sock
EXPOSE 8080
# The pod names the command per container; alone, the image is the server.
USER 1001
CMD ["/usr/local/bin/assistantsd"]
