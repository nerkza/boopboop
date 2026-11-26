<script lang="ts">
  import { link } from '../router.svelte'
  let { items, active }: { items: { label: string; href: string; badge?: number | null; badgeLabel?: string }[]; active: string } = $props()
  let nav = $state<HTMLElement | null>(null)
  let links = $state<Record<string, HTMLElement>>({})
  let indicator = $state({ left: 0, width: 0, ready: false })

  // Sliding underline: measure the active link and move the indicator to it.
  $effect(() => {
    const el = links[active]
    if (!el || !nav) return
    // Re-measure when a badge changes the width of an earlier tab.
    void items.map((i) => i.badge).join()
    const measure = () => {
      indicator = { left: el.offsetLeft, width: el.offsetWidth, ready: true }
    }
    measure()
    requestAnimationFrame(measure)
    if (document.fonts?.ready) document.fonts.ready.then(measure)
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  })
</script>

<nav bind:this={nav}>
  {#each items as it (it.href)}
    <a href={it.href} class:active={it.href === active} onclick={link} bind:this={links[it.href]} aria-current={it.href === active ? 'page' : undefined}
      >{it.label}{#if it.badge}<span class="badge" aria-label={it.badgeLabel ?? `${it.badge} new`}>{it.badge > 999 ? '999+' : it.badge}</span>{/if}</a
    >
  {/each}
  <span class="indicator" class:ready={indicator.ready} style="left: {indicator.left}px; width: {indicator.width}px"></span>
</nav>

<style>
  nav {
    position: relative;
    display: flex;
    gap: var(--up-space-5);
    border-bottom: 1px solid var(--up-border-hairline);
    overflow: visible;
  }
  a {
    font: var(--up-type-ui);
    padding: 0 0 10px;
    color: var(--up-text-muted);
    white-space: nowrap;
    transition: color 120ms ease-out;
  }
  a:hover { color: var(--up-ink); }
  a { display: inline-flex; align-items: center; gap: 6px; }
  .badge {
    font: var(--up-type-caption); font-weight: 700; min-width: 18px; height: 18px; padding: 0 5px; line-height: 18px; text-align: center;
    border-radius: var(--up-radius-pill); background: var(--up-accent-tint); color: var(--up-accent-hover); font-variant-numeric: tabular-nums;
  }
  a.active { color: var(--up-ink); }
  .indicator {
    position: absolute;
    bottom: -1px;
    height: 2px;
    pointer-events: none;
    background: var(--up-accent);
    opacity: 0;
    transition: left 200ms cubic-bezier(0.2, 0, 0, 1), width 200ms cubic-bezier(0.2, 0, 0, 1), opacity 120ms ease-out;
  }
  .indicator.ready { opacity: 1; }
  /* Five tabs do not fit a phone: scroll the row inside itself, never the page. */
  @media (max-width: 520px) {
    nav { gap: var(--up-space-4); overflow-x: auto; overflow-y: hidden; scrollbar-width: none; -webkit-overflow-scrolling: touch; }
    nav::-webkit-scrollbar { display: none; }
    .indicator { bottom: 0; }
  }
  @media (prefers-reduced-motion: reduce) {
    .indicator { transition: none; }
  }
</style>
