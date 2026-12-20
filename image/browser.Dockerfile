# assistants-browser: the image of the browser pod.
#
#   assistants-browserd  drives one Chromium (headless_shell) over a
#                        private pipe and offers the server an HTTP API;
#                        assigns a private uid to each Chromium process
#
# It is a separate image from image/Dockerfile on purpose: the browser
# runs web pages, so it gets its own pod, its own NetworkPolicy and
# nothing of the bots' toolbox (docs/browserd.md).
#
# Build from the repository root:
#   podman build -f image/browser.Dockerfile -t assistants-browser .
#
# The base is the same Fedora 45 as image/Dockerfile, pinned by digest.
ARG BASE=registry.fedoraproject.org/fedora@sha256:ca742fa57dc370e20ea71d18b362d94fef383e25defe303612d5ce40ecb58160

FROM ${BASE} AS build
RUN dnf install -y golang
WORKDIR /src
# The daemon uses the standard library only: no module download.
COPY go.mod go.sum ./
COPY cmd/assistants-browserd cmd/assistants-browserd
COPY internal/browser internal/browser
COPY internal/secrettext internal/secrettext
RUN CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /out/assistants-browserd ./cmd/assistants-browserd

FROM ${BASE}
# The Chromium this image is tested with (`just browser-test`). Fedora
# ships whatever is current, and a pinned base does not pin the package;
# so the build checks the major version and fails when it has moved on.
# Then: run the browser tests with the new one and bump this number.
# The exact version is written to /usr/share/assistants/chromium-version
# and shown by the daemon's /v1/status.
ARG CHROMIUM_MAJOR=159

LABEL org.opencontainers.image.title="assistants-browser" \
      org.opencontainers.image.description="The headless browser of the assistants' bots" \
      org.opencontainers.image.source="https://git.buetow.org/assistants" \
      org.opencontainers.image.licenses="MIT"

RUN <<'EOS'
set -eu
# chromium-headless is headless_shell: Chromium without a window system.
# tini reaps the helpers Chromium leaves behind (the daemon does not).
# The fonts make pages and screenshots look as they do on a desktop.
# Nothing else: no shell tools for a page that broke out to find.
dnf install -y --setopt=install_weak_deps=False \
    chromium-headless tini dejavu-sans-fonts dejavu-serif-fonts dejavu-sans-mono-fonts \
    google-noto-emoji-color-fonts liberation-fonts-all
dnf clean all
rm -rf /var/cache/dnf /var/cache/libdnf5
version=$(rpm -q --qf '%{VERSION}' chromium-headless)
case "$version" in
    "${CHROMIUM_MAJOR}".*) ;;
    *) echo "chromium-headless is ${version}; this image is tested with ${CHROMIUM_MAJOR}.x." \
            "Build with --build-arg CHROMIUM_MAJOR=${version%%.*}, run 'just browser-test', then bump the ARG." >&2
       exit 1 ;;
esac
install -d /usr/share/assistants
echo "$version" > /usr/share/assistants/chromium-version
fc-cache -f
useradd --no-create-home --uid 1002 --shell /sbin/nologin browser
EOS

COPY --from=build /out/assistants-browserd /usr/local/bin/
COPY LICENSE /usr/share/licenses/assistants/LICENSE

# The root file system is read-only in the pod; /tmp is an emptyDir.
# Chromium's profile, the downloads and the font cache all go there.
ENV ASSISTANTS_BROWSER_BIN=/usr/lib64/chromium-browser/headless_shell \
    ASSISTANTS_BROWSER_SCRATCH=/tmp/assistants-browser \
    HOME=/tmp
EXPOSE 8090
USER 0:0
CMD ["tini", "--", "/usr/local/bin/assistants-browserd"]
