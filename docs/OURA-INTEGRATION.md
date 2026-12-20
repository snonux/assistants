# Connect Oura to Assistants

Review the [privacy policy](privacy.md) and [terms of service](terms.md) before connecting. Check whether your chat storage and model provider meet Oura's data handling requirements.

## Connect from the terminal

Use the same personal app and redirect URI as `oura-today`. The viewer
keeps its login in memory, so Assistants needs its own consent.

1. In [Oura My Applications](https://cloud.ouraring.com/oauth/applications),
   register `http://localhost:18733/callback` exactly. Close the standalone
   viewer so the terminal client can listen on that port.
2. Run `assistants oura connect` on the computer with your browser.
   Enter the app ID and secret at the prompts. Open the printed link
   within ten minutes and approve the desired scopes. The local listener
   sends the code to your Assistants server and exits. Changing the app
   credentials or redirect URI clears any previous authorization.
   To retry with the saved app, press Enter at the client ID prompt.
   To correct a secret, enter the client ID again and supply the new secret.
3. Run `assistants oura status` to check stored authorization. This does
   not test live access.
4. Run `assistants oura enable <bot>` with a bot name or ID, or select
   `oura` in the bot’s skills in the web or Android client. Other skills
   stay enabled. Use `assistants oura disable <bot>` to stop future reads,
   including in open chats. Previous messages remain in history.

Ask “How many steps and workouts have synced today?” or “Compare my
sleep and readiness over the past seven days.” The tool covers up to
14 calendar days including today. For a food budget, also enable
`nutrition` and give the bot your target.

## Connect through the owner API

Register a personal OAuth app as described below. Keep its credentials
out of chat, prompts and the agent home. Use an authenticated HTTP
client over HTTPS with the [owner API](API.md#oura).

1. Send the app credentials and registered redirect URI to `PUT /api/oura`.
2. Open the URL returned by `GET /api/oura/authorize-url`. Approve the
   desired scopes. Activity uses `daily` and workouts use `workout`.
   Health mode can also use `personal`, `spo2`, `stress` and `heart_health`.
3. Send both the code and state from the redirect to
   `POST /api/oura/exchange`. Check `GET /api/oura` for stored authorization.
   Repeat consent to add missing scopes.
4. Enable `oura` on the intended bot. Any bot with
   `oura` can read the owner's authorized data. Tool results enter model
   context and may appear in chat history. Remove the skill to stop
   future reads by that bot, or revoke the app at Oura.

The Go server stores credentials in `<config>/oura` (0700, files 0600).
Use one server per grant because refresh tokens rotate. No separate
sync script or timer is needed. See [Oura OAuth](https://cloud.ouraring.com/docs/authentication),
[API v2](https://cloud.ouraring.com/v2/docs) and
[activity estimates](https://support.ouraring.com/hc/en-us/articles/360025576833-How-Oura-Measures-Steps-Activity).

## Standalone Python reference

The following example is independent of Assistants. Its example scope
list omits workouts. Do not share token files between the two systems.

## 1. Overview & Architecture

This integration pulls your biometric and sleep data directly from Oura's official v2 REST API with no third-party aggregators, no SaaS middlemen, and zero external Python dependencies.

- **Direct Oura API v2:** Talks straight to `https://api.ouraring.com/v2/usercollection/*`.
- **OAuth 2.0 Authorization Code Flow:** Oura deprecated Personal Access Tokens (PATs) in December 2025, making OAuth 2.0 the only supported authentication method. You register your own personal OAuth app in the Oura Developer Portal and keep all credentials local.
- **Pure Python Stdlib (Python 3.10+):** Uses only `urllib`, `json`, `os`, `sys`, `time`, `datetime`, and `pathlib`. No `pip`, no `venv`, no supply-chain bloat.
- **Strictly Read-Only:** Oura API v2 does not support writing data back to your Oura account (you cannot push food logs, custom workouts, or tags back to Oura).

```text
+-----------------------------------+        HTTPS (OAuth 2.0 Bearer)        +---------------------------+
| /workspace/oura-sync/             | -------------------------------------> | https://api.ouraring.com  |
|  ├── oura.py        (0755)        | <------------------------------------- |  ├── /oauth/token         |
|  ├── config.json    (0600, R/O)   |         JSON (read-only metrics)       |  └── /v2/usercollection/* |
|  └── tokens.json    (0600, R/W)   |                                        +---------------------------+
+-----------------------------------+
```

---

## 2. Prerequisites & Oura Developer App Setup

### Prerequisites
- **Python 3.10+** (the script uses `dict | None` union type syntax).
- An **Oura Ring** account with an active Oura membership (required for full v2 endpoints).
- A browser for the one-time OAuth consent click.

### Register a Personal OAuth2 App
1. Sign in to the Oura Developer Portal:
   `https://cloud.ouraring.com/oauth/applications`
2. Click **Create New Application**.
3. Fill in the application details:
   - **Application Name:** e.g. `oura-personal-sync`
   - **Privacy Policy** and **Terms of Service** require public links. Review the [privacy policy](privacy.md) and [terms of service](terms.md) and use their public URLs if they describe your installation.
   - **Redirect URI:** e.g. `http://localhost:8080/callback`
     - *Note:* You do **not** need a local HTTP server running on port 8080. During the one-time authorization step, Oura redirects your browser to this URL with `?code=...` in the address bar; you simply copy the `code` value from the URL.
     - The Redirect URI in the portal must match `redirect_uri` in `config.json` **byte-for-byte** (scheme, host, port, path, and trailing slash).
4. Save the application and copy the generated **Client ID** and **Client Secret**.

### OAuth 2.0 Scopes
Oura enforces scopes per data type. Request all scopes needed by the endpoints you plan to query:

| Scope | Endpoints Covered | Required by `oura.py`? |
| :--- | :--- | :--- |
| `personal` | `personal_info` (age, height, weight, biological sex, email) | Yes |
| `daily` | `daily_readiness`, `daily_sleep`, `daily_activity`, `sleep` | Yes |
| `spo2` | `daily_spo2` (overnight blood-oxygen average) | Yes |
| `heart_health` | `daily_cardiovascular_age`, `vO2_max` | Yes |
| `stress` | `daily_stress` (daytime stress / recovery) | Yes |
| `heartrate` | Time-series heart rate (`/heartrate`) | Optional |
| `workout` | Workouts (`/workout`) | Optional |
| `session` | Guided/unguided sessions (`/session`) | Optional |
| `tag` | User tags (`/enhanced_tag`) | Optional |
| `email` | Account email | Optional |

> **Note:** A token refresh cannot add new scopes to an existing grant. If you add scopes later, update them in the Developer Portal and re-run the one-time authorization flow.

---

## 3. Directory Structure & Configuration

### Layout
```text
/workspace/oura-sync/
├── oura.py        # Executable Python CLI (0755)
├── config.json    # Static OAuth client credentials (0600)
└── tokens.json    # Auto-managed access & refresh tokens (0600)
```

*(If you deploy to another path such as `/opt/oura-sync` or `~/oura-sync`, update `BASE_DIR` at the top of `oura.py`.)*

### Create the Directory & `config.json`
```bash
mkdir -p /workspace/oura-sync
chmod 700 /workspace/oura-sync

cat << 'EOF' > /workspace/oura-sync/config.json
{
  "client_id": "YOUR_CLIENT_ID",
  "client_secret": "YOUR_CLIENT_SECRET",
  "redirect_uri": "YOUR_REDIRECT_URI"
}
EOF

chmod 600 /workspace/oura-sync/config.json
```

Replace the placeholders:
- `YOUR_CLIENT_ID` — Client ID from the Oura Developer Portal.
- `YOUR_CLIENT_SECRET` — Client Secret from the Oura Developer Portal.
- `YOUR_REDIRECT_URI` — Exact redirect URI registered in the portal (e.g. `http://localhost:8080/callback`).

### `tokens.json` Schema (Auto-Generated)
Do **not** create `tokens.json` by hand — `oura.py exchange` creates it automatically with `0600` permissions. For reference, its structure looks like this:

```json
{
  "token_type": "bearer",
  "access_token": "YOUR_ACCESS_TOKEN",
  "expires_in": 86400,
  "refresh_token": "YOUR_REFRESH_TOKEN",
  "obtained_at": 1766150400,
  "expires_at": 1766236680
}
```

### Security Notes
- **Permissions:** Keep the directory `0700` and both JSON files `0600`. `oura.py` enforces `0600` on every write to `tokens.json`.
- **Never commit secrets:** If this directory lives inside a git repo, add:
  ```gitignore
  config.json
  tokens.json
  tokens.tmp
  ```
- **k3s / Containers:** Mount `config.json` from a Kubernetes `Secret` (read-only is fine), but store `tokens.json` on a **writable PVC** (or Secret updated by the job), because Oura rotates `refresh_token` on every refresh.

---

## 4. One-Time OAuth 2.0 Authorization Flow

### Step 1: Build the Authorization URL
The Oura authorization endpoint is:
```text
https://cloud.ouraring.com/oauth/authorize
  ?response_type=code
  &client_id=YOUR_CLIENT_ID
  &redirect_uri=YOUR_URL_ENCODED_REDIRECT_URI
  &scope=personal%20daily%20spo2%20heart_health%20stress
  &state=oura-sync-init
```

To generate the exact URL directly from your `config.json` without pasting credentials into your shell history:

```bash
python3 - << 'EOF'
import json, secrets, urllib.parse
cfg = json.load(open("/workspace/oura-sync/config.json"))
params = {
    "response_type": "code",
    "client_id": cfg["client_id"],
    "redirect_uri": cfg["redirect_uri"],
    "scope": "personal daily spo2 heart_health stress",
    "state": secrets.token_urlsafe(16),
}
print("https://cloud.ouraring.com/oauth/authorize?" + urllib.parse.urlencode(params))
EOF
```

### Step 2: Approve in Browser & Capture `code`
1. Open the printed URL in your browser and sign in to your Oura account.
2. Review the requested read-only scopes and click **Accept**.
3. Your browser will redirect to your `redirect_uri`, for example:
   ```text
   http://localhost:8080/callback?code=YOUR_ONE_TIME_AUTH_CODE&state=...
   ```
   *(If nothing is listening on `localhost:8080`, the browser will show "Unable to connect" — that is completely normal. The `code` is still in the address bar.)*
4. Copy the `code` query parameter value (everything between `code=` and `&state=`).

### Step 3: Exchange the Code for Tokens
Authorization codes are short-lived and single-use. Run the exchange immediately:

```bash
python3 /workspace/oura-sync/oura.py exchange 'YOUR_ONE_TIME_AUTH_CODE'
```

Expected output:
```json
{"status": "ok", "expires_in": 86400, "has_refresh_token": true}
```

`/workspace/oura-sync/tokens.json` is now populated with `0600` permissions, and all subsequent refreshes happen automatically.

---

## 5. The Python Script (`oura.py`)

Save the following script to `/workspace/oura-sync/oura.py` and make it executable (`chmod 755 /workspace/oura-sync/oura.py`):

```python
#!/usr/bin/env python3
import json
import os
import sys
import time
import urllib.parse
import urllib.request
import urllib.error
from datetime import date, timedelta
from pathlib import Path

BASE_DIR = Path("/workspace/oura-sync")
CONFIG_PATH = BASE_DIR / "config.json"
TOKENS_PATH = BASE_DIR / "tokens.json"
TOKEN_URL = "https://api.ouraring.com/oauth/token"
API_BASE = "https://api.ouraring.com/v2/usercollection"
UA = "DoctorJane/1.0"


def load_json(path: Path):
    with open(path, "r", encoding="utf-8") as f:
        return json.load(f)


def save_tokens(data: dict):
    now = int(time.time())
    expires_in = int(data.get("expires_in", 86400))
    data["obtained_at"] = now
    data["expires_at"] = now + expires_in - 120
    tmp = TOKENS_PATH.with_suffix(".tmp")
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2)
    os.chmod(tmp, 0o600)
    os.replace(tmp, TOKENS_PATH)
    os.chmod(TOKENS_PATH, 0o600)
    return data


def post_token(params: dict) -> dict:
    body = urllib.parse.urlencode(params).encode("utf-8")
    req = urllib.request.Request(
        TOKEN_URL,
        data=body,
        headers={
            "Content-Type": "application/x-www-form-urlencoded",
            "User-Agent": UA,
        },
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=20) as resp:
        return json.loads(resp.read().decode("utf-8"))


def exchange_code(code: str):
    cfg = load_json(CONFIG_PATH)
    data = post_token(
        {
            "grant_type": "authorization_code",
            "code": code,
            "redirect_uri": cfg["redirect_uri"],
            "client_id": cfg["client_id"],
            "client_secret": cfg["client_secret"],
        }
    )
    save_tokens(data)
    print(json.dumps({"status": "ok", "expires_in": data.get("expires_in"), "has_refresh_token": bool(data.get("refresh_token"))}))


def refresh_tokens() -> dict:
    cfg = load_json(CONFIG_PATH)
    tok = load_json(TOKENS_PATH)
    data = post_token(
        {
            "grant_type": "refresh_token",
            "refresh_token": tok["refresh_token"],
            "client_id": cfg["client_id"],
            "client_secret": cfg["client_secret"],
        }
    )
    return save_tokens(data)


def get_access_token() -> str:
    tok = load_json(TOKENS_PATH)
    if int(time.time()) >= int(tok.get("expires_at", 0)):
        tok = refresh_tokens()
    return tok["access_token"]


def api_get(endpoint: str, params: dict | None = None, retry: bool = True):
    token = get_access_token()
    url = f"{API_BASE}/{endpoint}"
    if params:
        url += "?" + urllib.parse.urlencode(params)
    req = urllib.request.Request(
        url,
        headers={
            "Authorization": f"Bearer {token}",
            "User-Agent": UA,
        },
        method="GET",
    )
    try:
        with urllib.request.urlopen(req, timeout=20) as resp:
            return json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        if e.code == 401 and retry:
            refresh_tokens()
            return api_get(endpoint, params=params, retry=False)
        return {"error": e.code, "detail": e.read().decode("utf-8", errors="replace")}


def summary(days: int = 7):
    end = date.today()
    start = end - timedelta(days=days)
    q = {"start_date": start.isoformat(), "end_date": end.isoformat()}
    out = {
        "range": q,
        "personal_info": api_get("personal_info"),
        "daily_readiness": api_get("daily_readiness", q),
        "daily_sleep": api_get("daily_sleep", q),
        "daily_activity": api_get("daily_activity", q),
        "daily_stress": api_get("daily_stress", q),
        "daily_spo2": api_get("daily_spo2", q),
        "daily_cardiovascular_age": api_get("daily_cardiovascular_age", q),
        "vO2_max": api_get("vO2_max", q),
        "sleep": api_get("sleep", q),
    }
    print(json.dumps(out, indent=2))


if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else "summary"
    if cmd == "exchange":
        exchange_code(sys.argv[2])
    elif cmd == "refresh":
        d = refresh_tokens()
        print(json.dumps({"status": "refreshed", "expires_in": d.get("expires_in")}))
    elif cmd == "summary":
        days = int(sys.argv[2]) if len(sys.argv) > 2 else 7
        summary(days)
    else:
        print(f"Unknown command: {cmd}", file=sys.stderr)
        sys.exit(1)
```

### How Token Handling & Safety Work
- **Proactive refresh (120s buffer):** `save_tokens()` records `expires_at = now + expires_in - 120`. Before every request, `get_access_token()` checks `time.time() >= expires_at` and refreshes early so tokens do not expire mid-batch.
- **Reactive `401` retry:** If Oura still rejects a token with `HTTP 401`, `api_get()` calls `refresh_tokens()` and retries the request once (`retry=False` prevents an infinite loop). Other HTTP errors (e.g. `403` for a missing scope) are returned inline as `{"error": code, "detail": ...}` instead of crashing the whole summary.
- **Atomic `0600` writes:** `save_tokens()` writes the new JSON to `tokens.tmp`, applies `chmod 0600`, atomically swaps it onto `tokens.json` via `os.replace()`, and re-applies `0600`. Because Oura rotates refresh tokens on every refresh, an interrupted non-atomic write would permanently lose the new refresh token and force re-authorization.
- **Timeouts:** Every HTTP call uses `timeout=20` seconds so automated jobs cannot hang indefinitely.

---

## 6. Endpoints & Data Returned

All endpoints are queried under `https://api.ouraring.com/v2/usercollection/<endpoint>`. Every date-scoped endpoint returns `{"data": [...], "next_token": null | "..."}`.

| Endpoint | Date Params | Required Scope | What It Returns |
| :--- | :--- | :--- | :--- |
| `personal_info` | None | `personal` | User profile: `age`, `weight`, `height`, `biological_sex`, `email`. |
| `daily_readiness` | `start_date`, `end_date` | `daily` | Daily Readiness Score (`0–100`), `temperature_deviation`, `temperature_trend_deviation`, and contributor scores (HRV balance, resting HR, recovery index, sleep balance, previous night, activity balance). |
| `daily_sleep` | `start_date`, `end_date` | `daily` | Headline Sleep Score (`0–100`) and contributors (deep sleep, efficiency, latency, REM sleep, restfulness, timing, total sleep). |
| `daily_activity` | `start_date`, `end_date` | `daily` | Activity Score (`0–100`), `steps`, `active_calories`, `total_calories`, `equivalent_walking_distance`, MET minutes, sedentary/low/medium/high activity time. |
| `daily_stress` | `start_date`, `end_date` | `stress` | `stress_high` (seconds), `recovery_high` (seconds), and `day_summary` (`restored`, `normal`, `stressful`). |
| `daily_spo2` | `start_date`, `end_date` | `spo2` | Overnight `spo2_percentage.average` and `breathing_disturbance_index`. |
| `daily_cardiovascular_age` | `start_date`, `end_date` | `heart_health` | Estimated `vascular_age` (in years) compared to chronological age. |
| `vO2_max` | `start_date`, `end_date` | `heart_health` | Estimated `vo2_max` (mL/kg/min) from walking test / cardio data. *(Note the exact capitalization: capital `O`.)* |
| `sleep` | `start_date`, `end_date` | `daily` | Granular per-session sleep records (`long_sleep`, `sleep`, `rest`): exact `bedtime_start`/`bedtime_end`, `total_sleep_duration`, `deep_sleep_duration`, `rem_sleep_duration`, `light_sleep_duration`, `awake_time`, `average_hrv`, `lowest_heart_rate`, `average_heart_rate`, `average_breath`, `efficiency`, `latency`. |

> **Pagination note:** For typical 7–30 day pulls, `next_token` is `null`. If you query multi-month ranges, check `resp.get("next_token")` and pass `next_token` as a query parameter until it returns `null`.

---

## 7. CLI Usage, Today's Sleep Quirk, & Examples

### Built-in CLI Commands
```bash
# Default: 7-day summary across all 9 endpoints (JSON to stdout)
python3 /workspace/oura-sync/oura.py summary

# Custom lookback window (e.g. last 14 days)
python3 /workspace/oura-sync/oura.py summary 14

# Force an immediate token refresh (rotates refresh_token in tokens.json)
python3 /workspace/oura-sync/oura.py refresh

# One-time OAuth authorization code exchange
python3 /workspace/oura-sync/oura.py exchange 'YOUR_AUTH_CODE'
```

### Quick Inspection with `jq`
```bash
# Last 7 days of readiness scores
python3 /workspace/oura-sync/oura.py summary 7 | jq '.daily_readiness.data[] | {day, score, temp_dev: .temperature_deviation}'

# Detailed sleep sessions: duration (hours), avg HRV, lowest HR
python3 /workspace/oura-sync/oura.py summary 7 | jq '.sleep.data[] | {day, type, hours: ((.total_sleep_duration / 3600) * 10 | round / 10), avg_hrv: .average_hrv, lowest_hr: .lowest_heart_rate}'
```

### Important Quirk: Missing Today's Sleep (`end_date` Exclusivity)
In `oura.py`, `summary()` computes:
```python
end = date.today()
start = end - timedelta(days=days)
```

Oura treats `end_date` as **exclusive** on several endpoints (notably `/sleep` and sometimes freshly synced morning records). That means querying with `end_date = today` can **miss last night's sleep** (which Oura indexes under today's wake date).

#### Option A: One-Liner to Fetch Today's Sleep (Passing Tomorrow as `end_date`)
```bash
python3 - << 'EOF'
import json, sys
from datetime import date, timedelta

sys.path.insert(0, "/workspace/oura-sync")
import oura

today = date.today()
tomorrow = today + timedelta(days=1)
q = {"start_date": (today - timedelta(days=1)).isoformat(), "end_date": tomorrow.isoformat()}

print(json.dumps({
    "daily_readiness": oura.api_get("daily_readiness", q),
    "daily_sleep": oura.api_get("daily_sleep", q),
    "sleep": oura.api_get("sleep", q),
}, indent=2))
EOF
```

#### Option B: Patch `summary()` to Always Include Today
If you want `oura.py summary` itself to always include today's newly synced sleep, change line 114 of `oura.py` from:
```python
    end = date.today()
```
to:
```python
    end = date.today() + timedelta(days=1)
```

---

## 8. Automating Daily Pulls & Troubleshooting

### Scheduling Daily Pulls (09:00 Europe/Sofia)
Doctor Jane's automated check-ins run around **09:00 local time (Europe/Sofia)** — late enough for the ring to have synced with the Oura phone app after waking up.

Always wrap automated runs with `flock` so two invocations never refresh `tokens.json` simultaneously.

#### Option 1: `systemd` Timer (Recommended on Linux)

`/etc/systemd/system/oura-sync.service`:
```ini
[Unit]
Description=Pull Oura Ring API v2 daily summary
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
User=YOUR_LINUX_USER
Environment=TZ=Europe/Sofia
ExecStart=/usr/bin/flock -n /workspace/oura-sync/.lock /bin/sh -c '/usr/bin/python3 /workspace/oura-sync/oura.py summary 7 > /workspace/oura-sync/latest.json'
```

`/etc/systemd/system/oura-sync.timer`:
```ini
[Unit]
Description=Run Oura sync daily at 09:00 Europe/Sofia

[Timer]
OnCalendar=*-*-* 09:00:00 Europe/Sofia
Persistent=true

[Install]
WantedBy=timers.target
```

Enable and test:
```bash
sudo systemctl daemon-reload
sudo systemctl enable --now oura-sync.timer
sudo systemctl start oura-sync.service
```

#### Option 2: `cron`
```cron
CRON_TZ=Europe/Sofia
0 9 * * * /usr/bin/flock -n /workspace/oura-sync/.lock /usr/bin/python3 /workspace/oura-sync/oura.py summary 7 > /workspace/oura-sync/latest.json 2>> /workspace/oura-sync/sync.log
```

#### Note for k3s / Kubernetes `CronJob`
- Set `concurrencyPolicy: Forbid` on the `CronJob` so two pods never race on refresh-token rotation.
- Mount `config.json` from a `Secret` (read-only) and `tokens.json` on a persistent `PVC` (read-write).

---

### Troubleshooting

| Symptom | Likely Cause | Fix |
| :--- | :--- | :--- |
| `HTTP 400` / `invalid_grant` on `refresh` | Refresh token was already used or overwritten (Oura rotates refresh tokens on every refresh; concurrent calls or restoring an old `tokens.json` backup invalidates the chain). | Re-run the one-time OAuth flow (Section 4) and guard scheduled jobs with `flock` / `concurrencyPolicy: Forbid`. |
| `HTTP 401` persists after auto-retry | App access was revoked in your Oura account, or the refresh token expired after prolonged inactivity. | Re-run Section 4 (`exchange`) to mint a fresh token pair. |
| `{"error": 403, ...}` on specific endpoints (`daily_spo2`, `daily_stress`, `vO2_max`, `daily_cardiovascular_age`) | Missing OAuth scope on the current grant, or lapsed Oura membership. | Verify scopes in the Oura Developer Portal (`personal daily spo2 heart_health stress`) and **re-authorize** (a token refresh cannot add new scopes). |
| Today's sleep is missing at 09:00 | Either (1) `end_date = date.today()` excluded today's record, or (2) the ring has not yet synced over Bluetooth to the Oura mobile app. | Pass `end_date = tomorrow` (Section 7) and open the Oura mobile app to trigger a ring-to-cloud sync. |
| `HTTP 400` during `exchange` | `redirect_uri` mismatch or expired/reused authorization `code`. | Confirm `redirect_uri` matches the Developer Portal byte-for-byte, generate a fresh authorize URL, and exchange the new `code` immediately. |
| `FileNotFoundError: tokens.json` | Initial `exchange` has not been run yet, or `BASE_DIR` points to the wrong path. | Check `BASE_DIR` in `oura.py` and run `oura.py exchange '<CODE>'`. |

