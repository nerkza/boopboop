# BoopBoop Reference

Full API, configuration, deployment, delivery rules, Google Play Console setup, and upgrade reference for BoopBoop.

## API

All endpoints live under `/api/v1` (except the Sentry envelope endpoint and `/mcp`). Errors return JSON: `{"error": "code", "message": "..."}`.

| Method | Path | Auth | Purpose |
| --- | --- | --- | --- |
| GET | `/health` | none | `{"status":"ok"}` |
| POST | `/api/v1/events` | project key | Create event (`201`), or `200` with `"deduplicated": true` for an opted-in repeat |
| POST | `/api/:id/envelope/` | Sentry DSN key | Sentry SDK ingest (DSN public key is a project API key) |
| GET | `/api/v1/events` | device or none | List newest first (`project`, `level`, `source`, `fingerprint`, `group_key`, `tag`, `since`, `until`, `silenced`, `grouped`, `before`, `limit`) |
| GET | `/api/v1/events/:id` | device or none | Full event |
| GET | `/api/v1/events/stream` | device or none | Server-Sent Events (`event.created`, `event.updated`, `events.read_all`, `silence.changed`, `project.changed`, `preferences.changed`) |
| POST | `/api/v1/events/:id/read`, `/unread` | device or none | Toggle read state; returns `{event, unread_count}` |
| POST | `/api/v1/events/read-all` | device or none | `{project_id?, level?, group_key?, before?}` → `{updated, unread_count}` |
| GET | `/api/v1/events/unread-count` | device or none | `{unread_count, by_project, by_level}` |
| GET/PATCH | `/api/v1/preferences` | device or none | Quiet hours, default cooldown, per-level push, custom level colours |
| GET | `/api/v1/tags` | device or none | Recent tags with counts |
| GET/PUT, DELETE | `/api/v1/tag-styles[/:id]` | device or none | Tag colours and labels (`PUT` upserts by `tag_key` + `tag_value`) |
| GET | `/api/v1/integrations/play/status`, `/apps` | device or none | Play Console status (no secrets) and apps |
| POST/PATCH/DELETE | `/api/v1/integrations/play/apps[/:id]`, `…/:id/poll` | admin | Manage Play Console apps or poll now |
| POST | `/api/v1/integrations/play/rtdn` | OIDC or `X-Boop-Play-Token` | Pub/Sub push endpoint |
| GET | `/api/v1/events/:id/deliveries` | device or none | Push attempts for an event |
| GET/POST | `/api/v1/projects` | admin | List or create (returns `api_key` once) |
| GET/PATCH | `/api/v1/projects/:id` | device or none | Read or update name, icon, colour, labels, push settings, `cooldown_seconds` (`-1` off, `0` default) |
| DELETE | `/api/v1/projects/:id` | admin | Delete project and its events |
| PUT/GET/DELETE | `/api/v1/projects/:id/logo` | device or none | Upload PNG/JPEG (≤ 512 KiB, ≤ 1024×1024), fetch with `ETag` (`?v=<logo_version>`), or remove |
| POST | `/api/v1/projects/:id/rotate-key` | admin | Rotate project API key |
| POST/DELETE | `/api/v1/pairing[/:id]` | admin | Create (10 min, single use) or revoke pairing token + QR payload |
| POST | `/api/v1/pairing/exchange` | none | `{token, name, platform}` → `{device, credential}` |
| POST | `/api/v1/devices` | device | Register APNs token `{device_token, name, app_bundle_id}` |
| GET/PATCH/DELETE | `/api/v1/devices[/:id]` | admin / self | List, update, or remove paired devices |
| GET | `/api/v1/status` | admin | Health, APNs state, counts, last push |
| GET/PATCH | `/api/v1/settings` | admin | `retention_days`, `redact_keys`, `setup_completed`, `mcp_enabled` |
| GET/POST/DELETE | `/api/v1/silences[/:id]` | device or none | Manage silence rules (`field`: `fingerprint\|title\|source\|type\|level\|tag\|all`, `match_mode`: `exact\|contains`, `duration_seconds` or `expires_at`) |
| POST | `/api/v1/events/:id/unsilence` | device or none | Clear silenced flag and push now |
| POST | `/api/v1/test` | admin | Create and push a test event |
| POST | `/mcp` | MCP token, device, or admin | Read-only MCP endpoint (Streamable HTTP) |

Event fields on `POST /api/v1/events`: `title` (required), `body`, `level` (`info`, `success`, `warning`, `error`, `critical`), `source`, `type`, `external_id`, `dedupe`, `fingerprint`, `group_key`, `occurred_at`, `tags`, `data`, `actions` (up to 3 `{label, url}` buttons). See [`../integration-llms.md`](../integration-llms.md) for limits.

**Credentials:** Project keys (`boop_proj_…`) only create events. Device credentials (`boop_dev_…`) read events and manage mutes, read state, preferences, and their own device. "device or none" means a device credential, admin login, or open access when admin auth is unset. Only SHA-256 hashes are stored.

**Admin auth:** Set `BOOP_ADMIN_USER` and `BOOP_ADMIN_PASSWORD` to require login in the web UI (30-day in-memory session cookie or HTTP Basic auth). Leave unset only behind your own proxy, Tailscale, or VPN.

## Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `BOOP_PORT` | `8080` | HTTP listen port |
| `BOOP_BASE_URL` | request origin | Public HTTPS URL your phone can reach (used in pairing QR) |
| `BOOP_DATABASE_PATH` | `/data/boop.db` | SQLite path (WAL mode, auto-migrated on start) |
| `BOOP_RETENTION_DAYS` | `90` | Days to keep (`0` = forever); overrides UI setting when set |
| `BOOP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `BOOP_ADMIN_USER` | | Admin username (set with password) |
| `BOOP_ADMIN_PASSWORD` | | Admin password (8+ chars; unset = no login) |
| `BOOP_MCP_TOKEN` | | Bearer token for `/mcp` (16+ chars) |
| `APNS_TEAM_ID` | | Apple Developer team ID |
| `APNS_KEY_ID` | | APNs auth key ID |
| `APNS_BUNDLE_ID` | | Bundle ID of your iOS build |
| `APNS_PRIVATE_KEY_PATH` | | Path to mounted `.p8` key (preferred) |
| `APNS_PRIVATE_KEY` | | Alternative: inline PEM or base64 (`base64 -i key.p8 \| tr -d '\n'`) |
| `APNS_ENVIRONMENT` | `production` | Use `sandbox` for Xcode debug builds |
| `BOOP_PLAY_*` | | Optional Google Play Console settings (see below) |

## Delivery rules

- **Grouping:** Every event gets a `group_key` (explicit `group_key`, else `fingerprint`, else `source|type|title`). `grouped=true` collapses repeats into one row with counts and timestamps.
- **De-duplication:** Off by default. Send `"dedupe": true` with `external_id`, or an `Idempotency-Key` header (≤ 200 chars), to return the existing event (`200 OK`, `"deduplicated": true`) without re-pushing. Sentry and Play Console events always de-duplicate.
- **Silences:** Mute by fingerprint, title (`exact` or `contains`), source, type, level, tag (`key=value`), or all project events, scoped to one project or globally, for 15 min to forever.
- **Quiet hours & cooldowns:** Configure daily quiet hours (with time zone and bypass level), default and per-project cooldowns, and per-level sounds (`default`, `none`, `bell`, `chime`, `ping`, `urgent`) under **Settings → Delivery**.
- **Suppression order:** Silence rule → project push off / below minimum level → quiet hours → cooldown. The event records the reason in `suppressed_reason`.
- **Tags & colours:** Send up to 50 flat tags (`"tags": {"env": "prod"}`); scalar `data.tags` merge in. Style tags in **Settings → Tag styles** and upload project logos in **Projects**.
- **Redaction:** Before storage, values under `password`, `password_confirmation`, `secret`, `token`, `access_token`, `refresh_token`, `api_key`, `authorization`, `cookie`, `set-cookie`, and `private_key` (case-insensitive, `-` = `_`) become `[REDACTED]`. Add custom keys in Settings.

## Apple APNs setup

1. In the Apple Developer portal, create an App ID for your BoopBoop iOS build with **Push Notifications** enabled.
2. Under **Keys**, create an APNs auth key and download the `.p8` file. Note its Key ID and your Team ID.
3. Put the `.p8` at `./secrets/apns.p8`, uncomment the secrets mount in `docker-compose.yml`, set `APNS_PRIVATE_KEY_PATH=/run/secrets/apns.p8`, and set the `APNS_*` values in `.env`.
4. Restart the server (`docker compose up -d`). **Settings** should show APNs as configured.
5. Build and install the iOS app ([`../ios/README.md`](../ios/README.md)), then scan the QR code under **Devices → Pair iPhone**.

## Deploying with Dokploy (or Traefik compose hosts)

Use `docker-compose.dokploy.yml`. It uses a named volume (avoiding root-owned bind-mount permission errors for uid 1000), joins `dokploy-network`, and exposes port `8080` only on that network.

1. Create a **Compose** app pointing at this repo with compose path `docker-compose.dokploy.yml`.
2. In **Environment**, set `BOOP_BASE_URL`, `BOOP_ADMIN_USER`, `BOOP_ADMIN_PASSWORD`, `APNS_TEAM_ID`, `APNS_KEY_ID`, `APNS_BUNDLE_ID`, and `APNS_ENVIRONMENT`.
3. Provide the `.p8` key either as one-line base64 in `APNS_PRIVATE_KEY` (leave `APNS_PRIVATE_KEY_PATH` unset) or as a file mount at `/run/secrets/apns.p8` with `APNS_PRIVATE_KEY_PATH=/run/secrets/apns.p8`.
4. Attach an HTTPS domain pointing at port `8080` and deploy.

## Google Play Console

Route Android Play Console activity into a BoopBoop project under **Integrations → Google Play Console**:

- **Real-time developer notifications (RTDN):** purchases, subscriptions, and voided purchases via Pub/Sub push (`POST /api/v1/integrations/play/rtdn`).
- **Reviews:** new and edited reviews from the last 7 days (Android Publisher API).
- **Daily installs and sales:** Play Console Cloud Storage export bucket.
- **Release tracks (off by default):** status and rollout changes. Use a separate service account from CI so polling edits do not cancel CI edits.

| Variable | Notes |
| --- | --- |
| `BOOP_PLAY_SERVICE_ACCOUNT_JSON` | Service account JSON (raw or base64) |
| `BOOP_PLAY_SERVICE_ACCOUNT_PATH` | Alternative path to JSON file (wins over JSON env var) |
| `BOOP_PLAY_RTDN_SERVICE_ACCOUNT` | Preferred OIDC auth: Pub/Sub push signing service account email |
| `BOOP_PLAY_RTDN_AUDIENCE` | OIDC audience on the Pub/Sub push subscription |
| `BOOP_PLAY_RTDN_TOKEN` | Fallback shared secret (16+ chars) in `X-Boop-Play-Token` header for relays |
| `BOOP_PLAY_GCS_BUCKET` | Default export bucket (`pubsite_prod_rev_…`) |

## Upgrading from v1.3 and rollback

Migrations run automatically on startup. Stop v1.3, back up SQLite (`sqlite3 boop.db ".backup boop.db.pre-v2"`), then start v2.1.

To roll back to v1.3 without restoring the backup, delete v2-only and timed silence rules first (v1.3 ignores `expires_at` and `match_mode`):

```sql
DELETE FROM silences
WHERE expires_at IS NOT NULL
   OR field NOT IN ('fingerprint', 'title', 'source')
   OR match_mode <> 'exact';
```
