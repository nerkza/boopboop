<script lang="ts">
  import { api, LEVELS, PUSH_SOUNDS, INTERRUPTION_LEVELS, MAX_COOLDOWN_SECONDS, LOGO_MAX_BYTES, LOGO_MAX_PIXELS, LOGO_TYPES, type Project, type ProjectCreated, type ProjectPatch, type PushSound, type InterruptionLevel } from '../lib/api'
  import { PROJECT_SWATCHES } from '../lib/colors'
  import { projectAccent } from '../lib/inbox'
  import { PROJECT_COOLDOWNS, cooldownLabel, projectCooldownMeta } from '../lib/mute'
  import { SOUND_LABEL, INTERRUPTION_LABEL } from '../lib/levels'
  import ColorField from '../lib/ui/ColorField.svelte'
  import ChipInput from '../lib/ui/ChipInput.svelte'
  import { LEVEL_LABEL } from '../lib/levels'
  import { relative } from '../lib/format'
  import Card from '../lib/ui/Card.svelte'
  import Button from '../lib/ui/Button.svelte'
  import Input from '../lib/ui/Input.svelte'
  import Select from '../lib/ui/Select.svelte'
  import Switch from '../lib/ui/Switch.svelte'
  import SettingRow from '../lib/ui/SettingRow.svelte'
  import CodeBlock from '../lib/ui/CodeBlock.svelte'
  import Notice from '../lib/ui/Notice.svelte'
  import Empty from '../lib/ui/Empty.svelte'
  import ProjectIcon from '../lib/ui/ProjectIcon.svelte'
  import IconPicker from '../lib/ui/IconPicker.svelte'
  import { panel, soft, pop, reorder } from '../lib/motion'
  import Skeleton from '../lib/ui/Skeleton.svelte'

  let projects = $state<Project[]>([])
  let loaded = $state(false)
  let error = $state('')
  let newName = $state('')
  let creating = $state(false)
  let revealed = $state<ProjectCreated | null>(null)
  let editing = $state<string | null>(null)
  let confirmDelete = $state<string | null>(null)

  async function load() {
    try {
      projects = (await api.projects()).projects
    } catch (e: any) {
      error = e.message
    } finally {
      loaded = true
    }
  }
  $effect(() => {
    load()
  })

  async function create() {
    if (!newName.trim()) return
    creating = true
    error = ''
    try {
      revealed = await api.createProject({ name: newName.trim() })
      newName = ''
      await load()
    } catch (e: any) {
      error = e.message
    } finally {
      creating = false
    }
  }

  // Projects whose cooldown select shows the custom-seconds input.
  let customCooldown = $state<Record<string, boolean>>({})

  async function patch(p: Project, patch: ProjectPatch) {
    try {
      const updated = await api.updateProject(p.id, patch)
      projects = projects.map((x) => (x.id === p.id ? updated : x))
    } catch (e: any) {
      error = e.message
    }
  }

  async function rotate(p: Project) {
    try {
      revealed = await api.rotateKey(p.id)
    } catch (e: any) {
      error = e.message
    }
  }

  // Logo upload state per project: the busy one and inline errors.
  let logoBusy = $state<string | null>(null)
  let logoError = $state<Record<string, string>>({})
  const logoInputs: Record<string, HTMLInputElement> = {}

  /** Checks the file in the browser first, so most mistakes never leave the page. */
  async function logoProblem(file: File): Promise<string> {
    if (!LOGO_TYPES.includes(file.type)) return 'Choose a PNG or JPEG image.'
    if (file.size > LOGO_MAX_BYTES) return `This image is ${Math.ceil(file.size / 1024)} KB. The limit is ${LOGO_MAX_BYTES / 1024} KB.`
    try {
      const bmp = await createImageBitmap(file)
      const { width, height } = bmp
      bmp.close()
      if (width > LOGO_MAX_PIXELS || height > LOGO_MAX_PIXELS) return `This image is ${width} × ${height} pixels. The limit is ${LOGO_MAX_PIXELS} × ${LOGO_MAX_PIXELS}.`
    } catch {
      // The server decodes the image itself and reports a broken file.
    }
    return ''
  }

  async function uploadLogo(p: Project, input: HTMLInputElement) {
    const file = input.files?.[0]
    input.value = ''
    if (!file) return
    const problem = await logoProblem(file)
    logoError = { ...logoError, [p.id]: problem }
    if (problem) return
    logoBusy = p.id
    try {
      const updated = await api.uploadLogo(p.id, file)
      projects = projects.map((x) => (x.id === p.id ? updated : x))
    } catch (e: any) {
      logoError = { ...logoError, [p.id]: String(e.message).replace(/^invalid project: /, '') }
    } finally {
      logoBusy = null
    }
  }

  async function removeLogo(p: Project) {
    logoError = { ...logoError, [p.id]: '' }
    logoBusy = p.id
    try {
      const updated = await api.removeLogo(p.id)
      projects = projects.map((x) => (x.id === p.id ? updated : x))
    } catch (e: any) {
      logoError = { ...logoError, [p.id]: e.message }
    } finally {
      logoBusy = null
    }
  }

  async function remove(p: Project) {
    try {
      await api.deleteProject(p.id)
      confirmDelete = null
      await load()
    } catch (e: any) {
      error = e.message
    }
  }

  const levelOptions = LEVELS.map((l) => ({ value: l, label: LEVEL_LABEL[l] }))
  const soundOptions = PUSH_SOUNDS.map((v) => ({ value: v, label: SOUND_LABEL[v] }))
  const interruptionOptions = INTERRUPTION_LEVELS.map((v) => ({ value: v, label: INTERRUPTION_LABEL[v] }))
  function cooldownOptions(p: Project) {
    const opts = PROJECT_COOLDOWNS.map((c) => ({ value: String(c.value), label: c.label }))
    if (!PROJECT_COOLDOWNS.some((c) => c.value === p.cooldown_seconds)) opts.push({ value: String(p.cooldown_seconds), label: cooldownLabel(p.cooldown_seconds) })
    opts.push({ value: 'custom', label: 'Custom…' })
    return opts
  }
  function setCooldown(p: Project, v: string) {
    if (v === 'custom') {
      customCooldown = { ...customCooldown, [p.id]: true }
      return
    }
    customCooldown = { ...customCooldown, [p.id]: false }
    patch(p, { cooldown_seconds: Number(v) })
  }
  function setCustomCooldown(p: Project, raw: string) {
    const n = Math.round(Number(raw))
    if (!Number.isFinite(n) || n < 1 || n > MAX_COOLDOWN_SECONDS) {
      error = `Cooldown must be between 1 and ${MAX_COOLDOWN_SECONDS} seconds.`
      return
    }
    patch(p, { cooldown_seconds: n })
  }
  const origin = typeof location !== 'undefined' ? location.origin : 'https://boop.example.com'
</script>

<div class="stack">
  {#if error}<div transition:panel><Notice tone="bad">{error}</Notice></div>{/if}

  {#if revealed}
    <div transition:panel>
    <Card title="API key for {revealed.name}">
      <p class="secondary lead">Copy this key now. It is shown once and only a hash is stored.</p>
      <CodeBlock code={revealed.api_key} />
      <p class="muted lead" style="margin-top: 16px">Send your first boop:</p>
      <CodeBlock
        code={`curl ${origin}/api/v1/events \\\n  -H "Authorization: Bearer ${revealed.api_key}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"title": "Hello from ${revealed.name}", "level": "success"}'`}
      />
      <div class="actions"><Button variant="secondary" onclick={() => (revealed = null)}>Done</Button></div>
    </Card>
    </div>
  {/if}

  <Card title="New project">
    <form
      class="new"
      onsubmit={(e) => {
        e.preventDefault()
        create()
      }}
    >
      <Input bind:value={newName} placeholder="Project name" aria-label="Project name" maxlength={80} required />
      <Button type="submit" disabled={creating || !newName.trim()}>Create</Button>
    </form>
    <p class="muted caption" style="margin-top: 8px">Each project gets its own API key and a shape icon you can change in its settings.</p>
  </Card>

  {#if !loaded}
    {#each [0, 1] as i (i)}
      <Card>
        <Skeleton lines={2} height={13} widths={['35%', '55%']} />
      </Card>
    {/each}
  {:else if projects.length === 0}
    <Card><Empty title="No projects yet">Create one above to get an API key.</Empty></Card>
  {/if}

  {#each projects as p (p.id)}
    <div animate:reorder in:soft>
    <Card compact>
      <div class="phead" style="--accent: {projectAccent(p.color, p.icon)}">
        <span class="accent" aria-hidden="true"></span>
        <ProjectIcon icon={p.icon} projectId={p.id} logo={p.logo_version} size={20} />
        <div class="ptext">
          <div class="pname"><span class="n">{p.name}</span><span class="mono muted caption">{p.slug}</span></div>
          <div class="pmeta muted caption">{p.notify ? `notify ≥ ${LEVEL_LABEL[p.min_level].toLowerCase()}` : 'notifications off'}{p.push_sound && p.push_sound !== 'default' ? ` · ${SOUND_LABEL[p.push_sound].toLowerCase()}` : ''}{projectCooldownMeta(p.cooldown_seconds)} · created {relative(p.created_at)}</div>
          {#if p.tags?.length}
            <div class="ptags">{#each p.tags as t (t)}<span class="ptag mono">{t}</span>{/each}</div>
          {/if}
        </div>
        <Button variant="ghost" size="sm" onclick={() => (editing = editing === p.id ? null : p.id)}>{editing === p.id ? 'Close' : 'Settings'}</Button>
      </div>

      {#if editing === p.id}
        <div class="edit" transition:panel>
          <SettingRow label="Name">
            <Input value={p.name} onchange={(e) => patch(p, { name: (e.currentTarget as HTMLInputElement).value })} style="width: 200px" />
          </SettingRow>
          <SettingRow label="Icon" hint="An abstract shape from the palette, shown next to the project name in the inbox and on your phone. A logo replaces it.">
            <IconPicker value={p.icon} onchange={(v) => patch(p, { icon: v })} />
          </SettingRow>
          <SettingRow label="Logo" hint="A PNG or JPEG up to {LOGO_MAX_BYTES / 1024} KB and {LOGO_MAX_PIXELS} × {LOGO_MAX_PIXELS} pixels. Square images look best.">
            <div class="logo-ctl">
              <div class="row">
                {#if p.logo_version}<ProjectIcon icon={p.icon} projectId={p.id} logo={p.logo_version} size={32} />{/if}
                <input
                  class="sr-only"
                  type="file"
                  accept={LOGO_TYPES.join(',')}
                  tabindex="-1"
                  aria-hidden="true"
                  bind:this={logoInputs[p.id]}
                  onchange={(e) => uploadLogo(p, e.currentTarget)}
                />
                <Button variant="secondary" size="sm" disabled={logoBusy === p.id} onclick={() => logoInputs[p.id]?.click()}>{logoBusy === p.id ? 'Saving' : 'Upload logo'}</Button>
                {#if p.logo_version}<Button variant="ghost" size="sm" disabled={logoBusy === p.id} onclick={() => removeLogo(p)}>Remove logo</Button>{/if}
              </div>
              {#if logoError[p.id]}<p class="logo-err caption" role="alert" in:pop>{logoError[p.id]}</p>{/if}
            </div>
          </SettingRow>
          <SettingRow label="Colour" hint="Accent for the inbox stripe and project badge. Clear to use the icon colour.">
            <ColorField label="Project colour" value={p.color ?? ''} swatches={PROJECT_SWATCHES} onchange={(v) => patch(p, { color: v })} />
          </SettingRow>
          <SettingRow label="Labels" hint="Labels on the project itself, shown in this list. They are not added to events. Press Enter to add.">
            <ChipInput label="Project labels" values={p.tags ?? []} placeholder="e.g. production" maxLength={40} onchange={(v) => patch(p, { tags: v })} />
          </SettingRow>
          <SettingRow label="Push notifications" hint="Turn off to store events without notifying your phone.">
            <Switch checked={p.notify} onchange={(v) => patch(p, { notify: v })} label="Push notifications" />
          </SettingRow>
          <SettingRow label="Minimum level" hint="Only events at or above this level trigger a push.">
            <Select value={p.min_level} options={levelOptions} onchange={(e) => patch(p, { min_level: (e.currentTarget as HTMLSelectElement).value as Project['min_level'] })} style="width: 150px" />
          </SettingRow>
          <SettingRow label="Push sound" hint="Sound on the phone for this project's pushes. Default follows the per-level setting.">
            <Select value={p.push_sound || 'default'} options={soundOptions} onchange={(e) => patch(p, { push_sound: (e.currentTarget as HTMLSelectElement).value as PushSound })} style="width: 150px" aria-label="Push sound" />
          </SettingRow>
          <SettingRow label="Interruption level" hint="How strongly iOS presents the push. Time-sensitive can break through Focus.">
            <Select value={p.interruption_level || 'auto'} options={interruptionOptions} onchange={(e) => patch(p, { interruption_level: (e.currentTarget as HTMLSelectElement).value as InterruptionLevel })} style="width: 150px" aria-label="Interruption level" />
          </SettingRow>
          <SettingRow label="Push cooldown" hint="After a push, repeats of the same fingerprint stay quiet for this long. Off ignores the global default for this project. A critical event always pushes once.">
            <div class="cd">
              <Select value={customCooldown[p.id] ? 'custom' : String(p.cooldown_seconds)} options={cooldownOptions(p)} onchange={(e) => setCooldown(p, (e.currentTarget as HTMLSelectElement).value)} style="width: 170px" aria-label="Push cooldown" />
              {#if customCooldown[p.id]}
                <span class="row" in:pop>
                  <Input type="number" min="1" max={MAX_COOLDOWN_SECONDS} value={String(Math.max(1, p.cooldown_seconds))} style="width: 100px" aria-label="Cooldown in seconds" onchange={(e) => setCustomCooldown(p, (e.currentTarget as HTMLInputElement).value)} />
                  <span class="muted caption">seconds</span>
                </span>
              {/if}
            </div>
          </SettingRow>
          <SettingRow label="API key" hint="Rotating immediately invalidates the current key.">
            <Button variant="secondary" size="sm" onclick={() => rotate(p)}>Rotate key</Button>
          </SettingRow>
          <SettingRow label="Delete project" hint="Removes the project and every event it received.">
            {#if confirmDelete === p.id}
              <div class="row" in:pop>
                <Button variant="secondary" size="sm" onclick={() => (confirmDelete = null)}>Cancel</Button>
                <Button variant="danger" size="sm" onclick={() => remove(p)}>Confirm delete</Button>
              </div>
            {:else}
              <Button variant="danger" size="sm" onclick={() => (confirmDelete = p.id)}>Delete</Button>
            {/if}
          </SettingRow>
        </div>
      {/if}
    </Card>
    </div>
  {/each}
</div>

<style>
  .lead { font: var(--up-type-meta); line-height: 1.6; margin-bottom: 12px; }
  .actions { display: flex; justify-content: flex-end; margin-top: var(--up-space-4); }
  .new { display: flex; gap: var(--up-space-3); align-items: center; }
  .new :global(input:first-child) { flex: 1; }
  .phead { display: flex; align-items: center; gap: 12px; position: relative; padding-left: 10px; }
  .accent { position: absolute; left: -4px; top: 2px; bottom: 2px; width: 4px; border-radius: 2px; background: var(--accent); }
  .ptags { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 6px; }
  .ptag { font: var(--up-type-caption); font-family: var(--up-font-mono); padding: 0 7px; border-radius: var(--up-radius-pill); background: var(--up-bg-hover); color: var(--up-text-secondary); box-shadow: var(--up-ring-inset); }
  .cd { display: flex; flex-direction: column; gap: 6px; align-items: flex-end; }
  @media (max-width: 520px) { .cd { align-items: flex-start; } }
  .ptext { flex: 1; min-width: 0; }
  .pname { display: flex; align-items: baseline; gap: 8px; min-width: 0; }
  .n { font: var(--up-type-row-title); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pmeta { margin-top: 1px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .edit { margin-top: var(--up-space-4); }
  .logo-ctl { display: flex; flex-direction: column; gap: 8px; align-items: flex-end; }
  .logo-err { color: var(--boop-error-text); max-width: 320px; text-align: right; }
  @media (max-width: 520px) { .logo-ctl { align-items: flex-start; } .logo-err { text-align: left; } }
  @media (max-width: 520px) {
    .new { flex-wrap: wrap; }
  }
</style>
