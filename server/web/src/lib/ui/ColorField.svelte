<script lang="ts">
  // Swatch palette + hex input + clear. Emits "" for no colour.
  import { isHex } from '../colors'
  let { value, swatches, onchange, label, allowClear = true }: { value: string; swatches: { name: string; hex: string }[]; onchange: (v: string) => void; label: string; allowClear?: boolean } = $props()
  // svelte-ignore state_referenced_locally
  let draft = $state(value)
  $effect(() => {
    draft = value
  })
  const current = $derived((value || '').toLowerCase())
  function commit() {
    const v = draft.trim()
    if (v === '' && allowClear) onchange('')
    else if (isHex(v)) onchange(v.toLowerCase())
    else draft = value
  }
</script>

<div class="cf" role="group" aria-label={label}>
  <div class="sw">
    {#each swatches as s (s.hex)}
      <button type="button" class="dot" class:on={current === s.hex.toLowerCase()} style="--c: {s.hex}" aria-label={s.name} aria-pressed={current === s.hex.toLowerCase()} title={s.name} onclick={() => onchange(s.hex.toLowerCase())}></button>
    {/each}
  </div>
  <div class="hex">
    <input type="color" value={isHex(value) ? value : '#7c83e8'} aria-label="{label}: custom colour" oninput={(e) => onchange((e.currentTarget as HTMLInputElement).value.toLowerCase())} />
    <input class="txt" bind:value={draft} placeholder="#rrggbb" aria-label="{label}: hex" maxlength={7} spellcheck="false" onchange={commit} onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), commit())} />
    {#if allowClear}
      <button type="button" class="clear" onclick={() => onchange('')} disabled={!value}>Clear</button>
    {/if}
  </div>
</div>

<style>
  .cf { display: flex; flex-direction: column; gap: 8px; align-items: flex-end; }
  .sw { display: flex; gap: 6px; flex-wrap: wrap; justify-content: flex-end; max-width: 300px; }
  .dot { width: 22px; height: 22px; border-radius: 50%; padding: 0; cursor: pointer; background: var(--c); border: 2px solid var(--up-bg); box-shadow: 0 0 0 1px var(--up-border-control); }
  .dot.on { box-shadow: 0 0 0 2px var(--up-ink); }
  .hex { display: flex; gap: 6px; align-items: center; }
  input[type='color'] { width: 30px; height: 30px; border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); padding: 2px; background: var(--up-bg); cursor: pointer; }
  .txt { width: 92px; height: 30px; font: var(--up-type-code); color: var(--up-ink); background: var(--up-bg); border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); padding: 0 8px; outline: none; }
  .txt:focus { border-color: var(--up-accent-line); }
  .clear { font: var(--up-type-ui); height: 30px; padding: 0 10px; border: none; background: transparent; color: var(--up-text-secondary); cursor: pointer; border-radius: var(--up-radius-control); }
  .clear:hover:not(:disabled) { background: var(--up-bg-hover); color: var(--up-ink); }
  .clear:disabled { color: var(--up-text-inactive); cursor: default; }
  @media (max-width: 520px) { .cf, .sw { align-items: flex-start; justify-content: flex-start; } }
</style>
