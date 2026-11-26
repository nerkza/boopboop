<script lang="ts">
  import { api, LEVELS, PUSH_SOUNDS, INTERRUPTION_LEVELS, MAX_COOLDOWN_SECONDS, type Level, type LevelPush, type QuietHours, type PushSound, type InterruptionLevel } from '../../lib/api'
  import { prefs } from '../../lib/prefs.svelte'
  import { LEVEL_LABEL, SOUND_LABEL, INTERRUPTION_LABEL } from '../../lib/levels'
  import { GLOBAL_COOLDOWNS, cooldownLabel } from '../../lib/mute'
  import Card from '../../lib/ui/Card.svelte'
  import SettingRow from '../../lib/ui/SettingRow.svelte'
  import Switch from '../../lib/ui/Switch.svelte'
  import Select from '../../lib/ui/Select.svelte'
  import Input from '../../lib/ui/Input.svelte'
  import Button from '../../lib/ui/Button.svelte'
  import LevelBadge from '../../lib/ui/LevelBadge.svelte'
  import Notice from '../../lib/ui/Notice.svelte'
  import { panel } from '../../lib/motion'

  let { onerror }: { onerror: (m: string) => void } = $props()

  const browserTz = (() => {
    try {
      return Intl.DateTimeFormat().resolvedOptions().timeZone || 'Europe/London'
    } catch {
      return 'Europe/London'
    }
  })()
  const zones: string[] = (() => {
    try {
      const z = (Intl as any).supportedValuesOf?.('timeZone') as string[] | undefined
      if (z?.length) return z.includes('UTC') ? z : ['UTC', ...z]
    } catch {
      /* old engine */
    }
    return ['UTC', 'Europe/London', browserTz]
  })()

  let qh = $state<QuietHours | null>(null)
  let qhDirty = $state(false)
  let qhSaving = $state(false)
  let qhSaved = $state(false)
  let customCd = $state(false)

  $effect(() => {
    const p = prefs.value
    if (!p || qhDirty) return
    const q = { ...p.quiet_hours }
    // Before quiet hours are first set up, suggest this browser's time zone.
    if (!q.enabled && q.timezone === 'UTC') q.timezone = browserTz
    qh = q
  })

  function editQh(patch: Partial<QuietHours>) {
    if (!qh) return
    qh = { ...qh, ...patch }
    qhDirty = true
    qhSaved = false
  }
  async function saveQh() {
    if (!qh) return
    qhSaving = true
    try {
      prefs.set(await api.updatePreferences({ quiet_hours: qh }))
      qhDirty = false
      qhSaved = true
    } catch (e: any) {
      onerror(e.message)
    } finally {
      qhSaving = false
    }
  }
  async function toggleQh(v: boolean) {
    editQh({ enabled: v })
    await saveQh()
  }

  async function setCooldown(raw: string) {
    if (raw === 'custom') {
      customCd = true
      return
    }
    customCd = false
    await saveCooldown(Number(raw))
  }
  async function saveCooldown(n: number) {
    if (!Number.isFinite(n) || n < 0 || n > MAX_COOLDOWN_SECONDS) {
      onerror(`Cooldown must be between 0 and ${MAX_COOLDOWN_SECONDS} seconds.`)
      return
    }
    try {
      prefs.set(await api.updatePreferences({ default_cooldown_seconds: Math.round(n) }))
    } catch (e: any) {
      onerror(e.message)
    }
  }

  async function setLevelPush(l: Level, patch: Partial<LevelPush>) {
    const p = prefs.value
    if (!p) return
    const next = { ...p.level_push_config, [l]: { ...p.level_push_config[l], ...patch } }
    try {
      prefs.set(await api.updatePreferences({ level_push_config: next }))
    } catch (e: any) {
      onerror(e.message)
    }
  }

  const bypassOptions = $derived.by(() => {
    const base = [
      { value: 'critical', label: 'Critical only' },
      { value: 'error', label: 'Error & Critical' },
      { value: '', label: 'None' },
    ]
    const cur = qh?.bypass_level ?? ''
    if (cur && !base.some((o) => o.value === cur)) base.splice(2, 0, { value: cur, label: `${LEVEL_LABEL[cur as Level]} and above` })
    return base
  })
  const zoneOptions = $derived.by(() => {
    const list = qh && !zones.includes(qh.timezone) ? [qh.timezone, ...zones] : zones
    return list.map((z) => ({ value: z, label: z.replaceAll('_', ' ') }))
  })
  const cd = $derived(prefs.value?.default_cooldown_seconds ?? 0)
  const cdOptions = $derived.by(() => {
    const o = GLOBAL_COOLDOWNS.map((c) => ({ value: String(c.value), label: c.label }))
    if (!GLOBAL_COOLDOWNS.some((c) => c.value === cd)) o.push({ value: String(cd), label: cooldownLabel(cd) })
    o.push({ value: 'custom', label: 'Custom…' })
    return o
  })
  const soundOptions = PUSH_SOUNDS.map((v) => ({ value: v, label: SOUND_LABEL[v] }))
  const intOptions = INTERRUPTION_LEVELS.map((v) => ({ value: v, label: INTERRUPTION_LABEL[v] }))
</script>

<Card title="Quiet hours & delivery">
  {#if !prefs.value || !qh}
    <p class="muted">Loading…</p>
  {:else}
    <SettingRow label="Quiet hours" hint="Events are stored but not pushed during these hours, except levels that bypass them.">
      <Switch checked={qh.enabled} onchange={toggleQh} label="Quiet hours" />
    </SettingRow>
    <div class="qh" class:off={!qh.enabled}>
      <label class="f"><span class="caption muted">Start</span><input type="time" value={qh.start} required onchange={(e) => editQh({ start: (e.currentTarget as HTMLInputElement).value })} /></label>
      <label class="f"><span class="caption muted">End</span><input type="time" value={qh.end} required onchange={(e) => editQh({ end: (e.currentTarget as HTMLInputElement).value })} /></label>
      <label class="f tz"><span class="caption muted">Time zone</span><Select value={qh.timezone} options={zoneOptions} aria-label="Time zone" onchange={(e) => editQh({ timezone: (e.currentTarget as HTMLSelectElement).value })} /></label>
      <label class="f"><span class="caption muted">Bypass</span><Select value={qh.bypass_level} options={bypassOptions} aria-label="Levels that bypass quiet hours" onchange={(e) => editQh({ bypass_level: (e.currentTarget as HTMLSelectElement).value as Level | '' })} /></label>
    </div>
    {#if qhDirty || qhSaved}
      <div class="save" transition:panel>
        {#if qhSaved && !qhDirty}<span class="caption muted" aria-live="polite">Saved</span>{/if}
        {#if qhDirty}<Button size="sm" onclick={saveQh} disabled={qhSaving}>{qhSaving ? 'Saving' : 'Save quiet hours'}</Button>{/if}
      </div>
    {/if}
    {#if qh.start === qh.end}<Notice tone="warn">Start and end must differ.</Notice>{/if}

    <SettingRow label="Default fingerprint cooldown" hint="After a push, repeats of the same fingerprint stay quiet for this long. Projects can override it. A critical event always pushes once.">
      <div class="cd">
        <Select value={customCd ? 'custom' : String(cd)} options={cdOptions} onchange={(e) => setCooldown((e.currentTarget as HTMLSelectElement).value)} style="width: 160px" aria-label="Default cooldown" />
        {#if customCd}
          <span class="row"><Input type="number" min="0" max={MAX_COOLDOWN_SECONDS} value={String(cd)} style="width: 100px" aria-label="Cooldown in seconds" onchange={(e) => saveCooldown(Number((e.currentTarget as HTMLInputElement).value))} /><span class="caption muted">seconds</span></span>
        {/if}
      </div>
    </SettingRow>

    <div class="lp-head">
      <div class="setting">Per-level push sound & interruption</div>
      <div class="hint">A project's own sound overrides these. Time-sensitive can break through Focus.</div>
    </div>
    <div class="lp" role="table" aria-label="Per-level push settings">
      <div class="lpr th" role="row"><span role="columnheader">Level</span><span role="columnheader">Sound</span><span role="columnheader">Interruption</span></div>
      {#each LEVELS as l (l)}
        {@const c = prefs.value.level_push_config[l] ?? { sound: 'default', interruption_level: 'auto' }}
        <div class="lpr" role="row">
          <span role="cell"><LevelBadge level={l} /></span>
          <span role="cell"><Select value={c.sound} options={soundOptions} aria-label="{LEVEL_LABEL[l]} sound" onchange={(e) => setLevelPush(l, { sound: (e.currentTarget as HTMLSelectElement).value as PushSound })} /></span>
          <span role="cell"><Select value={c.interruption_level} options={intOptions} aria-label="{LEVEL_LABEL[l]} interruption level" onchange={(e) => setLevelPush(l, { interruption_level: (e.currentTarget as HTMLSelectElement).value as InterruptionLevel })} /></span>
        </div>
      {/each}
    </div>
  {/if}
</Card>

<style>
  .qh { display: grid; grid-template-columns: 110px 110px minmax(0, 1fr) 160px; gap: 10px; padding: 0 0 14px; }
  .qh.off { opacity: 0.6; }
  .f { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
  .f :global(.wrap) { display: block; }
  input[type='time'] { height: 34px; font: var(--up-type-meta); color: var(--up-ink); background: var(--up-bg); border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); padding: 0 10px; width: 100%; }
  .save { display: flex; justify-content: flex-end; align-items: center; gap: 10px; padding-bottom: 12px; }
  .cd { display: flex; flex-direction: column; gap: 6px; align-items: flex-end; }
  .lp-head { padding: 14px 0 8px; border-top: 1px solid var(--up-border-hairline); }
  .hint { font: var(--up-type-caption); color: var(--up-text-muted); margin-top: 3px; line-height: 1.5; }
  .lp { display: flex; flex-direction: column; gap: 6px; }
  .lpr { display: grid; grid-template-columns: 110px minmax(0, 1fr) minmax(0, 1fr); gap: 10px; align-items: center; }
  .lpr :global(.wrap) { display: block; }
  .th { font: var(--up-type-caption); color: var(--up-text-muted); }
  @media (max-width: 600px) {
    .qh { grid-template-columns: 1fr 1fr; }
    .tz { grid-column: 1 / span 2; }
    .lpr { grid-template-columns: 84px minmax(0, 1fr) minmax(0, 1fr); gap: 6px; }
    .cd { align-items: flex-start; }
  }
</style>
