<p align="center">
  <img src="docs/boop.png" width="160" alt="BoopBoop logo" />

  <h1 align="center">BoopBoop</h1>

<p align="center">
  <img src="https://img.shields.io/github/actions/workflow/status/nerkza/boop/ci.yml?branch=main" alt="CI" />
  <img src="https://img.shields.io/github/go-mod/go-version/nerkza/boop?filename=server%2Fgo.mod" alt="Go version" />
  <img src="https://img.shields.io/github/license/nerkza/boop" alt="License" />
</p>

A tiny, self-hosted notification inbox for developers. Something happened in one of your apps; BoopBoop tells you on your phone.

One Go binary, one SQLite file, one Docker container. Pushes go straight from your server to Apple's APNs. There is no hosted relay, account system, or telemetry.

> **BoopBoop is a fork of [chrisgreg/boop](https://github.com/chrisgreg/boop)** by Chris Gregori, under the same MIT licence. It keeps Boop's API, environment variables, credentials and client libraries (`boop_proj_…` keys, `BOOP_*` settings, `/api/v1/…` paths), so every Boop client works unchanged. v2.0 and v2.1 add opt-in de-duplication, timed and scoped mutes, quiet hours, push cooldowns, read state, tags with custom colours, project logos, `group_key` grouping, a live inbox (Server-Sent Events), dark mode, an overhauled iOS inbox, and a Google Play Console integration. See [What is new in v2](#what-is-new-in-v2).

</p>

```bash
curl https://boop.example.com/api/v1/events \
  -H "Authorization: Bearer $BOOP_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"title": "Backup complete", "level": "success"}'
```

## Architecture

<p align="center">
  <img src="docs/architecture.png" width="900" alt="How Boop works: apps POST events to the Go server, which stores them in SQLite and pushes to APNs; the iOS app fetches full detail from the server; the web UI manages projects and shows the pairing QR." />
</p>

Your apps POST events with a project API key. The Go server redacts and stores them in SQLite, then pushes straight to Apple's APNs using your `.p8` key. The push carries only the title, body and event id; the iOS app fetches the full event from your server with its own device credential. The embedded web UI manages projects and devices and shows the pairing QR the phone scans. An interactive version lives in [`docs/architecture/index.html`](docs/architecture/index.html) (open it locally; the source is `boop.architecture.json`).

## What is new in v2

| Feature | What it does | Where |
| --- | --- | --- |
| Opt-in de-duplication | `"dedupe": true` with an `external_id`, or an `Idempotency-Key` header, returns the stored event for a repeat instead of a new one. Sentry and Play Console events always de-duplicate. | [De-duplication](#de-duplication) |
| Timed and scoped mutes | Mute a fingerprint, title (exact or contains), source, type, level, tag or a whole project, for 15 min … 7 days, until a time, or forever. | [Silences](#silences) |
| Quiet hours | A daily window (with time zone) when events are stored but not pushed; a level such as `critical` can break through. | [Delivery](#delivery-quiet-hours-cooldowns-and-sounds) |
| Push cooldowns | After a push, repeats of the same fingerprint stay quiet for a window. Global default, per-project override, or `-1` to turn it off for one project. | [Delivery](#delivery-quiet-hours-cooldowns-and-sounds) |
| Read state | Unread dots, mark read / unread / all read, unread counts on the tab and the app badge. | [API](#api) |
| Tags | Flat `tags` on events (and scalar `data.tags`), tag filters, tag styles with a colour and label. | [Tags and colours](#tags-and-colours) |
| Custom colours | Project accent colours, custom level colours (kept readable in both themes). | [Tags and colours](#tags-and-colours) |
| Live inbox | `GET /api/v1/events/stream` (SSE): new events, read state and setting changes appear without a reload. | [API](#api) |
| Dark mode | Web UI (System / Light / Dark) and iOS app. | — |
| Project logos & grouping (v2.1) | Uploaded PNG/JPEG project logos, `group_key` grouping (even without fingerprints), multi-level filters, per-level unread counts, and the iOS v2.1 inbox overhaul. | [API](#api) |
| Google Play Console | Purchases and subscriptions (RTDN), reviews, daily installs and sales, release tracks. | [Google Play Console](#google-play-console) |

## What is in the box

| Part | Where |
| --- | --- |
| Go server (API, SQLite, APNs, embedded web UI) | `server/` |
| Web UI (Svelte, built into the binary) | `server/web/` |
| iOS app (SwiftUI, iOS 26, you build and sign it) + notification service extension | `ios/` — see [ios/README.md](ios/README.md) |
| Client libraries | separate repos — see [Integrations](#integrations) |
| Native desktop client | planned |

## Quick start (Docker)

```bash
git clone https://github.com/nerkza/boop && cd boop
cp .env.example .env          # optional: BOOP_BASE_URL and APNS_* values
mkdir -p data && chown 1000:1000 data   # Linux hosts only; the container runs as uid 1000
docker compose up -d --build
open http://localhost:8080
```

The first visit opens a setup wizard: server check, APNs, pairing, first project, test notification. APNs credentials are optional; without them events are stored and shown in the UI but pushes are skipped, and the settings page says so.

Data lives in `./data/boop.db`. Back up by copying that file (use `sqlite3 data/boop.db ".backup backup.db"` for a consistent copy while running). Back up your `.p8` key separately.

## Quick start (binary)

Every [release](https://github.com/nerkza/boop/releases) ships a static, dependency-free binary for Linux, macOS and Windows (amd64 and arm64) with the web UI embedded. Download the archive for your platform, verify it against `checksums.txt` if you like, and run:

```bash
tar xzf boop_*_linux_amd64.tar.gz && cd boop_*_linux_amd64
BOOP_DATABASE_PATH=./boop.db ./boop     # listens on :8080
```

Configuration is the same set of environment variables as Docker (see [Configuration](#configuration)). `BOOP_DATABASE_PATH` defaults to `/data/boop.db`, so set it to somewhere writable.

## Send an event

Create a project in the web UI and copy its API key (shown once). Then:

```bash
# minimum
curl http://localhost:8080/api/v1/events \
  -H "Authorization: Bearer boop_proj_..." -H "Content-Type: application/json" \
  -d '{"title": "Deploy complete"}'

# rich
curl http://localhost:8080/api/v1/events \
  -H "Authorization: Bearer boop_proj_..." -H "Content-Type: application/json" \
  -d '{
    "title": "KeyError", "body": "key :can_palette? not found",
    "level": "error", "source": "error_tracker", "fingerprint": "uini-keyerror",
    "data": {
      "exception": {"type": "KeyError", "message": "key :can_palette? not found"},
      "stacktrace": [{"file": "lib/uini_web/live/widget_settings_live.ex", "line": 49, "function": "handle_event/3", "in_app": true}],
      "tags": {"environment": "production"},
      "context": {"user_id": "123"}
    }
  }'
```

Levels: `info`, `success`, `warning`, `error`, `critical`. Anything in `data` is kept as-is (recognised sections such as `exception`, `stacktrace`, `tags`, `context` and `breadcrumbs` get a nicer rendering) after sensitive keys are redacted.

**Actions.** Up to three buttons that open a URL — on the notification itself (long-press or pull down) and in the event detail:

```bash
curl http://localhost:8080/api/v1/events \
  -H "Authorization: Bearer boop_proj_..." -H "Content-Type: application/json" \
  -d '{"title": "Payment received", "body": "£19.99", "level": "success",
       "actions": [{"label": "Open in Stripe", "url": "https://dashboard.stripe.com/payments/pi_1"},
                   {"label": "Open order", "url": "myshop://orders/42"}]}'
```

Labels are 40 characters or fewer; URLs must be absolute (`https://…` or an app scheme). Tapping the notification body still opens the event in Boop.

**Grouping.** Events that share a `group_key` within a project show as one row in the inbox (web and phone) — `KeyError ×47 · First seen 09:31 · Last seen 10:42` — that opens the individual occurrences. Toggle it with "Group repeats". The server sets `group_key` on every event: your `group_key` if you send one, else the `fingerprint`, else `source|type|title`. So repeats group even without a fingerprint, and a sender whose fingerprint is unique per occurrence (an idempotency token with a timestamp) can still group by sending a stable `group_key`. `GET /api/v1/events?grouped=true` is the API behind it. Grouping only affects display; every occurrence is stored and pushed (use a [silence](#silences) to stop pushes).

**Copy for an agent.** On the phone, the share button on an event offers *Copy*, *Copy as Markdown* and *Share*. The Markdown version lays the event out as sections — exception, environment, stack trace, context, breadcrumbs, data, links — ready to paste into Claude, ChatGPT or whatever you use. *Share* hands it straight to the assistant's app without the clipboard.

From a shell script:

```bash
boop() { curl -fsS "$BOOP_URL/api/v1/events" -H "Authorization: Bearer $BOOP_API_KEY" \
  -H "Content-Type: application/json" -d "{\"title\": \"$1\", \"body\": \"${2:-}\", \"level\": \"${3:-info}\"}"; }
pg_dump mydb > backup.sql && boop "Backup complete" "" success || boop "Backup failed" "$(tail -1 backup.log)" error
```

From GitHub Actions:

```yaml
- name: Boop
  if: always()
  run: |
    curl -fsS "${{ secrets.BOOP_URL }}/api/v1/events" \
      -H "Authorization: Bearer ${{ secrets.BOOP_API_KEY }}" \
      -H "Content-Type: application/json" \
      -d '{"title": "${{ github.workflow }} ${{ job.status }}", "body": "${{ github.repository }}@${{ github.ref_name }}", "level": "${{ job.status == 'success' && 'success' || 'error' }}", "source": "github_actions"}'
```

## Integrations

Clients live in their own repos. They all speak the same one endpoint (`POST /api/v1/events`), redact sensitive keys before sending, truncate rather than reject, retry only network errors and 5xx, and never crash the host application.

### Elixir — [`boop_ex`](https://github.com/chrisgreg/boop_ex)

```elixir
{:boop_ex, "~> 1.1"}
```

```elixir
config :boop_ex, url: System.fetch_env!("BOOP_URL"), api_key: System.fetch_env!("BOOP_API_KEY"), source: "my_app"

Boop.send("Deploy complete")
Boop.send(title: "Payment received", body: "£19.99", level: :success, data: %{customer_id: id})
Boop.send_async(title: "Cron finished")          # :ok immediately, never raises
Boop.send(title: "Deploy failed", level: :error, actions: [{"Open run", run_url}])   # button on the push
Boop.Event.exception(e, __STACKTRACE__, tags: %{env: "prod"})   # rich error data
```

`send/2` returns `{:ok, %{id, created_at}}` or `{:error, %Boop.Error{code: …}}`; `send_async/2` runs on a supervised task. Ships a `usage-rules.md` for AI agents.

### Elixir + ErrorTracker — [`boop_error_tracker`](https://github.com/chrisgreg/boop_error_tracker)

```elixir
{:error_tracker, "~> 0.9"}, {:boop_ex, "~> 1.1"}, {:boop_error_tracker, "~> 1.1"}
```

```elixir
config :boop_error_tracker, environment: config_env(), source: "my_app",
  error_tracker_url: "https://my-app.com/dev/errors"   # "Open in ErrorTracker" button on every push
```

Attaches to [ErrorTracker](https://github.com/elixir-error-tracker/error-tracker)'s telemetry events and pushes new errors and resolved-errors-that-came-back to your phone, with the exception, stacktrace (your frames highlighted), context and breadcrumbs. Optional per-occurrence pushes with per-error throttling; muted errors are never sent. It installs *next to* ErrorTracker and never touches its database or config.

### Node.js — [`@boop/node`](https://github.com/chrisgreg/boop-node)

```bash
pnpm add @boop/node
```

```ts
import boop, { Boop } from '@boop/node'   // default client reads BOOP_URL / BOOP_API_KEY

await boop.send('Deploy complete')
const client = new Boop({ url, apiKey, source: 'my_app' })
const result = await client.send({ title: 'Payment received', level: 'success', data: { customerId } })
if (!result.ok) console.warn(result.error.code)
client.sendAsync({ title: 'Cron finished' })            // fire and forget, never throws
client.exception(err, { tags: { env: 'prod' } })       // rich error data
```

TypeScript, ESM + CJS, zero runtime dependencies, Node 18+.

### Laravel — [`laravel-boop`](https://github.com/solutionforest/laravel-boop) (community)

```bash
composer require solution-forest/laravel-boop
```

```php
use SolutionForest\Boop\Facades\Boop;   // reads BOOP_URL / BOOP_API_KEY from .env

$result = Boop::send('Backup complete');
Boop::send(['title' => 'Payment received', 'body' => '£19.99', 'level' => Level::Success, 'data' => ['customer_id' => 123]]);
Boop::sendAsync('Cron finished');        // runs after the response is sent, never throws
Boop::send(['title' => 'Deploy failed', 'level' => 'error', 'actions' => [['label' => 'Open run', 'url' => $runUrl]]]);
```

`send()` never throws; it returns a `Result` (`ok`, `disabled` or `failed` with a `BoopError`). PHP 8.1+, Laravel 10–13. Maintained by [Solution Forest](https://github.com/solutionforest), not by this repo.

### Sentry SDKs — drop-in DSN

Boop speaks the Sentry ingest protocol, so any existing server-side Sentry SDK (Python, Node, Go, Ruby, PHP, …) can report to Boop with no code changes — just point the DSN at your Boop host and use a project API key as the public key:

```
SENTRY_DSN=https://boop_proj_xxxxxxxx@boop.example.com/1
```

The part before `@` is a Boop project's API key; the host is your Boop server; the trailing project id is required by the DSN format but ignored (the key selects the project). Boop implements the SDK envelope endpoint (`/api/{id}/envelope/`) that every current Sentry SDK uses, including gzipped bodies.

> **Keep the DSN server-side.** A real Sentry DSN's public key is safe to ship in frontend bundles, but Boop's is a write-capable project API key — treat it like any other secret and don't embed it in browser or other client-side code.

Each Sentry event becomes a Boop event: the exception `Type: value` (or the message) is the title; the body carries the culprit, top stack frame and `env`/`release`; levels map `fatal→critical`, `error`, `warning`, `info`/`debug→info`; `source` is `sentry`; and Sentry's grouping fingerprint is preserved so [silence rules](#api) work per error group. Full event context (platform, tags, top frames) is kept in the event's `data` and redacted like any other event. Transactions, sessions and other non-error items are accepted and ignored.

### Anything else

`curl` is a first-class client (see [Send an event](#send-an-event)), and [`integration-llms.md`](integration-llms.md) is a prompt you can hand to an LLM to generate a client for any other language that behaves like the ones above.

## API

All endpoints are under `/api/v1` (except the Sentry envelope endpoint). Errors are JSON: `{"error": "code", "message": "..."}`.

| Method | Path | Auth | Purpose |
| --- | --- | --- | --- |
| GET | `/health` | none | `{"status":"ok"}` |
| POST | `/api/v1/events` | project key | Create event; `201` with the event, or `200` with `"deduplicated": true` for an opted-in [repeat](#de-duplication) |
| POST | `/api/:id/envelope/` | Sentry DSN key | [Sentry SDK](#sentry-sdks--drop-in-dsn) ingest; DSN public key is a project API key |
| GET | `/api/v1/events?project=&level=&source=&fingerprint=&group_key=&since=&until=&silenced=&grouped=&before=&limit=` | device or none | List, newest first; `next_cursor` feeds `before`; `level` takes one level or a list (`level=error,critical`); `silenced=true\|false` filters; `grouped=true` collapses events sharing a `group_key` into one row with `group: {count, unread, first_seen, last_seen}` |
| GET | `/api/v1/events/:id` | device or none | Full event |
| GET | `/api/v1/events/stream` | device or none | Server-Sent Events: `event.created`, `event.updated`, `events.read_all`, `silence.changed`, `project.changed`, `preferences.changed` |
| POST | `/api/v1/events/:id/read`, `/api/v1/events/:id/unread` | device or none | Read state; returns `{event, unread_count}` |
| POST | `/api/v1/events/read-all` | device or none | `{project_id?, level?, group_key?, before?}` → `{updated, unread_count}`; `level` may be a comma-separated list; `group_key` needs `project_id` |
| GET | `/api/v1/events/unread-count` | device or none | `{unread_count, by_project, by_level}`; `by_level` always has all five levels |
| GET/PATCH | `/api/v1/preferences` | device or none | Quiet hours, default cooldown, per-level push, custom level colours |
| GET | `/api/v1/tags` | device or none | Recent tags with counts |
| GET/PUT, DELETE | `/api/v1/tag-styles`, `/api/v1/tag-styles/:id` | device or none | Tag colours and labels (`PUT` upserts by `tag_key` + `tag_value`) |
| GET | `/api/v1/integrations/play/status`, `/api/v1/integrations/play/apps` | device or none | [Play Console](#google-play-console) status (no secrets) and apps |
| POST, PATCH, DELETE | `/api/v1/integrations/play/apps[/:id]`, `…/:id/poll` | admin | Manage Play Console apps; run a poll now |
| POST | `/api/v1/integrations/play/rtdn` | OIDC or `X-Boop-Play-Token` | Pub/Sub push endpoint |
| GET | `/api/v1/events/:id/deliveries` | device or none | Push attempts for an event |
| GET/POST | `/api/v1/projects` | admin | List / create (returns `api_key` once) |
| GET/PATCH | `/api/v1/projects/:id` | device or none | Read / change name, icon, colour, labels, push settings, `cooldown_seconds` (`-1` off, `0` default) |
| DELETE | `/api/v1/projects/:id` | admin | Delete the project and its events |
| PUT, DELETE | `/api/v1/projects/:id/logo` | device or none | Upload (raw PNG or JPEG body, ≤ 512 KiB, ≤ 1024 × 1024 px; `413` too large, `422` wrong type or size) or remove the project logo; returns the project with `logo_version` |
| GET | `/api/v1/projects/:id/logo?v=` | device or none | Logo bytes with `ETag`; with `?v=<logo_version>` cached as immutable. Events carry `project_logo_version` |
| POST | `/api/v1/projects/:id/rotate-key` | admin | New key, old one stops working |
| POST | `/api/v1/pairing` | admin | One-time pairing token + QR payload (10 min, single use) |
| DELETE | `/api/v1/pairing/:id` | admin | Revoke |
| POST | `/api/v1/pairing/exchange` | none | `{token, name, platform}` → `{device, credential}` |
| POST | `/api/v1/devices` | device | Register APNs token `{device_token, name, app_bundle_id}` |
| PATCH/DELETE | `/api/v1/devices/:id` | device (self) or admin | Update / remove |
| GET | `/api/v1/devices` | admin | List paired devices |
| GET | `/api/v1/status` | admin | Health, APNs state, counts, last push |
| GET/PATCH | `/api/v1/settings` | admin | `retention_days`, `redact_keys`, `setup_completed`, `mcp_enabled` (read-only `mcp_token_set` says whether `BOOP_MCP_TOKEN` is configured) |
| GET/POST | `/api/v1/silences` | device or none | Rules that stop matching events from being pushed: `{field: fingerprint\|title\|source\|type\|level\|tag\|all, value, match_mode?: exact\|contains, project_id?, note?, duration_seconds? \| expires_at?}`; `?include_expired=true` lists ended rules |
| GET | `/api/v1/silences/:id` | device or none | One rule |
| DELETE | `/api/v1/silences/:id` | device or none | Remove a rule (already-silenced events keep their flag) |
| POST | `/api/v1/events/:id/unsilence` | device or none | Clear the flag and push the event now |
| POST | `/api/v1/test` | admin | Create a test event and push it |
| POST | `/mcp` | MCP token, device, or admin | Read-only [MCP](#mcp-for-ai-agents) endpoint (Streamable HTTP); `404 mcp_disabled` when switched off in Settings |

Event fields on `POST /api/v1/events`: `title` (required), `body`, `level`, `source`, `type`, `external_id`, `dedupe`, `fingerprint`, `group_key`, `occurred_at`, `tags`, `data`, `actions` — see [`integration-llms.md`](integration-llms.md) for limits.

Credentials: project keys (`boop_proj_...`) can only create events; device credentials (`boop_dev_...`) read events and use the reader endpoints above (read state, mutes, preferences, tag styles, project push settings) and manage their own device. "device or none" means a device credential, the admin login, or nothing when admin auth is off. Only SHA-256 hashes are stored.

**Admin auth.** Set `BOOP_ADMIN_USER` and `BOOP_ADMIN_PASSWORD` and the web UI shows a sign-in screen; admin endpoints then need the session cookie it sets (`POST /api/v1/auth/login`) or HTTP Basic credentials (`curl -u user:pass …`). Sessions last 30 days and live in memory, so a restart signs everyone out. Leave both unset and everything is open — only do that behind your own proxy, Tailscale, or VPN. Either way, project and device credentials are refused on admin endpoints, so a leaked client secret never grants admin rights.

## MCP (for AI agents)

Boop speaks the [Model Context Protocol](https://modelcontextprotocol.io) at `/mcp` (Streamable HTTP), read-only. Point the agent you already use at it and ask things like *"what errors happened overnight?"*, *"show me critical events from Infra"*, *"what started failing after 14:00?"* or *"get the full context for the latest KeyError"*. There is no LLM inside Boop; it just serves structured context.

Tools: `list_projects`, `list_events` (filters, time window, `grouped`), `search_events`, `get_event` (full payload), `get_event_group` (every occurrence of a `group_key` or fingerprint).

Set `BOOP_MCP_TOKEN` (16+ characters) and use it as a bearer token. A device credential works too, and so does the admin login; with admin auth off and no token the endpoint is open, like the rest of the read API. Project keys are refused. **Settings → MCP** has a switch that turns the endpoint off entirely.

```bash
claude mcp add --transport http boop https://boop.example.com/mcp --header "Authorization: Bearer $BOOP_MCP_TOKEN"
```

Any client that supports Streamable HTTP with a custom header can connect the same way.

## Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `BOOP_PORT` | `8080` | |
| `BOOP_BASE_URL` | request origin | Public URL your phone can reach; used in the pairing QR |
| `BOOP_DATABASE_PATH` | `/data/boop.db` | WAL mode, migrations applied on start |
| `BOOP_RETENTION_DAYS` | `90` | Days of history to keep; `0` = forever. When set it overrides the value saved in the web UI on every start; leave unset to manage it from Settings |
| `BOOP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `BOOP_ADMIN_USER` | | Web UI / admin API username; set together with the password |
| `BOOP_ADMIN_PASSWORD` | | 8+ characters. Unset = no login |
| `BOOP_MCP_TOKEN` | | Bearer token for the read-only [MCP endpoint](#mcp-for-ai-agents); 16+ characters |
| `APNS_TEAM_ID` | | Apple Developer team id |
| `APNS_KEY_ID` | | Id of the APNs auth key |
| `APNS_BUNDLE_ID` | | Bundle id of your Boop iOS build |
| `APNS_PRIVATE_KEY_PATH` | | Path to the mounted `.p8` (preferred) |
| `APNS_PRIVATE_KEY` | | Alternative: the `.p8` contents, as PEM text or base64 (`base64 -i key.p8 \| tr -d '\n'`) |
| `APNS_ENVIRONMENT` | `production` | `sandbox` for Xcode debug builds |
| `BOOP_PLAY_*` | | Optional [Google Play Console](#google-play-console) settings |

## Apple setup

1. In the Apple Developer portal, create an App identifier for your Boop iOS build and enable Push Notifications.
2. Under Keys, create an APNs authentication key. Download the `.p8` (only possible once). Note the Key id.
3. Note your Team id (top right of the portal).
4. Put the `.p8` at `./secrets/apns.p8`, uncomment the secrets volume in `docker-compose.yml`, set `APNS_PRIVATE_KEY_PATH=/run/secrets/apns.p8`, and fill the other `APNS_*` values in `.env`.
5. Restart: `docker compose up -d`. Settings should show APNs as configured.
6. Build the iOS app (`open ios/Boop.xcodeproj`, set your team and the same bundle id — see [ios/README.md](ios/README.md)), install it on your phone, open Devices → Pair iPhone, and scan the QR.
7. Settings → Send test notification.

## Deploying with Dokploy (or any compose host)

Use `docker-compose.dokploy.yml`, not `docker-compose.yml`. It swaps the `./data` bind mount for a named volume (the bind mount is created root-owned on the host, and the image runs as uid 1000, so SQLite cannot write `/data/boop.db`), joins the external `dokploy-network` so Traefik can route to it, and drops the published port so the server is reachable only through your HTTPS proxy.

1. New **Compose** application → your repo, compose path `docker-compose.dokploy.yml`.
2. **Environment** tab: `BOOP_BASE_URL`, `BOOP_ADMIN_USER`, `BOOP_ADMIN_PASSWORD`, `APNS_TEAM_ID`, `APNS_KEY_ID`, `APNS_BUNDLE_ID`, `APNS_ENVIRONMENT`. Dokploy writes these to a `.env` beside the compose file, which is what `env_file` picks up.
3. The `.p8` key, either:
   - `APNS_PRIVATE_KEY` = `base64 -i AuthKey_XXXXXX.p8 | tr -d '\n'` (one line, easiest). **Leave `APNS_PRIVATE_KEY_PATH` unset** — if it has a value it overrides the inline key, and the resulting missing-file error is the usual reason APNs looks unconfigured after a deploy. Copying `.env.example` wholesale is how it ends up set.
   - Or Dokploy **Mounts → File mount**: paste the `.p8` contents, mount path `/run/secrets/apns.p8`, and set `APNS_PRIVATE_KEY_PATH=/run/secrets/apns.p8`.
4. Add a domain with HTTPS in Dokploy pointing at port `8080`; deploy. Settings in the web UI should show **APNs · Configured**.

Editing the compose file in Dokploy's UI only works for **Raw** compose apps; when the source is Git, commit changes and redeploy.

## Pairing

The web UI generates a one-time token (10 minutes, single use, revocable) and shows it as a QR code containing:

```json
{"version": 1, "server": "https://boop.example.com", "token": "pair_..."}
```

The app posts the token to `/api/v1/pairing/exchange`, stores the returned device credential, registers for APNs, and posts its token to `/api/v1/devices`. Registering the same APNs token twice updates the existing device instead of creating a duplicate.

## Silences

Some events you want stored but not on your phone: a known flaky job, a noisy warning, a deploy window. Click the mute button on an inbox row or **Mute…** on an event (swipe left on the phone) and pick:

- **What to match:** the fingerprint, the title (exact or *contains*), the source, the event type, the level, one of its tags (`key=value`), or **all events** in the project.
- **Scope:** only that project, or every project.
- **For how long:** 15 min, 1 hour, 8 hours, 24 hours, 7 days, until a date and time, or forever. Timed mutes end on their own.

Matching events still arrive in the inbox (marked with the reason) and on the phone, but no push is sent. Filter the inbox to **Silenced only** to review them; a silenced event's page shows the rule that caught it with **Remove rule** and **Unsilence and push now**. Manage rules under **Settings → Silences** (web) or the **Mutes** tab (iOS). Exact title matches ignore case; *contains* is a case-insensitive substring.

## Grouping and actions

Events that share a `group_key` (see [Grouping](#send-an-event)) within a project are shown as one row (`KeyError ×47 · First seen 09:31 · Last seen 10:42`) in the web inbox and on the phone; open it for the individual occurrences, or untick **Group repeats** to see every row. Events can also carry up to three `actions` (`{label, url}`) that appear as buttons on the push notification and in the event detail — open the deploy, the Stripe payment, the error in your tracker. See [Send an event](#send-an-event).

## De-duplication

Off by default, so a v1 sender that reuses `external_id` as a reference still gets a new event every time. Opt in per request:

```bash
# body switch: a repeat of the same external_id in this project returns the stored event
curl … -d '{"title": "Order 42 paid", "external_id": "order-42-paid", "dedupe": true}'

# or a header (wins over external_id; 200 characters or fewer)
curl … -H "Idempotency-Key: order-42-paid" -d '{"title": "Order 42 paid"}'
```

A new event answers `201 Created`; a repeat answers `200 OK` with the stored event and `"deduplicated": true`, and nothing is pushed again. `"dedupe": true` without an `external_id` or header is rejected with `422`. Sentry envelopes (by Sentry `event_id`) and Play Console events (by a stable `play:…` key) always de-duplicate, so redeliveries never double-notify.

## Delivery: quiet hours, cooldowns and sounds

Set these in **Settings → Delivery** (web) or **Settings → Quiet hours & delivery** (iOS); they are stored on the server (`GET/PATCH /api/v1/preferences`) and apply to every device.

- **Quiet hours:** `{enabled, start: "22:00", end: "07:00", timezone: "Europe/London", bypass_level: "critical"}`. Events in the window are stored with `suppressed_reason: "quiet_hours"`; levels at or above `bypass_level` still push.
- **Cooldown:** `default_cooldown_seconds` (0 = off, up to 86400). A project's `cooldown_seconds` overrides it: `0` uses the default, `-1` turns the cooldown off for that project, a positive value is its own window. A critical event always pushes once.
- **Per-level push:** sound (`default`, `none`, `bell`, `chime`, `ping`, `urgent`) and interruption level (`auto`, `passive`, `active`, `time-sensitive`) for each level; a project's own `push_sound` and `interruption_level` win.

Suppression order: silence rule, project push off / below its minimum level, quiet hours, cooldown. Each event records why it did not push in `suppressed_reason`.

## Tags and colours

Send flat tags with an event (`"tags": {"env": "prod", "region": "eu"}`, at most 50, keys 1–100 characters without `=`, values up to 256); scalar values under `data.tags` are merged in. Click a tag in the inbox to filter by it (`GET /api/v1/events?tag=env=prod`, repeatable). **Settings → Tag styles** gives a `key` or `key=value` a colour and an optional label (40 characters); an exact `key=value` style wins over a style for the whole key, and other tags get a muted tint. Projects have an accent colour and an icon, or an uploaded PNG or JPEG logo that replaces the icon, and each level's fill and strong colour can be customised; text colours are adjusted to stay readable in light and dark mode. Project *labels* (`tags` on a project) are metadata on the project only; they are not added to its events.

## Google Play Console

BoopBoop can route an Android app's Play Console activity into a project. Add apps under **Integrations → Google Play Console** in the web UI; the iOS app shows the same status read-only (**Settings → Integrations**).

| Collector | Source | Default |
| --- | --- | --- |
| Real-time developer notifications (purchases, subscriptions, voided purchases) | Pub/Sub push to `POST /api/v1/integrations/play/rtdn` | on |
| Reviews (new and edited, last 7 days) | Android Publisher API | on |
| Daily installs and sales summary | Play Console export bucket in Cloud Storage | on |
| Release tracks (status and rollout changes) | Android Publisher API (edits) | **off** |

The first reviews and tracks polls record a baseline, so existing reviews and releases do not alert. **Poll now** runs every enabled collector at once; otherwise each app is polled every 5–1440 minutes (default 15).

**Server settings** (environment only; credentials are never stored in the database):

| Variable | Notes |
| --- | --- |
| `BOOP_PLAY_SERVICE_ACCOUNT_JSON` | Service account key JSON, raw or base64. Needed for reviews, tracks, reports and RTDN purchase details. |
| `BOOP_PLAY_SERVICE_ACCOUNT_PATH` | Alternative: path to the key file (wins over the JSON value). |
| `BOOP_PLAY_RTDN_SERVICE_ACCOUNT` | OIDC (preferred): the email of the service account that Pub/Sub uses to sign push requests. |
| `BOOP_PLAY_RTDN_AUDIENCE` | OIDC: the audience set on the push subscription (for example the webhook URL). |
| `BOOP_PLAY_RTDN_TOKEN` | Optional fallback for a trusted relay or custom sender (standard Pub/Sub push cannot add custom headers): a shared secret, 16+ characters, sent in the `X-Boop-Play-Token` header. |
| `BOOP_PLAY_GCS_BUCKET` | Default export bucket (`pubsite_prod_rev_…`) for daily installs and sales; each app can override it. |

Setup:

1. In Google Cloud, create a service account for polling and a JSON key. In Play Console → **Users and permissions**, invite it with access to the app (view app information and financial data). Give it **Storage Object Viewer** on the export bucket for reports.
2. Create a Pub/Sub topic, link it in Play Console → **Monetization setup**, and add a **push** subscription to `https://<your server>/api/v1/integrations/play/rtdn`.
3. Authenticate the push. Use **OIDC** for direct Pub/Sub push subscriptions (standard Pub/Sub push cannot add custom HTTP headers): turn on authentication on the subscription and set `BOOP_PLAY_RTDN_SERVICE_ACCOUNT` and `BOOP_PLAY_RTDN_AUDIENCE`. If you forward through a trusted relay or custom sender, you may instead set `BOOP_PLAY_RTDN_TOKEN` and send it in the `X-Boop-Play-Token` header. The token is **never** accepted as a query parameter, because proxies log URLs. With neither set, the webhook refuses every message.
4. Restart, open **Integrations**, check the status card, and add the app (package name, BoopBoop project, collectors).

**Release tracks need a dedicated polling identity.** Reading tracks opens an edit, and Google Play allows one active edit per app for each API user. If your CI publishes with the same service account, a poll can cancel its open edit. Turn on tracks only when the polling service account is separate from the one CI uses.

## Upgrading from v1.3 and rollback

Migrations `0004`–`0006` are additive and run automatically on startup. Because migration `0004` adds indexes and backfills `read_at = created_at` on existing events in one SQLite write transaction, upgrade with a single writer:

1. Stop the v1.3 container.
2. Back up SQLite: `sqlite3 boop.db ".backup boop.db.pre-v2"`.
3. Start the v2 container.

**Rolling back to v1.3:** Either restore `boop.db.pre-v2` before starting v1.3, or (to keep newer events) delete every timed silence and v2-only silence rule first—v1.3 ignores `expires_at` and `match_mode`, so even a currently active timed mute would become permanent after rollback:

```sql
DELETE FROM silences
WHERE expires_at IS NOT NULL
   OR field NOT IN ('fingerprint', 'title', 'source')
   OR match_mode <> 'exact';
```

## Redaction

Values under these keys are replaced with `[REDACTED]` anywhere in `data` before storage: `password`, `password_confirmation`, `secret`, `token`, `access_token`, `refresh_token`, `api_key`, `authorization`, `cookie`, `set-cookie`, `private_key`. Matching is case-insensitive and treats `-` and `_` alike. Add your own keys in Settings.

## Development

```bash
cd server && BOOP_DATABASE_PATH=./data/boop.db go run ./cmd/boop   # API on :8080
cd server/web && npm install && npm run dev                         # UI on :5173, proxies /api
make test                                                           # Go + web tests
make build                                                          # bin/boop with the UI embedded
```

Requires Go 1.27 and Node 24 (see `.tool-versions`). The SQLite driver is pure Go, so `CGO_ENABLED=0` builds work everywhere.

## Changelog

See [CHANGELOG.md](CHANGELOG.md). Releases are tagged `vX.Y.Z`; the server, web UI and iOS app share the version. Pushing a tag runs the test suite and, if it passes, attaches the pre-built binaries to the GitHub release (`.github/workflows/release.yml`).

## Licence

MIT. BoopBoop is a fork of [chrisgreg/boop](https://github.com/chrisgreg/boop); the original copyright notice is kept in [LICENSE](LICENSE).
