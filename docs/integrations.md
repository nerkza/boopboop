# Integrations and Clients

BoopBoop keeps Boop's wire format (`POST /api/v1/events`, `boop_proj_…` keys, `BOOP_*` env vars), so every Boop client works unchanged.

## Shell and GitHub Actions

```bash
boop() {
  curl -fsS "$BOOP_URL/api/v1/events" \
    -H "Authorization: Bearer $BOOP_API_KEY" \
    -H "Content-Type: application/json" \
    -d "{\"title\": \"$1\", \"body\": \"${2:-}\", \"level\": \"${3:-info}\"}"
}
pg_dump mydb > backup.sql && boop "Backup complete" "" success || boop "Backup failed" "$(tail -1 backup.log)" error
```

```yaml
- name: Boop
  if: always()
  run: |
    curl -fsS "${{ secrets.BOOP_URL }}/api/v1/events" \
      -H "Authorization: Bearer ${{ secrets.BOOP_API_KEY }}" \
      -H "Content-Type: application/json" \
      -d '{"title": "${{ github.workflow }} ${{ job.status }}", "body": "${{ github.repository }}@${{ github.ref_name }}", "level": "${{ job.status == 'success' && 'success' || 'error' }}", "source": "github_actions"}'
```

## Sentry SDKs (drop-in DSN)

Point any server-side Sentry SDK (Python, Node, Go, Ruby, PHP, …) at your BoopBoop host using a project API key as the public key:

```text
SENTRY_DSN=https://boop_proj_xxxxxxxx@boop.example.com/1
```

> Keep the DSN server-side: BoopBoop project keys have write access, so do not embed them in frontend bundles.

## MCP (for AI agents)

BoopBoop exposes a read-only [Model Context Protocol](https://modelcontextprotocol.io) endpoint at `/mcp` (Streamable HTTP) with tools `list_projects`, `list_events`, `search_events`, `get_event`, and `get_event_group`.

Set `BOOP_MCP_TOKEN` (16+ characters) and connect your client:

```bash
claude mcp add --transport http boop https://boop.example.com/mcp \
  --header "Authorization: Bearer $BOOP_MCP_TOKEN"
```

Toggle the endpoint on or off under **Settings → MCP**.

## Client libraries

- **Node.js / TypeScript:** [`@boop/node`](https://github.com/chrisgreg/boop-node) (`pnpm add @boop/node`)
- **Elixir:** [`boop_ex`](https://github.com/chrisgreg/boop_ex) and [`boop_error_tracker`](https://github.com/chrisgreg/boop_error_tracker)
- **Laravel (community):** [`laravel-boop`](https://github.com/solutionforest/laravel-boop) (`composer require solution-forest/laravel-boop`)
- **Any other language:** hand [`../integration-llms.md`](../integration-llms.md) to an LLM to generate a matching client.
