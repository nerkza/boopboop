<script lang="ts" generics="T extends string">
  import { rovingKeydown } from '../roving'
  let { value, options, onchange, label }: { value: T; options: { value: T; label: string }[]; onchange: (v: T) => void; label: string } = $props()
  const selected = $derived(options.findIndex((o) => o.value === value))
  function onkeydown(e: KeyboardEvent) {
    const n = rovingKeydown(e, selected)
    if (n !== null && options[n]) onchange(options[n].value)
  }
</script>

<div class="seg" role="radiogroup" aria-label={label} tabindex="-1" {onkeydown}>
  {#each options as o, i (o.value)}
    <button type="button" role="radio" aria-checked={value === o.value} tabindex={i === Math.max(0, selected) ? 0 : -1} class:on={value === o.value} onclick={() => onchange(o.value)}>{o.label}</button>
  {/each}
</div>

<style>
  .seg { display: inline-flex; padding: 2px; gap: 2px; border-radius: var(--up-radius-control); background: var(--up-bg-hover); box-shadow: inset 0 0 0 1px var(--up-border-control); max-width: 100%; }
  button {
    flex: 1; font: var(--up-type-ui); height: 28px; padding: 0 12px; border: none; cursor: pointer; white-space: nowrap;
    border-radius: 6px; background: transparent; color: var(--up-text-secondary);
  }
  button:hover { color: var(--up-ink); }
  button.on { background: var(--up-bg); color: var(--up-ink); box-shadow: var(--up-shadow-knob); }
</style>
