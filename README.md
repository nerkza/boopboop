<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/boopboop-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/boopboop-light.png" />
    <img src="docs/boopboop-light.png" width="128" alt="BoopBoop logo" />
  </picture>
</p>

<h1 align="center">BoopBoop</h1>

<p align="center">
  A tiny, self-hosted notification inbox for developers.<br />
  One Go binary, one SQLite file, direct Apple Push Notifications — no relay, no accounts, no telemetry.
</p>

<p align="center">
  <img src="https://img.shields.io/github/actions/workflow/status/nerkza/boop/ci.yml?branch=main" alt="CI" />
  <img src="https://img.shields.io/github/go-mod/go-version/nerkza/boop?filename=server%2Fgo.mod" alt="Go version" />
  <img src="https://img.shields.io/github/license/nerkza/boop" alt="License" />
</p>

> **Fork of [chrisgreg/boop](https://github.com/chrisgreg/boop)** by Chris Gregori (MIT). BoopBoop keeps Boop's API, keys (`boop_proj_…`), and env vars (`BOOP_*`), so existing Boop clients work unchanged.

## What's new in v2

- **Live inbox & dark mode** — real-time SSE updates and System/Light/Dark themes on web and iOS.
- **Mutes, quiet hours & cooldowns** — timed or permanent silences, daily quiet windows with critical bypass, and per-project push cooldowns.
- **Read state & grouping** — unread badges, per-level unread counts, `group_key` repeat grouping, opt-in de-duplication, and notification action buttons.
- **Tags & project logos** — custom tag colours/labels and uploaded PNG/JPEG project logos.
- **Overhauled iOS app** — native SwiftUI app (iOS 26) with traffic-light level filters, swipe mutes, custom sounds, and Markdown share for AI agents.
- **Integrations** — drop-in Sentry DSN ingest, read-only MCP endpoint for AI agents, and Google Play Console alerts (purchases, reviews, daily stats, release tracks).

## Quick start

### Docker

```bash
git clone https://github.com/nerkza/boop && cd boop
cp .env.example .env                    # optional: BOOP_BASE_URL, admin auth, APNS_*
mkdir -p data && chown 1000:1000 data   # Linux hosts (container runs as uid 1000)
docker compose up -d --build
```

Open `http://localhost:8080` to run the setup wizard. APNs credentials are optional; without them, events are stored in the inbox without sending pushes.

### Pre-built binary

Download an archive for Linux, macOS, or Windows (`amd64` / `arm64`) from [Releases](https://github.com/nerkza/boop/releases):

```bash
tar xzf boop_*_linux_amd64.tar.gz && cd boop_*_linux_amd64
BOOP_DATABASE_PATH=./boop.db ./boop     # listens on :8080
```

## Send a notification

Create a project in the web UI, copy its API key, and POST an event:

```bash
curl http://localhost:8080/api/v1/events \
  -H "Authorization: Bearer boop_proj_..." \
  -H "Content-Type: application/json" \
  -d '{"title": "Backup complete", "body": "2.4 GB uploaded", "level": "success"}'
```

Levels: `info`, `success`, `warning`, `error`, `critical`. You can also attach `tags`, `actions` (up to 3 notification buttons), `group_key`, `dedupe`, or structured `data` (exceptions, stack traces, context).

## Documentation

| Guide | What's inside |
| --- | --- |
| [Reference](docs/reference.md) | Full API, environment variables, delivery rules, Apple APNs, Dokploy deploy, Google Play Console, and v1.3 upgrade/rollback |
| [Integrations](docs/integrations.md) | Node.js, Elixir, Laravel, Shell, GitHub Actions, drop-in Sentry DSN, and MCP for AI agents |
| [iOS app](ios/README.md) | Building, signing, pairing, and testing the native SwiftUI iPhone app |
| [Client spec for LLMs](integration-llms.md) | Prompt to generate a client in any language |
| [Changelog](CHANGELOG.md) | Release history |

## Development

Requires Go 1.27 and Node 24.

```bash
make test     # Go vet/tests + Svelte check/Vitest
make build    # single binary at bin/boop with embedded web UI
```

## Licence

MIT — original copyright notice is kept in [LICENSE](LICENSE).
