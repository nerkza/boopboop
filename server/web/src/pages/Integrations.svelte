<script lang="ts">
  // Integrations: the Google Play Console panel (server status, add app, monitored apps).
  import { api, type PlayApp, type PlayPollResult, type PlayStatus, type Project } from '../lib/api'
  import { COLLECTOR_LABEL, RTDN_MODE_LABEL, emptyPlayForm, enabledCollectors, formFromApp, playFormError, playInput, pollSummary, type PlayForm } from '../lib/play'
  import { projectAccent } from '../lib/inbox'
  import { relative, fullDate } from '../lib/format'
  import Card from '../lib/ui/Card.svelte'
  import Button from '../lib/ui/Button.svelte'
  import CodeBlock from '../lib/ui/CodeBlock.svelte'
  import Notice from '../lib/ui/Notice.svelte'
  import Empty from '../lib/ui/Empty.svelte'
  import Skeleton from '../lib/ui/Skeleton.svelte'
  import StatusDot from '../lib/ui/StatusDot.svelte'
  import ProjectIcon from '../lib/ui/ProjectIcon.svelte'
  import PlayAppForm from './integrations/PlayAppForm.svelte'
  import { panel, soft, pop, reorder } from '../lib/motion'

  let status = $state<PlayStatus | null>(null)
  let apps = $state<PlayApp[]>([])
  let projects = $state<Project[]>([])
  let loaded = $state(false)
  let error = $state('')

  let adding = $state(false)
  let addForm = $state<PlayForm>(emptyPlayForm())
  let addError = $state('')
  let addBusy = $state(false)

  let editing = $state<string | null>(null)
  let editForm = $state<PlayForm>(emptyPlayForm())
  let editError = $state('')
  let editBusy = $state(false)

  let confirmDelete = $state<string | null>(null)
  let polling = $state<Record<string, boolean>>({})
  let pollResults = $state<Record<string, { ok: boolean; text: string; warnings: string[] }>>({})
  let now = $state(new Date())

  async function load() {
    try {
      const [s, a, p] = await Promise.all([api.playStatus(), api.playApps(), api.projects()])
      status = s
      apps = a.apps
      projects = p.projects
      error = ''
    } catch (e: any) {
      error = e.message
    } finally {
      loaded = true
      now = new Date()
    }
  }
  $effect(() => {
    load()
    const t = setInterval(() => (now = new Date()), 30_000)
    return () => clearInterval(t)
  })

  const projectById = $derived(new Map(projects.map((p) => [p.id, p])))

  function openAdd() {
    addForm = emptyPlayForm(projects.length === 1 ? projects[0].id : '')
    addError = ''
    adding = true
  }

  async function create() {
    addError = playFormError(addForm)
    if (addError) return
    addBusy = true
    try {
      const a = await api.createPlayApp(playInput(addForm))
      apps = [...apps, a].sort((x, y) => x.app_name.localeCompare(y.app_name))
      adding = false
      refreshStatus()
    } catch (e: any) {
      addError = e.message
    } finally {
      addBusy = false
    }
  }

  function openEdit(a: PlayApp) {
    if (editing === a.id) {
      editing = null
      return
    }
    editForm = formFromApp(a)
    editError = ''
    confirmDelete = null
    editing = a.id
  }

  async function saveEdit(a: PlayApp) {
    editError = playFormError(editForm)
    if (editError) return
    editBusy = true
    try {
      const updated = await api.updatePlayApp(a.id, playInput(editForm))
      apps = apps.map((x) => (x.id === a.id ? updated : x))
      editing = null
      refreshStatus()
    } catch (e: any) {
      editError = e.message
    } finally {
      editBusy = false
    }
  }

  async function remove(a: PlayApp) {
    try {
      await api.deletePlayApp(a.id)
      apps = apps.filter((x) => x.id !== a.id)
      confirmDelete = null
      if (editing === a.id) editing = null
      refreshStatus()
    } catch (e: any) {
      error = e.message
    }
  }

  async function poll(a: PlayApp) {
    polling = { ...polling, [a.id]: true }
    try {
      const r: PlayPollResult = await api.pollPlayApp(a.id)
      apps = apps.map((x) => (x.id === a.id ? r.app : x))
      pollResults = { ...pollResults, [a.id]: { ok: true, text: pollSummary(r.emitted_events), warnings: r.warnings ?? [] } }
    } catch (e: any) {
      pollResults = { ...pollResults, [a.id]: { ok: false, text: e.message, warnings: [] } }
    } finally {
      polling = { ...polling, [a.id]: false }
      now = new Date()
    }
  }

  function refreshStatus() {
    api.playStatus().then((s) => (status = s)).catch(() => {})
  }
</script>

<div class="stack">
  <div class="intro">
    <h1>Integrations</h1>
    <p class="secondary">Route activity from other services into your BoopBoop projects.</p>
  </div>

  {#if error}<div transition:panel><Notice tone="bad">{error}</Notice></div>{/if}

  <Card title="Google Play Console">
    {#if !status}
      {#if loaded}
        <p class="muted">The Play Console status is not available.</p>
      {:else}
        <Skeleton lines={3} height={13} widths={['45%', '70%', '55%']} />
      {/if}
    {:else}
      <dl class="facts">
        <div class="fact">
          <dt>Service account</dt>
          <dd>
            {#if status.service_account_configured}
              <StatusDot tone="ok">Configured</StatusDot>
              {#if status.service_account_email}<span class="mono caption sub">{status.service_account_email}</span>{/if}
            {:else}
              <StatusDot tone={status.service_account_error ? 'bad' : 'warn'}>Not configured</StatusDot>
              <span class="caption muted sub">{status.service_account_error || 'Set BOOP_PLAY_SERVICE_ACCOUNT_JSON or BOOP_PLAY_SERVICE_ACCOUNT_PATH and restart the server.'}</span>
            {/if}
          </dd>
        </div>
        <div class="fact">
          <dt>RTDN authentication</dt>
          <dd>
            <StatusDot tone={status.rtdn_auth_mode === 'oidc' ? 'ok' : status.rtdn_auth_mode === 'token' ? 'warn' : 'bad'}>{RTDN_MODE_LABEL[status.rtdn_auth_mode] ?? status.rtdn_auth_mode}</StatusDot>
            {#if status.rtdn_auth_mode === 'oidc'}
              <span class="caption muted sub">Push invoker <span class="mono">{status.rtdn_service_account}</span>{status.rtdn_token_fallback ? ' · header token fallback also set' : ''}</span>
            {:else if status.rtdn_auth_mode === 'token'}
              <span class="caption muted sub">Pub/Sub must send the X-Boop-Play-Token header. OIDC is safer.</span>
            {:else}
              <span class="caption muted sub">The webhook refuses every message until OIDC or a header token is set.</span>
            {/if}
          </dd>
        </div>
        <div class="fact">
          <dt>Default bucket</dt>
          <dd>{#if status.default_gcs_bucket}<span class="mono">{status.default_gcs_bucket}</span>{:else}<span class="muted">None. Set BOOP_PLAY_GCS_BUCKET, or a bucket on each app.</span>{/if}</dd>
        </div>
        <div class="fact">
          <dt>Apps</dt>
          <dd>{status.enabled_apps_count} of {status.apps_count} monitored</dd>
        </div>
      </dl>

      <div class="webhook">
        <div class="fl">RTDN webhook URL</div>
        <CodeBlock code={status.webhook_url} wrap />
      </div>

      <details class="notes">
        <summary>Setup notes</summary>
        <ul>
          <li>Create a Pub/Sub topic, link it in Play Console under Monetization setup, and add a <strong>push</strong> subscription to the webhook URL above.</li>
          <li>Use <strong>OIDC</strong> for direct Pub/Sub push subscriptions (standard Pub/Sub push cannot add custom headers): turn on authentication on the push subscription, then set <span class="mono">BOOP_PLAY_RTDN_SERVICE_ACCOUNT</span> (the push service account email) and <span class="mono">BOOP_PLAY_RTDN_AUDIENCE</span>.</li>
          <li>Relay/custom-sender fallback: set <span class="mono">BOOP_PLAY_RTDN_TOKEN</span> (16+ characters) and send it in the <span class="mono">X-Boop-Play-Token</span> header from a trusted relay. The server never accepts the token in a query parameter, because proxies log URLs.</li>
          <li>Reviews and release tracks use the Android Publisher API. Give the service account access to the app in Play Console.</li>
          <li>Daily installs and sales read the Play Console export bucket (<span class="mono">pubsite_prod_rev_…</span>). Give the service account read access to it.</li>
          <li>Use a dedicated polling service account for release tracks. Google Play allows one active edit per app for each API user, so a poll can cancel an edit from CI that shares the account.</li>
        </ul>
      </details>
    {/if}
  </Card>

  {#if adding}
    <div transition:panel>
      <Card title="Add Android app">
        <form
          onsubmit={(e) => {
            e.preventDefault()
            create()
          }}
        >
          {#if projects.length === 0}
            <Notice tone="warn">Create a BoopBoop project first. Play Console events go into a project.</Notice>
          {:else}
            <PlayAppForm bind:form={addForm} {projects} idPrefix="pa-new" defaultBucket={status?.default_gcs_bucket ?? ''} />
          {/if}
          {#if addError}<div class="ferr" transition:panel><Notice tone="bad">{addError}</Notice></div>{/if}
          <div class="actions">
            <Button variant="secondary" type="button" onclick={() => (adding = false)}>Cancel</Button>
            <Button type="submit" disabled={addBusy || projects.length === 0}>{addBusy ? 'Adding' : 'Add app'}</Button>
          </div>
        </form>
      </Card>
    </div>
  {/if}

  <div class="lhead">
    <h2>Monitored apps</h2>
    {#if !adding}<Button size="sm" onclick={openAdd} disabled={!loaded}>Add Android app</Button>{/if}
  </div>

  {#if !loaded}
    <Card><Skeleton lines={2} height={13} widths={['35%', '60%']} /></Card>
  {:else if apps.length === 0}
    <Card><Empty title="No Android apps yet">Add an app to receive its purchases, reviews and daily reports.</Empty></Card>
  {/if}

  {#each apps as a (a.id)}
    {@const p = projectById.get(a.project_id)}
    {@const collectors = enabledCollectors(a)}
    {@const result = pollResults[a.id]}
    <div animate:reorder in:soft out:soft>
      <Card compact>
        <div class="ahead">
          <div class="atext">
            <div class="aname">
              <span class="n">{a.app_name || a.package_name}</span>
              {#if !a.enabled}<span class="chip off">Paused</span>{/if}
            </div>
            <div class="mono caption muted pkg">{a.package_name}</div>
          </div>
          {#if p}
            <span class="proj" style="--accent: {projectAccent(p.color, p.icon)}"><ProjectIcon icon={p.icon} projectId={p.id} logo={p.logo_version} size={13} /><span>{p.name}</span></span>
          {:else}
            <span class="proj missing">Unknown project</span>
          {/if}
        </div>

        <div class="chips">
          {#each collectors as c (c)}<span class="chip">{COLLECTOR_LABEL[c]}</span>{/each}
          {#if collectors.length === 0}<span class="chip off">No collectors on</span>{/if}
          {#if a.reviews_enabled}
            <span class="chip state" class:pending={!a.reviews_baselined} title="The first reviews poll records a baseline, so old reviews do not alert.">{a.reviews_baselined ? `Reviews baselined · ${a.reviews_tracked} tracked` : 'Reviews baseline pending'}</span>
          {/if}
          {#if a.tracks_enabled}
            <span class="chip state" class:pending={!a.tracks_baselined}>{a.tracks_baselined ? 'Tracks baselined' : 'Tracks baseline pending'}</span>
          {/if}
        </div>

        <dl class="meta caption">
          <div><dt>Last poll</dt><dd title={a.last_polled_at ? fullDate(a.last_polled_at) : ''}>{a.last_polled_at ? relative(a.last_polled_at, now) : 'Never'}</dd></div>
          <div><dt>Last report</dt><dd>{a.last_report_date || 'None yet'}</dd></div>
          <div><dt>Every</dt><dd>{a.poll_interval_minutes} min</dd></div>
          {#if a.gcs_bucket}<div><dt>Bucket</dt><dd class="mono">{a.gcs_bucket}</dd></div>{/if}
        </dl>

        {#if a.last_error}
          <div class="aerr"><Notice tone="bad"><strong>Last error:</strong> {a.last_error}</Notice></div>
        {/if}

        {#if result}
          <div class="aerr" transition:panel>
            <Notice tone={result.ok ? (result.warnings.length ? 'warn' : 'good') : 'bad'}>
              {result.text}
              {#if result.warnings.length}
                <ul class="warns">{#each result.warnings as w, i (i)}<li>{w}</li>{/each}</ul>
              {/if}
            </Notice>
          </div>
        {/if}

        <div class="aacts">
          <Button variant="secondary" size="sm" onclick={() => poll(a)} disabled={polling[a.id] || !status?.service_account_configured} title={status?.service_account_configured ? 'Run every enabled collector now' : 'Needs a service account'}>{polling[a.id] ? 'Polling' : 'Poll now'}</Button>
          <Button variant="ghost" size="sm" onclick={() => openEdit(a)}>{editing === a.id ? 'Close' : 'Edit'}</Button>
          {#if confirmDelete === a.id}
            <span class="row" in:pop>
              <Button variant="secondary" size="sm" onclick={() => (confirmDelete = null)}>Cancel</Button>
              <Button variant="danger" size="sm" onclick={() => remove(a)}>Confirm delete</Button>
            </span>
          {:else}
            <Button variant="danger" size="sm" onclick={() => (confirmDelete = a.id)}>Delete</Button>
          {/if}
        </div>

        {#if editing === a.id}
          <form
            class="edit"
            transition:panel
            onsubmit={(e) => {
              e.preventDefault()
              saveEdit(a)
            }}
          >
            <PlayAppForm bind:form={editForm} {projects} idPrefix="pa-{a.id}" showEnabled defaultBucket={status?.default_gcs_bucket ?? ''} />
            {#if editForm.package_name.trim() !== a.package_name}
              <p class="caption muted">Changing the package name resets the review, track and report baselines.</p>
            {/if}
            {#if editError}<div class="ferr"><Notice tone="bad">{editError}</Notice></div>{/if}
            <div class="actions">
              <Button variant="secondary" type="button" onclick={() => (editing = null)}>Cancel</Button>
              <Button type="submit" disabled={editBusy}>{editBusy ? 'Saving' : 'Save changes'}</Button>
            </div>
          </form>
        {/if}
      </Card>
    </div>
  {/each}
</div>

<style>
  .intro h1 { font: var(--up-type-metric); letter-spacing: -0.01em; color: var(--up-ink); }
  .intro p { font: var(--up-type-meta); margin-top: 4px; }
  .facts { display: grid; grid-template-columns: 1fr 1fr; gap: 14px 20px; margin: 0; }
  .fact { min-width: 0; }
  dt { font: var(--up-type-small); color: var(--up-text-secondary); margin-bottom: 4px; }
  dd { margin: 0; font: var(--up-type-meta); color: var(--up-ink); display: flex; flex-direction: column; gap: 3px; align-items: flex-start; min-width: 0; overflow-wrap: anywhere; }
  .sub { line-height: 1.5; overflow-wrap: anywhere; }
  .webhook { margin-top: 18px; }
  .webhook :global(code) { overflow-wrap: anywhere; }
  .fl { font: var(--up-type-small); color: var(--up-text-secondary); margin-bottom: 6px; }
  .notes { margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--up-border-hairline); }
  .notes summary { font: var(--up-type-ui); color: var(--up-accent); cursor: pointer; width: max-content; }
  .notes summary:hover { color: var(--up-accent-hover); }
  .notes ul { margin: 10px 0 0; padding-left: 18px; display: flex; flex-direction: column; gap: 6px; font: var(--up-type-meta); line-height: 1.6; color: var(--up-text-secondary); }
  .notes .mono, .facts .mono { overflow-wrap: anywhere; }
  .lhead { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-top: 4px; }
  .lhead h2 { font: var(--up-type-setting); color: var(--up-ink); }
  .actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 16px; flex-wrap: wrap; }
  .ferr { margin-top: 12px; }
  .ahead { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
  .atext { min-width: 0; }
  .aname { display: flex; align-items: center; gap: 8px; min-width: 0; }
  .n { font: var(--up-type-row-title); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pkg { overflow-wrap: anywhere; margin-top: 1px; }
  .proj {
    display: inline-flex; align-items: center; gap: 6px; flex: none; max-width: 45%;
    font: var(--up-type-caption); font-weight: 600; padding: 2px 10px 2px 8px; border-radius: var(--up-radius-pill);
    background: color-mix(in srgb, var(--accent) 14%, var(--up-bg)); color: var(--up-ink); box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent) 36%, var(--up-bg));
  }
  .proj span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .proj.missing { background: var(--up-bg-hover); color: var(--up-text-muted); box-shadow: var(--up-ring-inset); }
  .chips { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 10px; }
  .chip {
    font: var(--up-type-caption); font-weight: 600; padding: 0 8px; line-height: 1.6; border-radius: var(--up-radius-pill);
    background: var(--up-accent-tint); color: var(--up-accent-hover); box-shadow: inset 0 0 0 1px var(--up-accent-line);
  }
  .chip.off { background: var(--up-bg-hover); color: var(--up-text-muted); box-shadow: var(--up-ring-inset); }
  .chip.state { background: var(--boop-success); color: var(--boop-success-text); box-shadow: none; }
  .chip.state.pending { background: var(--boop-warning); color: var(--boop-warning-text); }
  .meta { display: flex; flex-wrap: wrap; gap: 6px 18px; margin: 10px 0 0; }
  .meta div { display: flex; gap: 6px; min-width: 0; }
  .meta dt { font: var(--up-type-caption); color: var(--up-text-muted); margin: 0; }
  .meta dd { font: var(--up-type-caption); color: var(--up-text-secondary); flex-direction: row; overflow-wrap: anywhere; }
  .aerr { margin-top: 10px; }
  .aerr :global(.notice) { overflow-wrap: anywhere; }
  .warns { margin: 6px 0 0; padding-left: 18px; }
  .aacts { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 12px; align-items: center; }
  .row { display: inline-flex; gap: 8px; flex-wrap: wrap; }
  .edit { margin-top: 14px; padding-top: 14px; border-top: 1px solid var(--up-border-hairline); }
  .edit > p { margin-top: 10px; }
  @media (max-width: 560px) {
    .facts { grid-template-columns: 1fr; }
    .ahead { flex-direction: column; }
    .proj { max-width: 100%; }
  }
</style>
