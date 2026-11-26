<script lang="ts">
  import { LEVEL_LABEL } from '../levels'
  import type { Level } from '../api'
  let { level, dot = true }: { level: Level | string; dot?: boolean } = $props()
  const l = $derived((level in LEVEL_LABEL ? level : 'info') as Level)
</script>

<span class="badge {l}">
  {#if dot}<span class="dot"></span>{/if}
  {LEVEL_LABEL[l]}
</span>

<style>
  .badge {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    font: var(--up-type-small);
    white-space: nowrap;
    min-width: 76px; /* same width for every level so chips line up in lists */
  }
  /* The dot uses the strong colour; the label uses its AA-calibrated text variant. */
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--s); flex-shrink: 0; }
  .info { color: var(--boop-info-text); --s: var(--boop-info-strong); }
  .success { color: var(--boop-success-text); --s: var(--boop-success-strong); }
  .warning { color: var(--boop-warning-text); --s: var(--boop-warning-strong); }
  .error { color: var(--boop-error-text); --s: var(--boop-error-strong); }
  .critical { color: var(--boop-critical-text); --s: var(--boop-critical-strong); }
</style>
