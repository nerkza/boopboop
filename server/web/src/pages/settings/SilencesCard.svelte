<script lang="ts">
  import { api, LEVELS, SILENCE_FIELDS, type Project, type Silence, type SilenceField, type MatchMode, type TagCount } from '../../lib/api'
  import { FIELD_LABEL, DURATION_PRESETS, expiryLabel, expiryTitle } from '../../lib/mute'
  import { relative } from '../../lib/format'
  import { LEVEL_LABEL } from '../../lib/levels'
  import { live } from '../../lib/live.svelte'
  import { link } from '../../lib/router.svelte'
  import Card from '../../lib/ui/Card.svelte'
  import Select from '../../lib/ui/Select.svelte'
  import Input from '../../lib/ui/Input.svelte'
  import Button from '../../lib/ui/Button.svelte'
  import Switch from '../../lib/ui/Switch.svelte'
  import { reorder, soft } from '../../lib/motion'

  let { projects, onerror }: { projects: Project[]; onerror: (m: string) => void } = $props()

  let silences = $state<Silence[]>([])
  let silencedEvents = $state(0)
  let showExpired = $state(false)
  let tags = $state<TagCount[]>([])
  let now = $state(new Date())

  let field = $state<SilenceField>('title')
  let mode = $state<MatchMode>('exact')
  let value = $state('')
  let levelValue = $state('error')
  let project = $state('')
  let preset = $state('forever')
  let until = $state('')
  let note = $state('')
  let busy = $state(false)

  async function load() {
    try {
      const r = await api.silences(showExpired)
      silences = r.silences
      silencedEvents = r.silenced_events
      now = new Date()
    } catch (e: any) {
      onerror(e.message)
    }
  }
  $effect(() => {
    showExpired
    load()
  })
  $effect(() => {
    api.tags().then((r) => (tags = r.tags)).catch(() => {})
    const t = setInterval(() => (now = new Date()), 30_000)
    const off = live.on((type) => {
      if (type === 'silence.changed') load()
    })
    return () => {
      clearInterval(t)
      off()
    }
  })

  const modeAllowed = $derived(field !== 'level' && field !== 'all')
  const needsValue = $derived(field !== 'level' && field !== 'all')
  const tagSuggestions = $derived([...new Set(tags.flatMap((t) => [t.key, `${t.key}=${t.value}`]))])
  const placeholder = $derived(
    field === 'tag' ? 'key or key=value' : field === 'fingerprint' ? 'Fingerprint' : field === 'source' ? 'Source, e.g. ci' : field === 'type' ? 'Event type, e.g. deploy' : 'Title text',
  )
  const canAdd = $derived((!needsValue || value.trim().length > 0) && (field !== 'all' || !!project) && (preset !== 'custom' || !!until))

  async function add() {
    if (!canAdd) return
    busy = true
    try {
      const sec = DURATION_PRESETS.find((p) => p.id === preset)?.seconds ?? 0
      await api.createSilence({
        field,
        value: field === 'level' ? levelValue : field === 'all' ? '*' : value.trim(),
        match_mode: modeAllowed && mode === 'contains' ? 'contains' : undefined,
        project_id: project || undefined,
        note: note.trim() || undefined,
        duration_seconds: preset !== 'custom' && sec > 0 ? sec : undefined,
        expires_at: preset === 'custom' && until ? new Date(until).toISOString() : undefined,
      })
      value = ''
      note = ''
      await load()
    } catch (e: any) {
      onerror(e.message)
    } finally {
      busy = false
    }
  }

  async function remove(s: Silence) {
    try {
      await api.deleteSilence(s.id)
      silences = silences.filter((x) => x.id !== s.id)
    } catch (e: any) {
      onerror(e.message)
    }
  }

  const fieldOptions = SILENCE_FIELDS.map((f) => ({ value: f, label: FIELD_LABEL[f] }))
  const durationOptions = [...DURATION_PRESETS.map((p) => ({ value: p.id, label: p.label })), { value: 'custom', label: 'Until date…' }]
</script>

<Card title="Silences">
  {#snippet action()}
    <label class="exp caption"><Switch checked={showExpired} onchange={(v) => (showExpired = v)} label="Show expired rules" /> Show expired</label>
  {/snippet}
  <p class="secondary lead">Events matching a rule are still stored and shown, but never pushed. Rules can end on their own. Exact matches ignore case for titles; contains is a case-insensitive substring.</p>
  <p class="lead" style="margin-top: 8px"><a href="/?silenced=true" onclick={link}>{silencedEvents} silenced event{silencedEvents === 1 ? '' : 's'}</a> · open one to unsilence it or push it now.</p>
  {#if silences.length === 0}
    <p class="muted" style="margin-top: 12px">{showExpired ? 'No silences.' : 'No active silences.'}</p>
  {:else}
    <div class="sils">
      {#each silences as s (s.id)}
        <div class="sil" class:expired={!s.active} animate:reorder out:soft>
          <div class="sil-main">
            <span class="pill">{FIELD_LABEL[s.field] ?? s.field}{s.match_mode === 'contains' ? ' contains' : ''}</span>
            {#if s.field !== 'all'}<span class="mono sv">{s.field === 'level' ? LEVEL_LABEL[s.value as keyof typeof LEVEL_LABEL] ?? s.value : s.value}</span>{/if}
            <span class="muted caption">· {s.project_name || 'every project'}{s.note ? ` · ${s.note}` : ''} · added {relative(s.created_at, now)}</span>
            <span class="exp-l caption" class:timed={!!s.expires_at && s.active} title={expiryTitle(s.expires_at)}>{expiryLabel(s.expires_at, now)}</span>
          </div>
          <Button variant="danger" size="sm" onclick={() => remove(s)}>Remove</Button>
        </div>
      {/each}
    </div>
  {/if}
  <form
    class="form"
    onsubmit={(e) => {
      e.preventDefault()
      add()
    }}
  >
    <div class="r">
      <Select bind:value={field} options={fieldOptions} style="width: 140px" aria-label="Field" />
      {#if modeAllowed}
        <Select bind:value={mode} options={[{ value: 'exact', label: 'Exact' }, { value: 'contains', label: 'Contains' }]} style="width: 120px" aria-label="Match mode" />
      {/if}
      {#if field === 'level'}
        <Select bind:value={levelValue} options={LEVELS.map((l) => ({ value: l, label: LEVEL_LABEL[l] }))} style="width: 140px" aria-label="Level" />
      {:else if field !== 'all'}
        <span class="grow"><Input bind:value={value} {placeholder} aria-label="Value" mono maxlength={200} list={field === 'tag' ? 'sil-tags' : undefined} /></span>
      {/if}
    </div>
    <datalist id="sil-tags">{#each tagSuggestions as t (t)}<option value={t}></option>{/each}</datalist>
    <div class="r">
      <Select bind:value={project} options={[{ value: '', label: field === 'all' ? 'Pick a project' : 'Every project' }, ...projects.map((p) => ({ value: p.id, label: p.name }))]} style="width: 170px" aria-label="Project" />
      <Select bind:value={preset} options={durationOptions} style="width: 140px" aria-label="Duration" />
      {#if preset === 'custom'}
        <input class="dt" type="datetime-local" bind:value={until} aria-label="Silence until" required />
      {/if}
      <span class="grow"><Input bind:value={note} placeholder="Note (optional)" aria-label="Note" maxlength={500} /></span>
      <Button variant="secondary" type="submit" disabled={busy || !canAdd}>Add</Button>
    </div>
    {#if field === 'all' && !project}<p class="caption muted">“All events” mutes a whole project; pick which one.</p>{/if}
  </form>
</Card>

<style>
  .lead { font: var(--up-type-meta); line-height: 1.6; }
  .exp { display: inline-flex; align-items: center; gap: 8px; color: var(--up-text-secondary); cursor: pointer; }
  .sils { display: flex; flex-direction: column; gap: 4px; margin-top: 12px; }
  .sil { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 8px 10px; border-radius: var(--up-radius-control); }
  .sil:hover { background: var(--up-bg-hover); }
  .sil.expired { opacity: 0.6; }
  .sil-main { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; min-width: 0; font: var(--up-type-meta); }
  .sv { word-break: break-all; }
  .pill { display: inline-flex; font: var(--up-type-code); padding: 2px 10px; border-radius: var(--up-radius-pill); background: var(--up-accent-tint); color: var(--up-accent-hover); }
  .exp-l { color: var(--up-text-muted); }
  .exp-l.timed { color: var(--boop-warning-text); font-weight: 600; }
  .form { display: flex; flex-direction: column; gap: 8px; margin-top: 16px; padding-top: 16px; border-top: 1px solid var(--up-border-hairline); }
  .r { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
  .grow { flex: 1 1 160px; min-width: 0; }
  .dt { height: 34px; font: var(--up-type-meta); color: var(--up-ink); background: var(--up-bg); border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); padding: 0 10px; }
  @media (max-width: 520px) {
    .r > :global(.wrap) { flex: 1 1 140px; }
    .r > :global(.wrap select) { width: 100% !important; }
    .sil { flex-direction: column; align-items: flex-start; }
  }
</style>
