<script lang="ts">
  // A button that toggles an anchored panel. Escape and outside clicks close it.
  import type { Snippet } from 'svelte'
  import { pop } from '../motion'
  let { label, trigger, children, align = 'end', active = false }: { label: string; trigger: Snippet; children: Snippet; align?: 'start' | 'end'; active?: boolean } = $props()
  let open = $state(false)
  let root = $state<HTMLElement | null>(null)
  let button = $state<HTMLButtonElement | null>(null)
  const id = `pop-${Math.random().toString(36).slice(2, 8)}`
  // On narrow phones the panel is pinned to the viewport below the trigger, so it can never run off the left edge.
  let top = $state(0)
  function toggle() {
    if (!open && button) top = Math.round(button.getBoundingClientRect().bottom + 6)
    open = !open
  }
  $effect(() => {
    if (!open) return
    const onDown = (e: PointerEvent) => {
      if (root && !root.contains(e.target as Node)) open = false
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        open = false
        button?.focus()
      }
    }
    document.addEventListener('pointerdown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  })
</script>

<div class="pop" bind:this={root}>
  <button type="button" class="trig" class:open class:active bind:this={button} aria-expanded={open} aria-controls={open ? id : undefined} aria-label={label} onclick={toggle}>{@render trigger()}</button>
  {#if open}
    <div class="panel {align}" {id} role="dialog" aria-label={label} style="--pop-top: {top}px" in:pop>{@render children()}</div>
  {/if}
</div>

<style>
  .pop { position: relative; display: inline-block; }
  .trig {
    font: var(--up-type-ui); height: 28px; padding: 0 10px; display: inline-flex; align-items: center; gap: 6px;
    border: none; border-radius: var(--up-radius-control); cursor: pointer;
    background: var(--up-bg); color: var(--up-ink); box-shadow: inset 0 0 0 1px var(--up-border-control);
  }
  .trig:hover, .trig.open { background: var(--up-bg-hover); }
  .trig.active { box-shadow: inset 0 0 0 1px var(--up-accent-line); color: var(--up-accent-hover); }
  .panel {
    position: absolute; top: calc(100% + 6px); z-index: 30; width: 300px; max-width: calc(100vw - 32px);
    background: var(--up-bg); border: 1px solid var(--up-border-hairline); border-radius: var(--up-radius-tooltip);
    box-shadow: var(--up-shadow-pop); padding: 14px; transform-origin: top right;
  }
  .panel.end { right: 0; }
  .panel.start { left: 0; transform-origin: top left; }
  @media (max-width: 480px) {
    .panel, .panel.end, .panel.start {
      position: fixed; top: var(--pop-top); left: 16px; right: 16px; width: auto; max-width: none;
      max-height: calc(100dvh - var(--pop-top) - 16px); overflow-y: auto; transform-origin: top center;
    }
  }
</style>
