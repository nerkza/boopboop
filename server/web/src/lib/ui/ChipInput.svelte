<script lang="ts">
  // Editable list of short strings shown as chips. Enter or comma adds; Backspace on empty removes the last.
  let { values, onchange, placeholder = 'Add…', label, max = 20, maxLength = 64, suggestions = [] as string[] }: { values: string[]; onchange: (v: string[]) => void; placeholder?: string; label: string; max?: number; maxLength?: number; suggestions?: string[] } = $props()
  let draft = $state('')
  const listId = `chips-${Math.random().toString(36).slice(2, 8)}`
  function add() {
    const v = draft.trim().replace(/,+$/, '').trim()
    draft = ''
    if (!v || values.includes(v) || values.length >= max) return
    onchange([...values, v])
  }
  function remove(v: string) {
    onchange(values.filter((x) => x !== v))
  }
</script>

<div class="chips" role="group" aria-label={label}>
  {#each values as v (v)}
    <span class="chip">{v}<button type="button" aria-label="Remove {v}" onclick={() => remove(v)}>×</button></span>
  {/each}
  {#if values.length < max}
    <input
      bind:value={draft}
      {placeholder}
      aria-label={label}
      maxlength={maxLength}
      list={suggestions.length ? listId : undefined}
      onkeydown={(e) => {
        if (e.key === 'Enter' || e.key === ',') {
          e.preventDefault()
          add()
        } else if (e.key === 'Backspace' && !draft && values.length) remove(values[values.length - 1])
      }}
      onblur={add}
    />
    {#if suggestions.length}
      <datalist id={listId}>{#each suggestions as s (s)}<option value={s}></option>{/each}</datalist>
    {/if}
  {/if}
</div>

<style>
  .chips {
    display: flex; flex-wrap: wrap; gap: 6px; align-items: center; min-height: 34px; width: 280px; max-width: 100%;
    padding: 4px 6px; border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); background: var(--up-bg);
  }
  .chips:focus-within { border-color: var(--up-accent-line); }
  .chip { display: inline-flex; align-items: center; gap: 4px; font: var(--up-type-code); padding: 1px 4px 1px 8px; border-radius: var(--up-radius-pill); background: var(--up-accent-tint); color: var(--up-accent-hover); }
  .chip button { border: none; background: none; color: inherit; cursor: pointer; font-size: 14px; line-height: 1; padding: 0 3px; border-radius: 50%; }
  input { flex: 1; min-width: 80px; border: none; outline: none; background: transparent; font: var(--up-type-meta); color: var(--up-ink); height: 24px; }
  input::placeholder { color: var(--up-text-inactive); }
  input:focus-visible { outline: none; }
  @media (max-width: 520px) { .chips { width: 100%; } }
</style>
