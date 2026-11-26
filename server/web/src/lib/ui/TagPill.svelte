<script lang="ts">
  // A tag pill coloured from the tag styles: exact key=value, then key, then a muted tint.
  // `color` and `label` override the saved style, for a live preview of an unsaved form.
  import { tagPillStyle, pillColors } from '../colors'
  import { prefs } from '../prefs.svelte'
  import { theme } from '../theme.svelte'
  let { tagKey, value, onselect, active = false, size = 'sm', color, label }: { tagKey: string; value: string; onselect?: (tag: string) => void; active?: boolean; size?: 'sm' | 'md'; color?: string; label?: string } = $props()
  const style = $derived(tagPillStyle(prefs.tagStyles, tagKey, value, { color, label }))
  const c = $derived(pillColors(style.color, theme.resolved))
  const text = $derived(style.label || `${tagKey}=${value}`)
</script>

{#if onselect}
  <button
    type="button"
    class="tag {size}"
    class:active
    style="--tb: {c.bg}; --tf: {c.fg}; --tl: {c.border}"
    title="Filter by {tagKey}={value}"
    aria-pressed={active}
    onclick={(e) => {
      e.preventDefault()
      e.stopPropagation()
      onselect(`${tagKey}=${value}`)
    }}
  >{#if style.label}{style.label}{:else}<span class="k">{tagKey}</span><span class="v">{value}</span>{/if}</button>
{:else}
  <span class="tag {size}" style="--tb: {c.bg}; --tf: {c.fg}; --tl: {c.border}" title="{tagKey}={value}">
    {#if style.label}{text}{:else}<span class="k">{tagKey}</span><span class="v">{value}</span>{/if}
  </span>
{/if}

<style>
  .tag {
    display: inline-flex; align-items: center; gap: 4px; max-width: 220px; min-width: 0;
    font: var(--up-type-caption); font-weight: 600; line-height: 1.5;
    padding: 0 8px; border-radius: var(--up-radius-pill);
    background: var(--tb); color: var(--tf); border: 1px solid var(--tl);
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
  }
  .tag.md { font: var(--up-type-small); padding: 2px 10px; }
  .k { opacity: 0.78; font-weight: 500; }
  .k::after { content: '='; opacity: 0.6; margin-left: 1px; }
  .v { overflow: hidden; text-overflow: ellipsis; }
  button.tag { cursor: pointer; }
  button.tag:hover, button.tag.active { box-shadow: inset 0 0 0 1px var(--tf); }
</style>
