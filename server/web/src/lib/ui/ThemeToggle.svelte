<script lang="ts">
  import { theme, nextThemePref, THEME_LABEL } from '../theme.svelte'
  const pref = $derived(theme.pref)
  const label = $derived(`Theme: ${THEME_LABEL[pref]}. Switch to ${THEME_LABEL[nextThemePref(pref)]}.`)
</script>

<button type="button" class="tt" onclick={() => theme.cycle()} aria-label={label} title={label}>
  {#if pref === 'light'}
    <svg viewBox="0 0 20 20" width="16" height="16" aria-hidden="true"><circle cx="10" cy="10" r="3.6" fill="currentColor" /><g stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><path d="M10 1.8v2M10 16.2v2M1.8 10h2M16.2 10h2M4.2 4.2l1.4 1.4M14.4 14.4l1.4 1.4M4.2 15.8l1.4-1.4M14.4 5.6l1.4-1.4" /></g></svg>
  {:else if pref === 'dark'}
    <svg viewBox="0 0 20 20" width="16" height="16" aria-hidden="true"><path d="M16.5 12.4A7 7 0 0 1 7.6 3.5a7 7 0 1 0 8.9 8.9Z" fill="currentColor" /></svg>
  {:else}
    <svg viewBox="0 0 20 20" width="16" height="16" aria-hidden="true"><circle cx="10" cy="10" r="7" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M10 3a7 7 0 0 1 0 14Z" fill="currentColor" /></svg>
  {/if}
</button>

<style>
  .tt {
    width: 32px; height: 32px; display: inline-flex; align-items: center; justify-content: center;
    border: none; background: transparent; color: var(--up-text-muted); cursor: pointer;
    border-radius: var(--up-radius-control);
  }
  .tt:hover { color: var(--up-ink); background: var(--up-bg-hover); }
</style>
