<script lang="ts">
  import { api, type TagCount, type TagStyle } from '../../lib/api'
  import { prefs } from '../../lib/prefs.svelte'
  import { PROJECT_SWATCHES, isHex } from '../../lib/colors'
  import Card from '../../lib/ui/Card.svelte'
  import Input from '../../lib/ui/Input.svelte'
  import Button from '../../lib/ui/Button.svelte'
  import ColorField from '../../lib/ui/ColorField.svelte'
  import TagPill from '../../lib/ui/TagPill.svelte'
  import { reorder, soft } from '../../lib/motion'

  let { onerror }: { onerror: (m: string) => void } = $props()
  let tags = $state<TagCount[]>([])
  let key = $state('')
  let value = $state('')
  let color = $state(PROJECT_SWATCHES[0].hex.toLowerCase())
  let label = $state('')
  let busy = $state(false)

  $effect(() => {
    api.tags().then((r) => (tags = r.tags)).catch(() => {})
    prefs.reloadTagStyles()
  })

  const keys = $derived([...new Set(tags.map((t) => t.key))].sort())
  const values = $derived(tags.filter((t) => t.key === key.trim()).map((t) => t.value))
  const styles = $derived([...prefs.tagStyles].sort((a, b) => a.tag_key.localeCompare(b.tag_key) || a.tag_value.localeCompare(b.tag_value)))

  function edit(s: TagStyle) {
    key = s.tag_key
    value = s.tag_value
    color = s.color
    label = s.label
  }

  async function save() {
    if (!key.trim() || !isHex(color)) return
    busy = true
    try {
      await api.putTagStyle({ tag_key: key.trim(), tag_value: value.trim() || undefined, color, label: label.trim() || undefined })
      await prefs.reloadTagStyles()
      key = ''
      value = ''
      label = ''
    } catch (e: any) {
      onerror(e.message)
    } finally {
      busy = false
    }
  }

  async function remove(s: TagStyle) {
    try {
      await api.deleteTagStyle(s.id)
      prefs.setTagStyles(prefs.tagStyles.filter((x) => x.id !== s.id))
    } catch (e: any) {
      onerror(e.message)
    }
  }
</script>

<Card title="Tag styles">
  <p class="secondary lead">Give tags a colour and an optional label. A <span class="mono">key=value</span> style wins over a style for the whole key; other tags get a muted tint.</p>
  {#if styles.length === 0}
    <p class="muted" style="margin-top: 12px">No tag styles yet.</p>
  {:else}
    <div class="list">
      {#each styles as s (s.id)}
        <div class="it" animate:reorder out:soft>
          <TagPill tagKey={s.tag_key} value={s.tag_value || '*'} size="md" />
          <span class="mono muted caption which">{s.tag_value ? `${s.tag_key}=${s.tag_value}` : `${s.tag_key} (any value)`}</span>
          <span class="acts">
            <Button variant="ghost" size="sm" onclick={() => edit(s)}>Edit</Button>
            <Button variant="danger" size="sm" onclick={() => remove(s)}>Remove</Button>
          </span>
        </div>
      {/each}
    </div>
  {/if}
  <form
    class="form"
    onsubmit={(e) => {
      e.preventDefault()
      save()
    }}
  >
    <div class="fields">
      <Input bind:value={key} placeholder="Tag key, e.g. env" aria-label="Tag key" list="ts-keys" mono maxlength={64} required />
      <Input bind:value={value} placeholder="Value (optional)" aria-label="Tag value" list="ts-values" mono maxlength={128} />
      <Input bind:value={label} placeholder="Label (optional)" aria-label="Label" maxlength={40} />
    </div>
    <datalist id="ts-keys">{#each keys as k (k)}<option value={k}></option>{/each}</datalist>
    <datalist id="ts-values">{#each values as v (v)}<option value={v}></option>{/each}</datalist>
    <div class="color-row">
      <span class="caption muted">Colour</span>
      <ColorField label="Tag colour" value={color} swatches={PROJECT_SWATCHES} allowClear={false} onchange={(v) => (color = v)} />
    </div>
    <div class="submit">
      {#if key.trim()}<span class="preview"><TagPill tagKey={key.trim()} value={value.trim() || '*'} size="md" color={isHex(color) ? color : undefined} label={label.trim()} /></span>{/if}
      <Button variant="secondary" type="submit" disabled={busy || !key.trim() || !isHex(color)}>Save style</Button>
    </div>
  </form>
</Card>

<style>
  .lead { font: var(--up-type-meta); line-height: 1.6; }
  .list { display: flex; flex-direction: column; gap: 4px; margin-top: 12px; }
  .it { display: flex; align-items: center; gap: 10px; padding: 6px 8px; border-radius: var(--up-radius-control); min-width: 0; flex-wrap: wrap; }
  .it:hover { background: var(--up-bg-hover); }
  .which { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .acts { display: flex; gap: 6px; }
  .form { margin-top: 16px; padding-top: 16px; border-top: 1px solid var(--up-border-hairline); display: flex; flex-direction: column; gap: 12px; }
  .fields { display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 8px; }
  .color-row { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
  .submit { display: flex; justify-content: flex-end; align-items: center; gap: 12px; }
  .preview { opacity: 0.95; }
  @media (max-width: 560px) {
    .fields { grid-template-columns: 1fr; }
    .color-row { flex-direction: column; }
  }
</style>
