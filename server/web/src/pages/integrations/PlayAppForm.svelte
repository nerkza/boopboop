<script lang="ts">
  // Fields shared by the add and edit panels of a Play Console app.
  import { PLAY_MAX_POLL_MINUTES, PLAY_MIN_POLL_MINUTES, type Project } from '../../lib/api'
  import type { PlayForm } from '../../lib/play'
  import Input from '../../lib/ui/Input.svelte'
  import Select from '../../lib/ui/Select.svelte'
  import Switch from '../../lib/ui/Switch.svelte'
  import Notice from '../../lib/ui/Notice.svelte'

  let { form = $bindable(), projects, idPrefix, showEnabled = false, defaultBucket = '' }: { form: PlayForm; projects: Project[]; idPrefix: string; showEnabled?: boolean; defaultBucket?: string } = $props()

  const projectOptions = $derived([{ value: '', label: 'Choose a project…' }, ...projects.map((p) => ({ value: p.id, label: p.name }))])
  const toggles = [
    { key: 'rtdn_enabled', label: 'Real-time notifications', hint: 'Purchases, subscriptions and voided purchases through Pub/Sub.' },
    { key: 'reviews_enabled', label: 'Reviews', hint: 'New and edited reviews from the last week.' },
    { key: 'reports_enabled', label: 'Daily installs and sales', hint: 'One summary a day from the Cloud Storage reports.' },
    { key: 'tracks_enabled', label: 'Release tracks', hint: 'Status and rollout changes on each track.' },
  ] as const
</script>

<div class="fields">
  <label class="f" for="{idPrefix}-pkg">
    <span class="fl">Package name</span>
    <Input id="{idPrefix}-pkg" bind:value={form.package_name} placeholder="uk.co.petrolpal.app" mono maxlength={255} autocomplete="off" spellcheck="false" required />
  </label>
  <label class="f" for="{idPrefix}-name">
    <span class="fl">App name <span class="muted">(optional)</span></span>
    <Input id="{idPrefix}-name" bind:value={form.app_name} placeholder="Defaults to the package name" maxlength={100} />
  </label>
  <label class="f" for="{idPrefix}-project">
    <span class="fl">BoopBoop project</span>
    <Select id="{idPrefix}-project" bind:value={form.project_id} options={projectOptions} />
  </label>
  <label class="f" for="{idPrefix}-poll">
    <span class="fl">Poll interval <span class="muted">(minutes)</span></span>
    <input
      id="{idPrefix}-poll"
      class="num"
      type="number"
      min={PLAY_MIN_POLL_MINUTES}
      max={PLAY_MAX_POLL_MINUTES}
      step="1"
      value={String(form.poll_interval_minutes)}
      oninput={(e) => (form.poll_interval_minutes = Number((e.currentTarget as HTMLInputElement).value))}
    />
  </label>
  <label class="f wide" for="{idPrefix}-bucket">
    <span class="fl">Cloud Storage bucket <span class="muted">(optional)</span></span>
    <Input id="{idPrefix}-bucket" bind:value={form.gcs_bucket} placeholder={defaultBucket ? `Server default: ${defaultBucket}` : 'pubsite_prod_rev_0123456789'} mono maxlength={230} autocomplete="off" spellcheck="false" />
  </label>
</div>

<div class="toggles">
  {#if showEnabled}
    <div class="tg">
      <div class="tt"><div class="tl">Monitoring on</div><div class="th">Turn off to pause every collector for this app.</div></div>
      <Switch checked={form.enabled} onchange={(v) => (form.enabled = v)} label="Monitoring on" />
    </div>
  {/if}
  {#each toggles as t (t.key)}
    <div class="tg">
      <div class="tt"><div class="tl">{t.label}</div><div class="th">{t.hint}</div></div>
      <Switch checked={form[t.key]} onchange={(v) => (form[t.key] = v)} label={t.label} />
    </div>
  {/each}
  {#if form.tracks_enabled}
    <Notice tone="warn">
      Google Play allows one active edit per app for each API user. Reading tracks opens an edit, so it can cancel an edit that your CI is publishing. Turn this on only when the server uses a dedicated polling service account that CI does not use.
    </Notice>
  {:else}
    <p class="caption muted">Release tracks stay off by default. They need a dedicated polling service account that your CI does not share.</p>
  {/if}
</div>

<style>
  .fields { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
  .f { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
  .f.wide { grid-column: 1 / -1; }
  .fl { font: var(--up-type-small); color: var(--up-text-secondary); }
  .f :global(.wrap), .f :global(select) { width: 100%; }
  .num {
    font: var(--up-type-meta); color: var(--up-ink); background: var(--up-bg); height: 34px; padding: 0 12px; width: 100%;
    border-radius: var(--up-radius-control); border: 1px solid var(--up-border-control); outline: none;
  }
  .num:focus { border-color: var(--up-accent-line); }
  .toggles { display: flex; flex-direction: column; gap: 2px; margin-top: 14px; }
  .tg { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 10px 0; border-top: 1px solid var(--up-border-hairline); }
  .tt { min-width: 0; }
  .tl { font: var(--up-type-meta); font-weight: 600; color: var(--up-ink); }
  .th { font: var(--up-type-caption); color: var(--up-text-muted); margin-top: 2px; line-height: 1.5; }
  .toggles :global(.notice) { margin-top: 8px; }
  .toggles > p { margin-top: 8px; }
  @media (max-width: 560px) {
    .fields { grid-template-columns: 1fr; }
  }
</style>
