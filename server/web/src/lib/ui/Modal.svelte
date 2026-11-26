<script lang="ts">
  // Accessible modal built on <dialog>: focus trap, Escape and backdrop click close it.
  import type { Snippet } from 'svelte'
  let { open, title, onclose, children, footer }: { open: boolean; title: string; onclose: () => void; children: Snippet; footer?: Snippet } = $props()
  let dialog = $state<HTMLDialogElement | null>(null)
  // Where the pointer went down: a text selection that starts inside the box
  // and ends on the backdrop must not close the dialog.
  let downOnBackdrop = false
  $effect(() => {
    if (!dialog) return
    if (open && !dialog.open) {
      if (typeof dialog.showModal === 'function') dialog.showModal()
      else dialog.setAttribute('open', '')
    } else if (!open && dialog.open) dialog.close()
  })
</script>

<dialog
  bind:this={dialog}
  aria-label={title}
  onclose={() => open && onclose()}
  onpointerdown={(e) => (downOnBackdrop = e.target === dialog)}
  onclick={(e) => {
    if (e.target === dialog && downOnBackdrop) onclose()
    downOnBackdrop = false
  }}
>
  {#if open}
    <div class="box">
      <header>
        <h2>{title}</h2>
        <button type="button" class="x" aria-label="Close" onclick={onclose}>×</button>
      </header>
      <div class="body">{@render children()}</div>
      {#if footer}<footer>{@render footer()}</footer>{/if}
    </div>
  {/if}
</dialog>

<style>
  dialog {
    padding: 0; border: none; background: transparent; color: var(--up-text);
    width: min(520px, calc(100vw - 24px)); max-height: calc(100dvh - 32px); overflow: visible;
  }
  dialog::backdrop { background: var(--up-scrim); }
  dialog[open] { animation: dlg 180ms cubic-bezier(0.2, 0, 0, 1); }
  dialog[open]::backdrop { animation: fade 180ms ease-out; }
  @keyframes dlg { from { opacity: 0; transform: translateY(8px) scale(0.98); } }
  @keyframes fade { from { opacity: 0; } }
  @media (prefers-reduced-motion: reduce) { dialog[open], dialog[open]::backdrop { animation: none; } }
  .box {
    background: var(--up-bg); border: 1px solid var(--up-border-hairline); border-radius: var(--up-radius-card);
    box-shadow: var(--up-shadow-pop); display: flex; flex-direction: column; max-height: calc(100dvh - 32px);
  }
  header { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 18px 20px 0; }
  h2 { font: var(--up-type-setting); color: var(--up-ink); }
  .x { width: 30px; height: 30px; border: none; background: none; cursor: pointer; font-size: 20px; line-height: 1; color: var(--up-text-muted); border-radius: var(--up-radius-control); }
  .x:hover { background: var(--up-bg-hover); color: var(--up-ink); }
  .body { padding: 14px 20px 18px; overflow-y: auto; }
  footer { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 20px; border-top: 1px solid var(--up-border-hairline); flex-wrap: wrap; }
</style>
