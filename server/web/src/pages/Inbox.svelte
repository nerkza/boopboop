<script lang="ts">
  import { api, LEVELS, type Event, type Project, type TagCount } from '../lib/api'
  import { link, groupPath } from '../lib/router.svelte'
  import { relative, clock, fullDate, dayGroup, seenRange } from '../lib/format'
  import { LEVEL_LABEL } from '../lib/levels'
  import { live, RECONNECTED } from '../lib/live.svelte'
  import { layout } from '../lib/layout.svelte'
  import { matchesFilter, mergeCreated, mergeUpdated, shouldReloadOnUpdate, applyProject, projectAccent, visibleTags, toggleTag } from '../lib/inbox'
  import { suppressedReason } from '../lib/mute'
  import Card from '../lib/ui/Card.svelte'
  import Select from '../lib/ui/Select.svelte'
  import Button from '../lib/ui/Button.svelte'
  import LevelBadge from '../lib/ui/LevelBadge.svelte'
  import Empty from '../lib/ui/Empty.svelte'
  import Notice from '../lib/ui/Notice.svelte'
  import ProjectIcon from '../lib/ui/ProjectIcon.svelte'
  import TagPill from '../lib/ui/TagPill.svelte'
  import ReasonPill from '../lib/ui/ReasonPill.svelte'
  import Popover from '../lib/ui/Popover.svelte'
  import DisplayPanel from '../lib/ui/DisplayPanel.svelte'
  import MuteDialog from '../lib/ui/MuteDialog.svelte'
  import { rowIn, reorder, soft, panel } from '../lib/motion'
  import Skeleton from '../lib/ui/Skeleton.svelte'

  const params = typeof location !== 'undefined' ? new URLSearchParams(location.search) : new URLSearchParams()

  let events = $state<Event[]>([])
  let projects = $state<Project[]>([])
  let tagCounts = $state<TagCount[]>([])
  let cursor = $state<string | undefined>()
  let loading = $state(true)
  let resetting = $state(false)
  let reloadPending = $state(false)
  let loadingMore = $state(false)
  let error = $state('')
  let flash = $state('')
  let project = $state(params.get('project') ?? '')
  let level = $state(params.get('level') ?? '')
  let silenced = $state(params.get('silenced') ?? '')
  let unreadOnly = $state(params.get('unread') === 'true')
  let tags = $state<string[]>(params.getAll('tag'))
  let search = $state(params.get('q') ?? '')
  let q = $state(params.get('q') ?? '')
  let now = $state(new Date())
  let muteFor = $state<Event | null>(null)
  let markingAll = $state(false)
  // Collapse repeats of the same group key into one row. Remembered per browser.
  let grouped = $state(readGrouped())
  let requestSeq = 0
  let disposed = false
  let inFlightResetSeq: number | null = null
  let liveDirtyDuringReset = false
  let needsAuthoritativeReload = false
  let dirtyRetryMs = 0
  let dirtyReloadTimer: ReturnType<typeof setTimeout> | null = null
  let flashTimer: ReturnType<typeof setTimeout> | null = null

  function showFlash(msg: string, ms: number) {
    if (disposed) return
    if (flashTimer) clearTimeout(flashTimer)
    flash = msg
    flashTimer = setTimeout(() => {
      flash = ''
      flashTimer = null
    }, ms)
  }
  function scheduleAuthoritativeReload(delayMs = 150) {
    if (disposed) return
    reloadPending = true
    if (dirtyReloadTimer) clearTimeout(dirtyReloadTimer)
    dirtyReloadTimer = setTimeout(() => {
      dirtyReloadTimer = null
      if (!disposed) load(true, true)
    }, delayMs)
  }
  function markDirty(delayMs = 150) {
    if (disposed) return
    needsAuthoritativeReload = true
    reloadPending = true
    if (inFlightResetSeq !== null) {
      liveDirtyDuringReset = true
    } else {
      scheduleAuthoritativeReload(delayMs)
    }
  }
  $effect(() => () => {
    disposed = true
    requestSeq++
    inFlightResetSeq = null
    liveDirtyDuringReset = false
    needsAuthoritativeReload = false
    reloadPending = false
    if (flashTimer) clearTimeout(flashTimer)
    if (dirtyReloadTimer) clearTimeout(dirtyReloadTimer)
  })

  function readGrouped(): boolean {
    try {
      return localStorage.getItem('boop.inbox.grouped') !== 'false'
    } catch {
      return true
    }
  }
  function setGrouped(v: boolean) {
    grouped = v
    try {
      localStorage.setItem('boop.inbox.grouped', String(v))
    } catch {
      /* private mode etc. */
    }
  }

  // Debounce the search box into `q`.
  $effect(() => {
    const v = search
    const t = setTimeout(() => (q = v.trim()), 250)
    return () => clearTimeout(t)
  })

  /**
   * Load the first page (reset) or the next page. `silent` skips the skeleton.
   * A reset starts a new request generation; a reply from an older generation
   * (an earlier filter or a "load more" for an earlier list) changes nothing.
   * If SSE frames arrive while a reset load is in flight, a single coalesced
   * authoritative reload runs once it settles so grouped counts, filters and
   * unread totals stay exact.
   */
  async function load(reset = true, silent = false) {
    if (disposed) return
    if (!reset && (loadingMore || loading || resetting || reloadPending || inFlightResetSeq !== null || !cursor)) return
    const seq = reset ? ++requestSeq : requestSeq
    const before = reset ? undefined : cursor
    error = ''
    if (reset) {
      if (dirtyReloadTimer) {
        clearTimeout(dirtyReloadTimer)
        dirtyReloadTimer = null
      }
      inFlightResetSeq = seq
      resetting = true
      liveDirtyDuringReset = false
      loadingMore = false
      if (!silent) loading = true
    } else loadingMore = true
    let keepLoading = false
    try {
      const page = await api.events({ project, level, silenced, grouped, q, tag: tags, unread: unreadOnly ? 'true' : '', before, limit: 50 })
      if (disposed || seq !== requestSeq) return // unmounted or a newer list won
      if (reset) {
        const dirty = inFlightResetSeq === seq && liveDirtyDuringReset
        inFlightResetSeq = null
        resetting = false
        liveDirtyDuringReset = false
        if (dirty) {
          // Discard the stale snapshot so local read changes and newer SSE
          // updates are never overwritten; reload an authoritative snapshot.
          keepLoading = loading && events.length === 0
          needsAuthoritativeReload = true
          scheduleAuthoritativeReload(150)
          return
        }
        events = page.events
        live.setUnread(page.unread_count)
        needsAuthoritativeReload = false
        reloadPending = false
        dirtyRetryMs = 0
      } else {
        events = [...events, ...page.events]
        live.setUnread(page.unread_count)
      }
      cursor = page.next_cursor
      now = new Date()
    } catch (e: any) {
      if (!disposed && seq === requestSeq) {
        const wasDirty = reset && (needsAuthoritativeReload || (inFlightResetSeq === seq && liveDirtyDuringReset))
        if (reset && inFlightResetSeq === seq) {
          inFlightResetSeq = null
          resetting = false
          liveDirtyDuringReset = false
        }
        error = e.message
        if (wasDirty) {
          needsAuthoritativeReload = true
          dirtyRetryMs = dirtyRetryMs ? Math.min(dirtyRetryMs * 2, 30_000) : 1_000
          scheduleAuthoritativeReload(dirtyRetryMs)
        } else if (reset) {
          reloadPending = false
        }
      }
    } finally {
      if (!disposed && seq === requestSeq) {
        if (reset) {
          if (!keepLoading) loading = false
          resetting = false
        } else loadingMore = false
      }
    }
  }

  $effect(() => {
    project
    level
    silenced
    grouped
    unreadOnly
    q
    tags.length
    load(true)
  })

  function loadTags() {
    api.tags().then((r) => {
      if (!disposed) tagCounts = r.tags
    }).catch(() => {})
  }

  $effect(() => {
    api.projects().then((r) => {
      if (!disposed) projects = r.projects
    }).catch(() => {})
    loadTags()
    // Poll only as a fallback when the live stream is down.
    const t = setInterval(() => {
      if (!disposed && live.status !== 'live') load(true, true)
    }, 30_000)
    const tick = setInterval(() => {
      if (!disposed) now = new Date()
    }, 15_000)
    return () => {
      clearInterval(t)
      clearInterval(tick)
    }
  })

  const filter = $derived({ project, level, silenced, unread: unreadOnly, q, tags })

  $effect(() =>
    live.on((type, data) => {
      if (disposed) return
      if (inFlightResetSeq !== null && (type === 'event.created' || type === 'event.updated' || typeof data?.unread_count === 'number')) {
        markDirty(150)
        return
      }
      if (type === 'event.created' && data?.event) {
        if (!loading && matchesFilter(data.event, filter)) events = mergeCreated(events, data.event, grouped)
        now = new Date()
      } else if (type === 'event.updated' && data?.event) {
        if (shouldReloadOnUpdate(grouped, filter)) {
          markDirty(150)
        } else {
          events = mergeUpdated(events, data.event, filter)
        }
      } else if (type === 'events.read_all' || type === RECONNECTED) {
        // After a reconnect, reload quietly so events missed while offline appear.
        load(true, true)
      } else if (type === 'project.changed') {
        if (data?.project) events = applyProject(events, data.project)
        api.projects().then((r) => {
          if (!disposed) projects = r.projects
        }).catch(() => {})
      }
    }),
  )

  async function toggleRead(e: Event) {
    const wasRead = e.read
    events = events.map((x) => (x.id === e.id ? { ...x, read: !wasRead } : x))
    try {
      const r = wasRead ? await api.markUnread(e.id) : await api.markRead(e.id)
      if (disposed) return
      live.setUnread(r.unread_count)
      if (inFlightResetSeq !== null || shouldReloadOnUpdate(grouped, filter)) {
        markDirty(50)
      }
      if (!shouldReloadOnUpdate(grouped, filter)) {
        events = mergeUpdated(events, r.event, filter)
      }
    } catch (err: any) {
      if (disposed) return
      events = events.map((x) => (x.id === e.id ? { ...x, read: wasRead } : x))
      error = err.message
    }
  }

  function open(e: Event, ev: MouseEvent) {
    // Opening a single event marks it read; the detail page confirms it with the server.
    if (!e.group || e.group.count <= 1) events = events.map((x) => (x.id === e.id ? { ...x, read: true } : x))
    link(ev)
  }

  async function markAllRead() {
    markingAll = true
    try {
      const r = await api.readAll({ project_id: project || undefined, level: level || undefined })
      if (disposed) return
      live.setUnread(r.unread_count)
      if (inFlightResetSeq !== null) {
        markDirty(50)
      }
      events = events.map((x) => (matchesFilter({ ...x, read: false }, { project, level, silenced: '', unread: false, q: '', tags: [] }) ? { ...x, read: true } : x))
      showFlash(r.updated === 0 ? 'Nothing to mark read.' : `Marked ${r.updated} event${r.updated === 1 ? '' : 's'} read.`, 3000)
    } catch (e: any) {
      if (disposed) return
      error = e.message
    } finally {
      if (!disposed) markingAll = false
    }
  }

  function setTag(tag: string) {
    tags = toggleTag(tags, tag)
  }

  function clearFilters() {
    project = ''
    level = ''
    silenced = ''
    unreadOnly = false
    tags = []
    search = ''
    q = ''
  }

  const groups = $derived.by(() => {
    const out: { label: string; items: Event[] }[] = []
    for (const e of events) {
      const label = dayGroup(e.created_at, now)
      const g = out[out.length - 1]
      if (g && g.label === label) g.items.push(e)
      else out.push({ label, items: [e] })
    }
    return out
  })

  const L = $derived(layout.prefs)
  const topTags = $derived.by(() => {
    const active = new Set(tags)
    const list = [...tagCounts].sort((a, b) => b.count - a.count).slice(0, 10)
    // Active filters always show, even when they are not in the top list.
    for (const t of tags) {
      const [k, v = ''] = t.split('=')
      if (!list.some((x) => `${x.key}=${x.value}` === t)) list.unshift({ key: k, value: v, count: 0 })
    }
    return list.map((t) => ({ ...t, id: `${t.key}=${t.value}`, active: active.has(`${t.key}=${t.value}`) }))
  })
  const hasFilters = $derived(!!(project || level || silenced || unreadOnly || tags.length || q))
  const scopeLabel = $derived(
    project || level
      ? `Mark ${[level ? LEVEL_LABEL[level as keyof typeof LEVEL_LABEL]?.toLowerCase() : '', project ? projects.find((p) => p.id === project)?.name ?? 'project' : ''].filter(Boolean).join(' ')} read`
      : 'Mark all read',
  )
  const unread = $derived(live.unread)
  const liveLabel = $derived(live.status === 'live' ? 'Live' : live.status === 'off' ? 'Offline' : 'Reconnecting')

  function stamp(s: string) {
    return L.timestampStyle === 'absolute' ? clock(s, now) : relative(s, now)
  }
</script>

<div class="stack inbox">
  <div class="head">
    <div class="ttl">
      <h1>Inbox</h1>
      {#if unread}<span class="ucount">{unread} unread</span>{/if}
      <span class="live {live.status}" role="status" title={live.status === 'live' ? 'Receiving events as they arrive' : 'Live updates paused; retrying'}><span class="ld"></span>{liveLabel}</span>
    </div>
    <div class="hacts">
      <Button variant="secondary" size="sm" onclick={markAllRead} disabled={markingAll || !unread} title={project || level ? 'Only events matching the project and level filters' : 'Every unread event'}>{scopeLabel}</Button>
      <Popover label="Display options" active={!layout.isDefault}>
        {#snippet trigger()}
          <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M2 4h7M12 4h2M2 8h2M7 8h7M2 12h9M14 12h0" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /><circle cx="10.5" cy="4" r="1.6" fill="none" stroke="currentColor" stroke-width="1.4" /><circle cx="5.5" cy="8" r="1.6" fill="none" stroke="currentColor" stroke-width="1.4" /><circle cx="12.5" cy="12" r="1.6" fill="none" stroke="currentColor" stroke-width="1.4" /></svg>
          <span class="dlabel">Display</span>
        {/snippet}
        <DisplayPanel />
      </Popover>
    </div>
  </div>

  <div class="filters">
    <div class="search">
      <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><circle cx="7" cy="7" r="4.8" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M10.6 10.6 14 14" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /></svg>
      <input type="search" bind:value={search} placeholder="Search title, body, source, data…" aria-label="Search events" onkeydown={(e) => e.key === 'Escape' && (search = '')} />
      {#if search}
        <button type="button" class="clear" aria-label="Clear search" onclick={() => ((search = ''), (q = ''))}>×</button>
      {/if}
    </div>
    <div class="toolbar">
      <Select bind:value={project} options={[{ value: '', label: 'All projects' }, ...projects.map((p) => ({ value: p.id, label: p.name }))]} aria-label="Project" />
      <Select bind:value={level} options={[{ value: '', label: 'All levels' }, ...LEVELS.map((l) => ({ value: l, label: LEVEL_LABEL[l] }))]} aria-label="Level" />
      <Select bind:value={silenced} options={[{ value: '', label: 'Pushed and silenced' }, { value: 'true', label: 'Silenced only' }, { value: 'false', label: 'Pushed only' }]} aria-label="Silenced" />
      <button type="button" class="chip" class:on={unreadOnly} aria-pressed={unreadOnly} onclick={() => (unreadOnly = !unreadOnly)}><span class="udot"></span>Unread</button>
      <button type="button" class="chip" class:on={grouped} aria-pressed={grouped} onclick={() => setGrouped(!grouped)}>Group repeats</button>
      {#if hasFilters}
        <button type="button" class="reset" onclick={clearFilters}>Clear filters</button>
      {/if}
    </div>
    {#if topTags.length}
      <div class="tags" role="group" aria-label="Filter by tag">
        {#each topTags as t (t.id)}
          <TagPill tagKey={t.key} value={t.value} active={t.active} onselect={setTag} size="md" />
        {/each}
      </div>
    {/if}
  </div>

  {#if error}
    <div transition:panel><Notice tone="bad">{error}</Notice></div>
  {/if}
  {#if flash}
    <div transition:panel><Notice tone="good">{flash}</Notice></div>
  {/if}

  <div class="list d-{L.density}" class:nostripe={!L.showProjectStripe}>
    {#if loading && events.length === 0}
      <Card flush>
        <div class="group">&nbsp;</div>
        <Skeleton rows={6} />
      </Card>
    {:else if events.length === 0}
      <Card>
        {#if hasFilters}
          <Empty title="No events match">Try a different search or <button type="button" class="linkish" onclick={clearFilters}>clear the filters</button>.</Empty>
        {:else}
          <Empty title={silenced === 'true' ? 'No silenced events' : 'No events yet'}>
            {#if projects.length === 0}
              <a href="/projects" onclick={link}>Create a project</a> to get an API key, then send your first boop.
            {:else}
              Send one with curl or a client, or use the test button in <a href="/settings" onclick={link}>settings</a>.
            {/if}
          </Empty>
        {/if}
      </Card>
    {:else}
      <div class="wrap">
        {#each groups as g, gi (g.label)}
          <div class="group" in:soft>{g.label}</div>
          {#each g.items as e, i (e.id)}
            {@const repeats = e.group && e.group.count > 1 ? e.group : null}
            {@const href = repeats ? groupPath(e.project_id, e.group_key) : `/events/${e.id}`}
            {@const reason = suppressedReason(e)}
            {@const vt = visibleTags(e.tags, L.showTags ? L.maxVisibleTags : 0)}
            <div class="ev" class:unread={!e.read} style="--accent: {projectAccent(e.project_color, e.project_icon)}" in:rowIn={{ i: gi * 4 + i }} animate:reorder>
              <span class="stripe" aria-hidden="true"></span>
              <div class="proj">
                <ProjectIcon icon={e.project_icon} projectId={e.project_id} logo={e.project_logo_version} size={14} />
                <span>{e.project_name}</span>
              </div>
              <div class="main">
                <div class="title">
                  {#if !e.read}<span class="udot" aria-hidden="true"></span>{/if}
                  <a class="t" {href} onclick={(ev) => open(e, ev)}>{#if !e.read}<span class="sr-only">Unread: </span>{/if}{e.title}</a>
                  {#if repeats}<span class="count" title="{repeats.count} occurrences, {repeats.unread} unread">×{repeats.count}</span>{/if}
                  {#if L.density === 'compact' && L.showBody && e.body && !repeats}<span class="ibody">{e.body}</span>{/if}
                </div>
                {#if L.density !== 'compact'}
                  {#if repeats}
                    <div class="body seen">{seenRange(repeats.first_seen, repeats.last_seen, now)}</div>
                  {:else if L.showBody && e.body}<div class="body">{e.body}</div>{/if}
                {/if}
                {#if (L.showSource && e.source) || vt.shown.length || reason}
                  <div class="meta">
                    {#if reason}<ReasonPill {reason} />{/if}
                    {#if L.showSource && e.source}<span class="src mono">{e.source}</span>{/if}
                    {#each vt.shown as [k, v] (k)}
                      <TagPill tagKey={k} value={v} active={tags.includes(`${k}=${v}`)} onselect={setTag} />
                    {/each}
                    {#if vt.hidden}<span class="more-tags">+{vt.hidden}</span>{/if}
                  </div>
                {/if}
              </div>
              <div class="lvl"><LevelBadge level={e.level} /></div>
              <div class="end">
                <time class="time" datetime={e.created_at} title={fullDate(e.created_at)}>{stamp(e.created_at)}</time>
                <div class="acts">
                  <button type="button" class="act" onclick={() => toggleRead(e)} aria-label={e.read ? `Mark “${e.title}” unread` : `Mark “${e.title}” read`} title={e.read ? 'Mark unread' : 'Mark read'}>
                    {#if e.read}
                      <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><circle cx="8" cy="8" r="4" fill="none" stroke="currentColor" stroke-width="1.6" /></svg>
                    {:else}
                      <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M3.5 8.5l3 3 6-7" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" /></svg>
                    {/if}
                  </button>
                  <button type="button" class="act" onclick={() => (muteFor = e)} aria-label="Mute events like “{e.title}”" title="Mute…">
                    <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M3 6h2.2L8.5 3v10L5.2 10H3z" fill="currentColor" /><path d="M11 6l3 4M14 6l-3 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" /></svg>
                  </button>
                </div>
              </div>
            </div>
          {/each}
        {/each}
        {#if cursor}
          <div class="more">
            <Button variant="ghost" size="sm" onclick={() => load(false)} disabled={loadingMore || resetting || reloadPending}>{loadingMore ? 'Loading' : 'Load more'}</Button>
          </div>
        {/if}
      </div>
    {/if}
  </div>
</div>

<MuteDialog
  event={muteFor}
  open={!!muteFor}
  onclose={() => (muteFor = null)}
  ondone={(_, msg) => showFlash(msg, 4000)}
/>

<style>
  .inbox { gap: var(--up-space-4); }
  .head { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
  .ttl { display: flex; align-items: baseline; gap: 10px; min-width: 0; }
  h1 { font: var(--up-type-metric); letter-spacing: -0.01em; color: var(--up-ink); }
  .ucount { font: var(--up-type-small); color: var(--up-accent-hover); }
  .live { display: inline-flex; align-items: center; gap: 6px; font: var(--up-type-caption); color: var(--up-text-muted); }
  .ld { width: 7px; height: 7px; border-radius: 50%; background: var(--up-text-inactive); }
  .live.live .ld { background: var(--up-alt-mint); box-shadow: 0 0 0 0 color-mix(in srgb, var(--up-alt-mint) 50%, transparent); animation: beat 2.4s ease-out infinite; }
  .live.retrying .ld, .live.connecting .ld { background: var(--up-degraded-strong); }
  @keyframes beat { 0% { box-shadow: 0 0 0 0 color-mix(in srgb, var(--up-alt-mint) 45%, transparent); } 70%, 100% { box-shadow: 0 0 0 6px transparent; } }
  @media (prefers-reduced-motion: reduce) { .live.live .ld { animation: none; } }
  .hacts { display: flex; align-items: center; gap: 8px; }

  .filters { display: flex; flex-direction: column; gap: 10px; }
  .search {
    display: flex; align-items: center; gap: 8px; height: 38px; padding: 0 10px 0 12px;
    border: 1px solid var(--up-border-control); border-radius: var(--up-radius-control); background: var(--up-bg); color: var(--up-text-muted);
  }
  .search:focus-within { border-color: var(--up-accent-line); }
  .search input { flex: 1; min-width: 0; border: none; outline: none; background: transparent; font: var(--up-type-meta); color: var(--up-ink); height: 100%; }
  .search input:focus-visible { outline: none; }
  .search input::placeholder { color: var(--up-text-inactive); }
  .search input::-webkit-search-cancel-button { display: none; }
  .clear { border: none; background: var(--up-bg-hover); color: var(--up-text-secondary); width: 22px; height: 22px; border-radius: 50%; cursor: pointer; font-size: 15px; line-height: 1; padding: 0; }
  .clear:hover { color: var(--up-ink); }
  .toolbar { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
  .chip {
    font: var(--up-type-ui); height: 34px; padding: 0 12px; display: inline-flex; align-items: center; gap: 7px;
    border: none; border-radius: var(--up-radius-control); cursor: pointer; white-space: nowrap;
    background: var(--up-bg); color: var(--up-text-secondary); box-shadow: inset 0 0 0 1px var(--up-border-control);
  }
  .chip:hover { color: var(--up-ink); background: var(--up-bg-hover); }
  .chip.on { background: var(--up-accent-tint); color: var(--up-accent-hover); box-shadow: inset 0 0 0 1px var(--up-accent-line); }
  .chip .udot { background: currentColor; }
  .reset, .linkish { font: var(--up-type-ui); border: none; background: none; color: var(--up-accent); cursor: pointer; padding: 0 4px; }
  .reset:hover, .linkish:hover { color: var(--up-accent-hover); }
  .tags { display: flex; gap: 6px; flex-wrap: wrap; }

  /* ---- list ---- */
  .wrap {
    background: var(--up-bg); border: 1px solid var(--up-border-hairline); border-radius: var(--up-radius-card);
    padding: var(--up-space-2); box-shadow: var(--up-shadow-card);
  }
  .d-cards .wrap { background: transparent; border: none; padding: 0; box-shadow: none; display: flex; flex-direction: column; gap: 8px; }
  .group { font: var(--up-type-caption); color: var(--up-text-muted); padding: 8px var(--up-space-4) 4px; }
  .d-cards .group { padding: 8px 4px 0; }

  .ev {
    position: relative;
    display: grid;
    grid-template-columns: 120px minmax(0, 1fr) 84px 64px;
    gap: var(--up-space-4);
    align-items: center;
    padding: 12px var(--up-space-4) 12px calc(var(--up-space-4) + 2px);
    border-radius: var(--up-radius-control);
    color: var(--up-ink);
    transition: background 120ms ease-out;
  }
  .ev:hover { background: var(--up-bg-hover); }
  .ev:focus-within { background: var(--up-bg-hover); }
  .d-compact .ev { padding-top: 6px; padding-bottom: 6px; gap: var(--up-space-3); }
  .d-cards .ev { background: var(--up-bg); border: 1px solid var(--up-border-hairline); border-radius: var(--up-radius-tooltip); box-shadow: var(--up-shadow-card); padding: 14px var(--up-space-4) 14px calc(var(--up-space-4) + 4px); }
  .d-cards .ev:hover { background: var(--up-bg-hover); border-color: var(--up-border-control); }

  .stripe { position: absolute; left: 4px; top: 10px; bottom: 10px; width: 3px; border-radius: 2px; background: var(--accent); }
  .d-compact .stripe { top: 7px; bottom: 7px; }
  .d-cards .stripe { left: 0; top: 0; bottom: 0; width: 4px; border-radius: var(--up-radius-tooltip) 0 0 var(--up-radius-tooltip); }
  .nostripe .stripe { display: none; }

  .proj { font: var(--up-type-meta); color: var(--up-text-secondary); display: flex; gap: 6px; align-items: center; min-width: 0; }
  .proj span:last-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .main { min-width: 0; }
  .title { font: var(--up-type-row-title); font-weight: 500; display: flex; align-items: center; gap: 8px; min-width: 0; }
  .unread .title { font-weight: 700; }
  .t { color: var(--up-ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .t:hover { color: var(--up-ink); }
  /* The title link covers the whole row; buttons and tags sit above it. */
  .t::after { content: ''; position: absolute; inset: 0; border-radius: inherit; }
  .t:focus-visible { outline: none; }
  .ev:has(.t:focus-visible) { box-shadow: inset 0 0 0 2px var(--up-accent-line); }
  .udot { width: 7px; height: 7px; border-radius: 50%; background: var(--up-accent); flex: none; }
  .ibody { font: var(--up-type-meta); color: var(--up-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; flex: 1 1 0; }
  .count { font: var(--up-type-small); color: var(--up-accent-hover); background: var(--up-accent-tint); border-radius: var(--up-radius-pill); padding: 1px 8px; flex: none; }
  .seen { color: var(--up-text-secondary); }
  .body { font: var(--up-type-meta); color: var(--up-text-muted); margin-top: 2px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .meta { display: flex; align-items: center; gap: 6px; margin-top: 6px; min-width: 0; flex-wrap: wrap; position: relative; z-index: 1; }
  .d-compact .meta { margin-top: 3px; }
  .src { color: var(--up-text-secondary); font: var(--up-type-caption); font-family: var(--up-font-mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 180px; }
  .more-tags { font: var(--up-type-caption); color: var(--up-text-muted); }
  .lvl { min-width: 0; }
  .end { position: relative; display: flex; justify-content: flex-end; align-items: center; min-height: 28px; }
  .time { font: var(--up-type-caption); color: var(--up-text-muted); text-align: right; white-space: nowrap; font-variant-numeric: tabular-nums; }
  .acts { position: absolute; right: -6px; top: 50%; transform: translateY(-50%); z-index: 2; display: flex; gap: 2px; opacity: 0; pointer-events: none; transition: opacity 120ms ease-out; background: var(--up-bg-hover); border-radius: var(--up-radius-control); padding: 2px; }
  .ev:hover .acts, .ev:focus-within .acts { opacity: 1; pointer-events: auto; }
  .act { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border: none; background: transparent; color: var(--up-text-secondary); cursor: pointer; border-radius: var(--up-radius-control); }
  .act:hover { background: var(--up-bg); color: var(--up-ink); box-shadow: var(--up-ring-inset); }
  .more { display: flex; justify-content: center; padding: 10px 0 4px; }
  .dlabel { white-space: nowrap; }

  /* Touch screens have no hover: keep the row actions visible. */
  @media (hover: none) {
    .acts { position: static; transform: none; opacity: 1; pointer-events: auto; background: none; margin-left: 4px; }
  }
  @media (max-width: 600px) {
    .ev { grid-template-columns: minmax(0, 1fr) auto; grid-template-rows: auto auto; gap: 4px 10px; }
    .proj { grid-column: 1; grid-row: 1; }
    .end { grid-column: 2; grid-row: 1; }
    .main { grid-column: 1 / span 2; grid-row: 2; }
    .lvl { display: none; }
    .acts { position: static; transform: none; opacity: 1; pointer-events: auto; background: none; margin-left: 4px; }
    .toolbar :global(.wrap) { flex: 1 1 140px; }
    .dlabel { display: none; }
  }
</style>
