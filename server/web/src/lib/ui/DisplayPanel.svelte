<script lang="ts">
  // Inbox "Display" options: density, what each row shows, timestamps. Changes apply live.
  import { layout, MAX_TAGS_LIMIT, type Density, type TimestampStyle } from '../layout.svelte'
  import Segmented from './Segmented.svelte'
  import Switch from './Switch.svelte'
  const p = $derived(layout.prefs)
  const toggles: { key: 'showBody' | 'showTags' | 'showSource' | 'showProjectStripe'; label: string }[] = [
    { key: 'showBody', label: 'Body text' },
    { key: 'showTags', label: 'Tags' },
    { key: 'showSource', label: 'Source' },
    { key: 'showProjectStripe', label: 'Project colour stripe' },
  ]
</script>

<div class="dp">
  <div class="sec">
    <div class="lbl">Density</div>
    <Segmented label="Density" value={p.density} options={[{ value: 'compact', label: 'Compact' }, { value: 'comfortable', label: 'Comfortable' }, { value: 'cards', label: 'Cards' }]} onchange={(v: Density) => layout.set('density', v)} />
  </div>
  <div class="sec">
    <div class="lbl">Show</div>
    {#each toggles as t (t.key)}
      <div class="tr"><span>{t.label}</span><Switch checked={p[t.key]} label={t.label} onchange={(v) => layout.set(t.key, v)} /></div>
    {/each}
    <div class="tr">
      <label for="max-tags">Tags per row</label>
      <input id="max-tags" type="number" min="0" max={MAX_TAGS_LIMIT} value={p.maxVisibleTags} disabled={!p.showTags} oninput={(e) => layout.set('maxVisibleTags', Number((e.currentTarget as HTMLInputElement).value))} />
    </div>
  </div>
  <div class="sec">
    <div class="lbl">Timestamps</div>
    <Segmented label="Timestamps" value={p.timestampStyle} options={[{ value: 'relative', label: '2m ago' }, { value: 'absolute', label: '09:31' }]} onchange={(v: TimestampStyle) => layout.set('timestampStyle', v)} />
  </div>
  <div class="foot">
    <button type="button" class="reset" onclick={() => layout.reset()} disabled={layout.isDefault}>Reset to defaults</button>
  </div>
</div>

<style>
  .dp { display: flex; flex-direction: column; gap: 14px; }
  .sec { display: flex; flex-direction: column; gap: 8px; }
  .sec :global(.seg) { width: 100%; }
  .lbl { font: var(--up-type-caption); color: var(--up-text-muted); }
  .tr { display: flex; align-items: center; justify-content: space-between; gap: 12px; font: var(--up-type-meta); color: var(--up-ink); }
  input[type='number'] { width: 60px; height: 28px; font: var(--up-type-meta); color: var(--up-ink); background: var(--up-bg); border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); padding: 0 8px; }
  input:disabled { opacity: 0.5; }
  .foot { border-top: 1px solid var(--up-border-hairline); padding-top: 10px; display: flex; justify-content: flex-end; }
  .reset { font: var(--up-type-ui); border: none; background: none; color: var(--up-accent); cursor: pointer; padding: 4px 6px; border-radius: var(--up-radius-control); }
  .reset:hover:not(:disabled) { color: var(--up-accent-hover); background: var(--up-accent-tint); }
  .reset:disabled { color: var(--up-text-inactive); cursor: default; }
</style>
