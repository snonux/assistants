# assistants tasks. `just` lists them.

IMAGE := "localhost/assistants:dev"
PORT := "18480"
# The app token of the local pod. It guards nothing but your own
# machine's loopback port; a real deployment gets its own from a Secret.
DEV_TOKEN := "dev-token-0123456789abcdef"

default:
    @just --list

# Compile the web UI's TypeScript into web/dist, which the server embeds.
web:
    tsc -p web

# Build the three binaries into ./bin.
build: web
    go build -o bin/ ./cmd/...

# Build the image (context: the repository root).
image:
    podman build --format docker -f image/Dockerfile -t {{IMAGE}} .

# Run both containers locally as a podman pod on 127.0.0.1:PORT, with
# the API keys taken from this shell's environment (OLLAMA_API_KEY,
# OPENROUTER_API_KEY). Only the server container gets them. Never
# publish this port.
# The scratch of the temporary chats is a tmpfs volume, as it is a
# memory-medium emptyDir in the chart: the server makes no temporary
# chats on a disk. ASSISTANTS_TEMP_TTL_MINUTES is passed on when it is
# set here (a fraction for a test: 0.5).
run: image
    -podman pod rm -f assistants-dev
    podman volume exists assistants-dev-temp || podman volume create --opt type=tmpfs --opt device=tmpfs \
        --opt o=size=512m,mode=0750,uid=1000,gid=1000 assistants-dev-temp
    podman pod create --name assistants-dev -p 127.0.0.1:{{PORT}}:8080
    podman run -d --pod assistants-dev --name assistants-dev-agent --user 1000 \
        -v assistants-dev-home:/home/agent -v assistants-dev-config:/config:ro \
        -v assistants-dev-run:/run/assistants -v assistants-dev-temp:/run/assistants-temp \
        {{IMAGE}} tini -- assistants-runner
    podman run -d --pod assistants-dev --name assistants-dev-server --user 1001 --group-add 1000 \
        -v assistants-dev-home:/home/agent:ro -v assistants-dev-config:/config \
        -v assistants-dev-run:/run/assistants -v assistants-dev-temp:/run/assistants-temp:ro \
        -e ASSISTANTS_PASSWORD={{DEV_TOKEN}} -e OLLAMA_API_KEY -e OPENROUTER_API_KEY \
        -e ASSISTANTS_TEMP_TTL_MINUTES \
        {{IMAGE}} assistantsd
    @echo "open http://127.0.0.1:{{PORT}}/  (password: {{DEV_TOKEN}})"

stop:
    -podman pod rm -f assistants-dev

# Stop the pod and delete its volumes (bots, chats, memory).
clean: stop
    -podman volume rm assistants-dev-home assistants-dev-config assistants-dev-run assistants-dev-temp

# Unit tests, the web type check, the chart tests and helm lint. The
# logo is embedded in two places (go:embed cannot reach assets/); cmp
# keeps the copies honest.
test: web
    gofmt -l . | (! grep .)
    cmp assets/logo.svg internal/api/logo.svg
    cmp assets/logo.svg web/static/logo.svg
    go vet -tags e2e ./...
    go test ./...
    node --test web/test/*_test.mjs
    python3 -m unittest -q tests/chart_test.py
    helm lint deploy/helm/assistants

# End-to-end check against the local pod (`just run` first), with a
# cheap model: chat, memory, web search, images, two clients, resume.
e2e-local:
    ASSISTANTS_URL=http://127.0.0.1:{{PORT}} ASSISTANTS_TOKEN={{DEV_TOKEN}} go test -count=1 -tags e2e -timeout 20m ./e2e/

# The security checks against the local pod: what a bot's bash can and
# cannot reach.
e2e-security:
    ASSISTANTS_URL=http://127.0.0.1:{{PORT}} ASSISTANTS_TOKEN={{DEV_TOKEN}} go test -count=1 -tags e2e -timeout 20m -run Security ./e2e/

# Browser check of the web UI against the local pod (headless Chrome).
e2e-web:
    python3 e2e/web_e2e.py http://127.0.0.1:{{PORT}} {{DEV_TOKEN}}

# Regenerate assets/screenshot.png from the local pod.
screenshot:
    python3 tools/screenshot.py http://127.0.0.1:{{PORT}} {{DEV_TOKEN}} assets/screenshot.png

# Android app: static analysis, then unit and widget tests on a fake
# server (no device, no network).
android-test:
    cd assistants-android && flutter analyze && flutter test

# Android app: its API client over real sockets against the local pod.
android-e2e:
    cd assistants-android && ASSISTANTS_URL=http://127.0.0.1:{{PORT}} ASSISTANTS_TOKEN={{DEV_TOKEN}} flutter test test_e2e

# Android app: retake the store listing's screenshots in an emulator
# against the local pod (`just run` first). Creates and deletes the bots
# "Coach" and "Chef" there and asks a real model three short questions.
android-screenshots device:
    cd assistants-android && flutter drive --driver=test_driver/integration_test.dart \
        --target=integration_test/screenshots_test.dart -d {{device}} \
        --dart-define=ASSISTANTS_URL=http://10.0.2.2:{{PORT}} \
        --dart-define=ASSISTANTS_TOKEN={{DEV_TOKEN}}
