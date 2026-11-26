<script lang="ts">
  import type { SuppressedReason } from '../api'
  import { SUPPRESSED_LABEL, SUPPRESSED_HINT } from '../mute'
  let { reason }: { reason: SuppressedReason } = $props()
</script>

<span class="rp {reason}" title={SUPPRESSED_HINT[reason]}>
  <svg viewBox="0 0 12 12" width="10" height="10" aria-hidden="true"><path d="M2 2l8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /><circle cx="6" cy="6" r="4.6" fill="none" stroke="currentColor" stroke-width="1.4" /></svg>
  {SUPPRESSED_LABEL[reason]}
</span>

<style>
  .rp {
    display: inline-flex; align-items: center; gap: 4px; white-space: nowrap;
    font: var(--up-type-caption); font-weight: 600; line-height: 1.5;
    padding: 0 7px; border-radius: var(--up-radius-pill);
    color: var(--up-text-secondary); background: var(--up-bg-hover); box-shadow: var(--up-ring-inset);
  }
  .quiet_hours { color: var(--boop-info-text); background: var(--boop-info); box-shadow: none; }
  .cooldown { color: var(--boop-warning-text); background: var(--boop-warning); box-shadow: none; }
</style>
