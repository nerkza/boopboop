<script lang="ts">
  import { api, LEVELS, type Level, type LevelColor } from '../../lib/api'
  import { theme, THEME_PREFS, THEME_LABEL, type ThemePref } from '../../lib/theme.svelte'
  import { prefs, applyLevelColors } from '../../lib/prefs.svelte'
  import { DEFAULT_LEVEL_COLORS, isHex } from '../../lib/colors'
  import { LEVEL_LABEL } from '../../lib/levels'
  import Card from '../../lib/ui/Card.svelte'
  import SettingRow from '../../lib/ui/SettingRow.svelte'
  import Segmented from '../../lib/ui/Segmented.svelte'
  import LevelBadge from '../../lib/ui/LevelBadge.svelte'

  let { onerror }: { onerror: (m: string) => void } = $props()

  type Custom = Partial<Record<Level, LevelColor>>
  let draft = $state<Custom>({})
  let saving = $state(false)
  let saved = $state(false)
  let timer: ReturnType<typeof setTimeout> | null = null

  // Follow the server copy until the user starts editing.
  $effect(() => {
    const c = prefs.value?.custom_level_colors
    if (c && !timer) draft = structuredClone($state.snapshot(c) as Custom)
  })

  function value(l: Level, k: 'fill' | 'strong'): string {
    const v = draft[l]?.[k]
    return isHex(v) ? v : DEFAULT_LEVEL_COLORS[l][k]
  }
  function isCustom(l: Level): boolean {
    return !!(draft[l]?.fill || draft[l]?.strong)
  }

  function set(l: Level, k: 'fill' | 'strong', v: string) {
    if (!isHex(v)) return
    const cur = draft[l] ?? { fill: '', strong: '' }
    draft = { ...draft, [l]: { ...cur, [k]: v.toLowerCase() } }
    schedule()
  }
  function resetLevel(l: Level) {
    const { [l]: _, ...rest } = draft
    draft = rest
    schedule()
  }
  function resetAll() {
    draft = {}
    schedule()
  }

  // Preview instantly; save after a short pause so dragging a picker is one write.
  function schedule() {
    applyLevelColors(draft)
    saved = false
    if (timer) clearTimeout(timer)
    timer = setTimeout(save, 500)
  }
  async function save() {
    // The edit is now in flight: let the server copy flow back into the draft.
    timer = null
    saving = true
    try {
      const clean: Custom = {}
      for (const [l, c] of Object.entries(draft) as [Level, LevelColor][]) {
        if (c && (c.fill || c.strong)) clean[l] = { fill: c.fill || '', strong: c.strong || '' }
      }
      prefs.set(await api.updatePreferences({ custom_level_colors: clean }))
      saved = true
    } catch (e: any) {
      onerror(e.message)
      applyLevelColors(prefs.value?.custom_level_colors)
    } finally {
      saving = false
    }
  }
  // Do not save after the card is gone.
  $effect(() => () => {
    if (timer) clearTimeout(timer)
    timer = null
  })
  const anyCustom = $derived(LEVELS.some((l) => isCustom(l)))
</script>

<Card title="Appearance & colours">
  <SettingRow label="Theme" hint="System follows your device. Saved in this browser.">
    <Segmented label="Theme" value={theme.pref} options={THEME_PREFS.map((p) => ({ value: p, label: THEME_LABEL[p] }))} onchange={(v: ThemePref) => theme.set(v)} />
  </SettingRow>
  <div class="lc-head">
    <div>
      <div class="setting">Level colours</div>
      <div class="hint">Fill is the soft background; strong is the dot and label. Labels are adjusted to stay readable in both themes. Synced to every browser and the phone.</div>
    </div>
    <div class="status caption" aria-live="polite">{saving ? 'Saving…' : saved ? 'Saved' : ''}</div>
  </div>
  <div class="levels">
    {#each LEVELS as l (l)}
      <div class="lv">
        <span class="prev" style="background: var(--boop-{l})"><LevelBadge level={l} /></span>
        <label class="pick">
          <span class="caption muted">Fill</span>
          <input type="color" value={value(l, 'fill')} aria-label="{LEVEL_LABEL[l]} fill colour" oninput={(e) => set(l, 'fill', (e.currentTarget as HTMLInputElement).value)} />
          <span class="mono hex">{value(l, 'fill')}</span>
        </label>
        <label class="pick">
          <span class="caption muted">Strong</span>
          <input type="color" value={value(l, 'strong')} aria-label="{LEVEL_LABEL[l]} strong colour" oninput={(e) => set(l, 'strong', (e.currentTarget as HTMLInputElement).value)} />
          <span class="mono hex">{value(l, 'strong')}</span>
        </label>
        <button type="button" class="linkish" disabled={!isCustom(l)} onclick={() => resetLevel(l)}>Reset</button>
      </div>
    {/each}
  </div>
  <div class="foot"><button type="button" class="linkish" disabled={!anyCustom} onclick={resetAll}>Reset all level colours</button></div>
</Card>

<style>
  .lc-head { display: flex; justify-content: space-between; gap: 16px; padding: 14px 0 8px; border-top: 1px solid var(--up-border-hairline); }
  .hint { font: var(--up-type-caption); color: var(--up-text-muted); margin-top: 3px; line-height: 1.5; }
  .status { color: var(--up-text-muted); white-space: nowrap; min-width: 50px; text-align: right; }
  .levels { display: flex; flex-direction: column; gap: 4px; }
  .lv { display: grid; grid-template-columns: 120px 1fr 1fr auto; gap: 12px; align-items: center; padding: 6px 0; }
  .prev { display: inline-flex; padding: 4px 10px; border-radius: var(--up-radius-pill); width: max-content; }
  .prev :global(.badge) { min-width: 0; }
  .pick { display: inline-flex; align-items: center; gap: 8px; min-width: 0; cursor: pointer; }
  .pick input { width: 30px; height: 26px; padding: 1px; border: 1px solid var(--up-border-control); border-radius: 6px; background: var(--up-bg); cursor: pointer; flex: none; }
  .hex { font: var(--up-type-caption); font-family: var(--up-font-mono); color: var(--up-text-secondary); }
  .linkish { font: var(--up-type-ui); border: none; background: none; color: var(--up-accent); cursor: pointer; padding: 4px; }
  .linkish:hover:not(:disabled) { color: var(--up-accent-hover); }
  .linkish:disabled { color: var(--up-text-inactive); cursor: default; }
  .foot { display: flex; justify-content: flex-end; padding-top: 8px; border-top: 1px solid var(--up-border-hairline); margin-top: 6px; }
  @media (max-width: 560px) {
    .lv { grid-template-columns: 1fr auto; row-gap: 6px; }
    .prev { grid-column: 1; }
    .lv > .linkish { grid-column: 2; grid-row: 1; }
    .pick { grid-column: 1 / span 2; }
    .lc-head { flex-direction: column; gap: 4px; }
    .status { text-align: left; }
  }
</style>
