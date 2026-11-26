<script lang="ts">
  // Quick Mute: pick what to match, for how long, and an optional note.
  import { api, type Event, type MatchMode, type Silence } from '../api'
  import { muteTargets, buildSilenceInput, DURATION_PRESETS, expiryLabel, FIELD_LABEL } from '../mute'
  import Modal from './Modal.svelte'
  import Button from './Button.svelte'
  import Input from './Input.svelte'
  import Segmented from './Segmented.svelte'
  import Notice from './Notice.svelte'
  import { rovingKeydown } from '../roving'

  let { event, open, onclose, ondone }: { event: Event | null; open: boolean; onclose: () => void; ondone?: (s: Silence, message: string) => void } = $props()

  const targets = $derived(event ? muteTargets(event) : [])
  let targetId = $state('fingerprint')
  let mode = $state<MatchMode>('exact')
  let titleValue = $state('')
  let scope = $state<'project' | 'all'>('project')
  let preset = $state('1h')
  let customUntil = $state('')
  let note = $state('')
  let busy = $state(false)
  let error = $state('')

  // Reset the form each time the dialog opens for an event.
  $effect(() => {
    if (open && event) {
      targetId = event.fingerprint ? 'fingerprint' : 'title'
      mode = 'exact'
      titleValue = event.title
      scope = 'project'
      preset = '1h'
      customUntil = ''
      note = ''
      error = ''
    }
  })

  const durations = [...DURATION_PRESETS, { id: 'custom', label: 'Until…', seconds: -1 }]
  const presetIndex = $derived(durations.findIndex((p) => p.id === preset))
  function durKeydown(e: KeyboardEvent) {
    const n = rovingKeydown(e, presetIndex)
    if (n !== null && durations[n]) preset = durations[n].id
  }

  const target = $derived(targets.find((t) => t.id === targetId) ?? targets[0])
  const projectOnly = $derived(target?.field === 'all')
  const seconds = $derived(DURATION_PRESETS.find((p) => p.id === preset)?.seconds ?? 0)
  const minLocal = $derived.by(() => {
    const d = new Date(Date.now() + 60_000)
    d.setSeconds(0, 0)
    return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
  })

  async function submit() {
    if (!event || !target) return
    busy = true
    error = ''
    try {
      const t = target.field === 'title' ? { ...target, value: titleValue.trim() || event.title } : target
      const input = buildSilenceInput({
        target: t,
        mode,
        projectId: scope === 'project' || projectOnly ? event.project_id : undefined,
        seconds: preset === 'custom' ? 0 : seconds,
        customUntil: preset === 'custom' ? customUntil : undefined,
        note,
      })
      if (preset === 'custom' && !input.expires_at) {
        error = 'Pick a date and time for the mute to end.'
        return
      }
      const s = await api.createSilence(input)
      const where = s.project_name || (s.project_id ? event.project_name : 'every project')
      ondone?.(s, `Muted ${FIELD_LABEL[s.field].toLowerCase()}${s.field === 'all' ? '' : ` “${s.value}”`} in ${where} · ${expiryLabel(s.expires_at).toLowerCase()}.`)
      onclose()
    } catch (e: any) {
      error = e.message
    } finally {
      busy = false
    }
  }
</script>

<Modal {open} title="Mute events like this" {onclose}>
  {#if event}
    <form
      id="mute-form"
      class="form"
      onsubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      <fieldset>
        <legend>What to mute</legend>
        <div class="opts">
          {#each targets as t (t.id)}
            <label class="opt" class:on={targetId === t.id}>
              <input type="radio" name="mute-target" value={t.id} bind:group={targetId} />
              <span class="ol">{t.label}</span>
              <span class="od mono">{t.detail}</span>
            </label>
          {/each}
        </div>
        {#if target?.field === 'title'}
          <div class="sub">
            <Segmented label="Title match" value={mode} options={[{ value: 'exact', label: 'Exact' }, { value: 'contains', label: 'Contains' }]} onchange={(v) => (mode = v)} />
            {#if mode === 'contains'}
              <Input bind:value={titleValue} aria-label="Text the title must contain" placeholder="Text to match" maxlength={200} />
            {/if}
          </div>
        {/if}
        {#if !projectOnly}
          <div class="sub">
            <Segmented label="Scope" value={scope} options={[{ value: 'project', label: `Only ${event.project_name}` }, { value: 'all', label: 'Every project' }]} onchange={(v) => (scope = v)} />
          </div>
        {/if}
      </fieldset>

      <fieldset>
        <legend>For how long</legend>
        <div class="durs" role="radiogroup" aria-label="Duration" tabindex="-1" onkeydown={durKeydown}>
          {#each durations as p, i (p.id)}
            <button type="button" role="radio" aria-checked={preset === p.id} tabindex={i === Math.max(0, presetIndex) ? 0 : -1} class:on={preset === p.id} onclick={() => (preset = p.id)}>{p.label}</button>
          {/each}
        </div>
        {#if preset === 'custom'}
          <input class="dt" type="datetime-local" bind:value={customUntil} min={minLocal} aria-label="Mute until" required />
        {/if}
      </fieldset>

      <fieldset>
        <legend>Note <span class="muted">(optional)</span></legend>
        <Input bind:value={note} placeholder="Why is this muted?" aria-label="Note" maxlength={500} />
      </fieldset>

      {#if error}<Notice tone="bad">{error}</Notice>{/if}
    </form>
  {/if}
  {#snippet footer()}
    <Button variant="secondary" onclick={onclose}>Cancel</Button>
    <Button type="submit" form="mute-form" disabled={busy}>{busy ? 'Muting' : 'Mute'}</Button>
  {/snippet}
</Modal>

<style>
  .form { display: flex; flex-direction: column; gap: 18px; }
  fieldset { border: none; margin: 0; padding: 0; min-width: 0; display: flex; flex-direction: column; gap: 8px; }
  legend { font: var(--up-type-small); color: var(--up-text-secondary); padding: 0; margin-bottom: 8px; }
  .opts { display: flex; flex-direction: column; gap: 2px; }
  .opt {
    display: grid; grid-template-columns: auto auto minmax(0, 1fr); gap: 10px; align-items: center;
    padding: 8px 10px; border-radius: var(--up-radius-control); cursor: pointer; font: var(--up-type-meta);
  }
  .opt:hover { background: var(--up-bg-hover); }
  .opt.on { background: var(--up-accent-tint); }
  .opt input { accent-color: var(--up-accent); margin: 0; }
  .ol { color: var(--up-ink); font-weight: 600; white-space: nowrap; }
  .od { color: var(--up-text-secondary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; text-align: right; }
  .sub { display: flex; flex-direction: column; gap: 8px; padding-top: 4px; }
  .durs { display: flex; flex-wrap: wrap; gap: 6px; }
  .durs button {
    font: var(--up-type-ui); height: 30px; padding: 0 12px; border: none; cursor: pointer; border-radius: var(--up-radius-pill);
    background: var(--up-bg); color: var(--up-ink); box-shadow: inset 0 0 0 1px var(--up-border-control);
  }
  .durs button:hover { background: var(--up-bg-hover); }
  .durs button.on { background: var(--up-accent); color: var(--up-text-on-dark); box-shadow: none; }
  .dt { height: 34px; font: var(--up-type-meta); color: var(--up-ink); background: var(--up-bg); border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); padding: 0 10px; max-width: 260px; }
  @media (max-width: 520px) {
    .opt { grid-template-columns: auto minmax(0, 1fr); }
    .od { grid-column: 2; text-align: left; }
  }
</style>
