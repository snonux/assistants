# assistants tasks. `just` lists them.

IMAGE := "localhost/assistants:dev"
STATICCHECK := "v0.8.2"
PORT := "18480"
# The app token of the local pod. It guards nothing but your own
# machine's loopback port; a real deployment gets its own from a Secret.
DEV_TOKEN := "dev-token-0123456789abcdef"
# The browser pod of local development: its image, its loopback port and
# the token the server would present to it. Like DEV_TOKEN it guards
# nothing but this machine's loopback.
BROWSER_IMAGE := "localhost/assistants-browser:dev"
BROWSER_PORT := "18490"
BROWSER_DEV_TOKEN := "dev-browser-token-0123456789abcdef0123456789"
# What a container of the browser image may do: what the chart's pod
# may do. Only the daemon's process and ownership capabilities, no
# privilege escalation, a read-only root, and the
# seccomp profile Chromium's sandbox needs (docs/browserd.md).
# The network the two local pods share, so that the server finds the
# browser pod by its name, as it finds the chart's Service. The agent
# container is in the server's pod and so on this network too, as in
# the cluster: what keeps it out of the browser is the token.
DEV_NET := "assistants-dev"
# What the agent container may do, here and in the chart: start as uid
# 0 with the two capabilities that let the runner start each bot under
# a Linux user of its own, and nothing else.
AGENT_LIMITS := "--user 0:0 --cap-drop=ALL --cap-add=SETUID --cap-add=SETGID --security-opt no-new-privileges"
AGENT_PRIVATE_TEMP := "--tmpfs /tmp:ro,mode=0555 --tmpfs /var/tmp:ro,mode=0555 --tmpfs /dev/shm:ro,mode=0555"
BROWSER_LIMITS := "--user 0:0 --cap-drop=ALL --cap-add=SETUID,SETGID,CHOWN,DAC_OVERRIDE,KILL --security-opt no-new-privileges --security-opt seccomp=deploy/seccomp/assistants-browser.json --read-only --tmpfs /tmp --shm-size=256m --memory=2048m"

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
# set here (a fraction for a test: 0.5). So is ASSISTANTS_DAILY_REQUESTS, the
# day's cap on model requests (3000 on a real server): a day of
# end-to-end runs asks for more (ASSISTANTS_DAILY_REQUESTS=20000 just run).
# ASSISTANTS_MAX_IMAGES (20 pictures a day) is passed on the same way.
# The server is told where the browser pod is and given its token; the
# agent container gets neither.
# The agent container starts as the chart starts it: uid 0 with the
# capabilities SETUID and SETGID and no other, no new privileges. The
# runner becomes uid 1000 and starts every bot under a uid of its own
# (rootless podman maps 65536 ids into the container, which holds them).
# BOT_USERS=off in the environment gives the pod of before: all bots as
# uid 1000, able to read each other.
run: image
    -podman pod rm -f assistants-dev
    podman network exists {{DEV_NET}} || podman network create {{DEV_NET}}
    podman volume exists assistants-dev-temp || podman volume create --opt type=tmpfs --opt device=tmpfs \
        --opt o=size=512m,mode=0750,uid=1000,gid=1000 assistants-dev-temp
    podman pod create --name assistants-dev --network {{DEV_NET}} -p 127.0.0.1:{{PORT}}:8080
    podman run -d --pod assistants-dev --name assistants-dev-agent {{ if env("BOT_USERS", "on") == "off" { "--user 1000 --cap-drop=ALL -e ASSISTANTS_BOT_USERS=off" } else { AGENT_LIMITS + " " + AGENT_PRIVATE_TEMP } }} \
        -v assistants-dev-home:/home/agent -v assistants-dev-config:/config:ro \
        -v assistants-dev-run:/run/assistants -v assistants-dev-temp:/run/assistants-temp \
        {{IMAGE}} tini -- assistants-runner
    podman run -d --pod assistants-dev --name assistants-dev-server --user 1001 --group-add 1000 \
        -v assistants-dev-home:/home/agent:ro -v assistants-dev-config:/config \
        -v assistants-dev-run:/run/assistants -v assistants-dev-temp:/run/assistants-temp:ro \
        -e ASSISTANTS_PASSWORD={{DEV_TOKEN}} -e OLLAMA_API_KEY -e OPENROUTER_API_KEY \
        -e ASSISTANTS_TEMP_TTL_MINUTES -e ASSISTANTS_DAILY_REQUESTS -e ASSISTANTS_MAX_IMAGES -e ASSISTANTS_MCP_FIXTURE \
        -e ASSISTANTS_BROWSER_URL=http://assistants-browser-dev:8090 -e ASSISTANTS_BROWSER_TOKEN={{BROWSER_DEV_TOKEN}} \
        {{IMAGE}} assistantsd
    @echo "open http://127.0.0.1:{{PORT}}/  (password: {{DEV_TOKEN}})"
    # The browser is its own pod, as in the chart. A failure here (say,
    # Fedora moved Chromium on and the image's version check refuses)
    # must not keep the rest of the pod from development.
    -just browser-run

stop:
    -podman pod rm -f assistants-dev
    -podman pod rm -f assistants-browser-dev

# Build the browser pod's image: Chromium (headless_shell) and
# assistants-browserd. Prints the Chromium version it carries.
browser-image:
    podman build --format docker -f image/browser.Dockerfile -t {{BROWSER_IMAGE}} .
    @podman run --rm {{BROWSER_IMAGE}} cat /usr/share/assistants/chromium-version

# Run the browser daemon locally on 127.0.0.1:BROWSER_PORT under the
# pod's restrictions, together with the fixture site (two origins on the
# pod's loopback, also published on 18701 and 18702 for tests that ask
# the site what it received). The fixture is on the daemon's allow list:
# that switch is for exactly this and nothing else. Never publish the port.
browser-run: browser-image
    CGO_ENABLED=0 go build -trimpath -o bin/assistants-browser-fixture ./internal/browser/fixture/cmd
    -podman pod rm -f assistants-browser-dev
    podman network exists {{DEV_NET}} || podman network create {{DEV_NET}}
    podman pod create --name assistants-browser-dev --network {{DEV_NET}} -p 127.0.0.1:{{BROWSER_PORT}}:8090 \
        -p 127.0.0.1:18701:8701 -p 127.0.0.1:18702:8702
    podman run -d --pod assistants-browser-dev --name assistants-browser-dev-fixture --user 1002:1002 --cap-drop=ALL \
        --read-only -v ./bin/assistants-browser-fixture:/fixture:ro,z {{BROWSER_IMAGE}} \
        /fixture -a 0.0.0.0:8701 -b 0.0.0.0:8702 -internal 127.0.0.1:8703
    podman run -d --pod assistants-browser-dev --name assistants-browser-dev-browserd {{BROWSER_LIMITS}} \
        -e ASSISTANTS_BROWSER_TOKEN={{BROWSER_DEV_TOKEN}} \
        -e ASSISTANTS_BROWSER_ALLOW_HOSTS=127.0.0.1:8701,localhost:8702,127.0.0.1:8702 \
        {{BROWSER_IMAGE}}
    @echo "browserd: http://127.0.0.1:{{BROWSER_PORT}}  (token: {{BROWSER_DEV_TOKEN}}); fixture: http://127.0.0.1:8701 inside the pod"

# The browser tests (internal/browser) inside the browser image, with
# the image's own Chromium and under the pod's restrictions. `just test`
# runs them too where a Chromium is installed, but only this run says
# that the sandbox, the fonts and headless_shell behave as shipped.
browser-test: browser-image
    CGO_ENABLED=0 go test -c -o bin/browser.test ./internal/browser
    podman run --rm {{BROWSER_LIMITS}} -v ./bin/browser.test:/browser.test:ro,z {{BROWSER_IMAGE}} \
        tini -- /browser.test -test.count=1 -test.timeout=15m

# The small-model check of the browser tool against the running browser
# pod (`just browser-run` first): tasks on the fixture site with gemma4
# and qwen4. Talks to real models; RUNS and TASKS bound the cost.
browser-tasks runs="1" tasks="1,2,3,4,5":
    BROWSERD_URL=http://127.0.0.1:{{BROWSER_PORT}} BROWSERD_TOKEN={{BROWSER_DEV_TOKEN}} \
        FIXTURE_URL=http://127.0.0.1:8701 FIXTURE_CONTROL=http://127.0.0.1:18701 \
        go test -count=1 -tags e2e -timeout 30m -v ./e2e/browsertasks/ -runs {{runs}} -tasks {{tasks}}

# The acceptance suite of the browser tool through the real path (bot,
# extension, server, daemon) against the pod of `just run`: fifteen
# tasks and one chain of five steps on the fixture site, with gemma4
# and qwen4. Talks to real models: BUDGET is the most model requests
# per model; tasks that no longer fit are not started and are named.
browser-accept runs="1" budget="120" tasks="all" models="gemma4,qwen4":
    ASSISTANTS_URL=http://127.0.0.1:{{PORT}} ASSISTANTS_TOKEN={{DEV_TOKEN}} \
        FIXTURE_URL=http://127.0.0.1:8701 FIXTURE_CONTROL=http://127.0.0.1:18701 \
        go test -count=1 -tags e2e -timeout 90m -v -run TestBrowserAcceptance ./e2e/browsertasks/ \
        -runs {{runs}} -budget {{budget}} -tasks {{tasks}} -models {{models}}

# Stop the pod and delete its volumes (bots, chats, memory).
clean: stop
    -podman volume rm assistants-dev-home assistants-dev-config assistants-dev-run assistants-dev-temp
    -podman network rm {{DEV_NET}}

# Unit tests, the web type check, the chart tests and helm lint. The
# logo is embedded in two places (go:embed cannot reach assets/); cmp
# keeps the copies honest.
test: web
    gofmt -l . | (! grep .)
    cmp assets/logo.svg internal/api/logo.svg
    cmp assets/logo.svg web/static/logo.svg
    go vet -tags e2e ./...
    # Keep a local copy for machines without staticcheck on PATH.
    command -v staticcheck >/dev/null || test -x bin/{{STATICCHECK}}/staticcheck || \
        GOBIN="$PWD/bin/{{STATICCHECK}}" go install honnef.co/go/tools/cmd/staticcheck@{{STATICCHECK}}
    PATH="$PATH:$PWD/bin/{{STATICCHECK}}" staticcheck -tags e2e ./...
    go test ./...
    node --test web/test/*_test.mjs
    # The bots' extensions' pure logic (Node 22.18+ runs TypeScript as it is).
    node --test agent/pi/extensions/*.test.ts agent/pi/extensions/mac-studio-sim/*.test.ts
    python3 -m unittest -q tests/chart_test.py tests/quadlet_test.py
    helm lint deploy/helm/assistants

# End-to-end check against the local pod (`just run` first), with a
# cheap model: chat, memory, web search, images, two clients, resume.
e2e-local:
    ASSISTANTS_URL=http://127.0.0.1:{{PORT}} ASSISTANTS_TOKEN={{DEV_TOKEN}} go test -count=1 -tags e2e -timeout 20m ./e2e/

# The runner's tests (internal/runner) inside the image, started as the
# pod starts the agent container: uid 0 with SETUID and SETGID only.
# `just test` runs the same tests without privileges, where nothing can
# switch users; only this run has real bots under real uids, tries one
# against the other, and migrates an old home.
runner-test:
    CGO_ENABLED=0 go test -c -o bin/runner.test ./internal/runner
    podman run --rm {{AGENT_LIMITS}} {{AGENT_PRIVATE_TEMP}} -e TMPDIR=/run/assistants-scratch \
        -e ASSISTANTS_TEST_PRIVATE_TEMP=1 -v ./bin/runner.test:/runner.test:ro,z {{IMAGE}} \
        tini -- /runner.test -test.count=1 -test.v

# Test an old home through isolated runner and server containers, without a model key.
e2e-migration $E2E_MIGRATION_IMAGE=IMAGE:
    go test -count=1 -tags e2e -timeout 3m -run '^TestSecurityHomeMigration$' ./e2e/

# The security checks against the local pod: what a bot's bash can and
# cannot reach, also of another bot. The runner's privileged tests first.
e2e-security: runner-test
    ASSISTANTS_URL=http://127.0.0.1:{{PORT}} ASSISTANTS_TOKEN={{DEV_TOKEN}} E2E_BROWSER_TOKEN={{BROWSER_DEV_TOKEN}} \
        E2E_LOGS="podman logs assistants-dev-server; podman logs assistants-browser-dev-browserd" \
        go test -count=1 -tags e2e -timeout 20m -run Security ./e2e/

# Browser check of the web UI against the local pod (headless Chrome).
e2e-web:
    python3 e2e/web_e2e.py http://127.0.0.1:{{PORT}} {{DEV_TOKEN}}

# Direct mode against the real OpenRouter: the web search itself, then the
# terminal client with the local pod (`just run` and a build first). Needs
# OPENROUTER_API_KEY and costs a few cents.
e2e-direct:
    go test -count=1 -tags e2e -run Live ./internal/direct
    ASSISTANTS_DIRECT_E2E=1 ASSISTANTS_URL=http://127.0.0.1:{{PORT}} ASSISTANTS_PASSWORD={{DEV_TOKEN}} \
        python3 -m unittest -v -k direct e2e/terminal_e2e.py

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

# Two isolated servers with private journals, test certificates and synthetic data.
sync-test: image
    bash e2e/sync.sh {{IMAGE}}
