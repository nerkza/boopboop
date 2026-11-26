<script lang="ts">
  import { api, setLoginHandler } from './lib/api'
  import { router, link } from './lib/router.svelte'
  import Tabs from './lib/ui/Tabs.svelte'
  import StatusDot from './lib/ui/StatusDot.svelte'
  import Inbox from './pages/Inbox.svelte'
  import EventDetail from './pages/EventDetail.svelte'
  import Group from './pages/Group.svelte'
  import Projects from './pages/Projects.svelte'
  import Devices from './pages/Devices.svelte'
  import Settings from './pages/Settings.svelte'
  import Integrations from './pages/Integrations.svelte'
  import Setup from './pages/Setup.svelte'
  import Login from './pages/Login.svelte'
  import { pageIn } from './lib/motion'
  import ThemeToggle from './lib/ui/ThemeToggle.svelte'
  import { live } from './lib/live.svelte'
  import { prefs } from './lib/prefs.svelte'
  import './lib/theme.svelte'

  let setupCompleted = $state<boolean | null>(null)
  let apnsConfigured = $state<boolean | null>(null)
  let unreachable = $state(false)
  let authRequired = $state(false)
  let needsLogin = $state(false)
  // True once the app has loaded data for a signed-in session.
  let signedIn = $state(false)
  setLoginHandler(() => (needsLogin = true))

  // Live stream: open while signed in, closed on sign-out or the login screen.
  $effect(() => {
    if (signedIn && !needsLogin) {
      live.connect()
      return () => live.disconnect()
    }
  })
  $effect(() =>
    live.on((type, data) => {
      if (type === 'preferences.changed' && data) prefs.set(data)
    }),
  )
  $effect(() => {
    if (needsLogin) signedIn = false
  })

  async function boot() {
    try {
      const me = await api.me()
      authRequired = me.auth_required
      if (me.auth_required && !me.authenticated) {
        needsLogin = true
        unreachable = false
        return
      }
      needsLogin = false
      const s = await api.status()
      setupCompleted = s.setup_completed
      apnsConfigured = s.apns.configured
      unreachable = false
      if (!s.setup_completed && router.route.name !== 'setup') router.navigate('/setup', true)
      if (!signedIn) {
        signedIn = true
        prefs.load()
        api.unreadCount().then((r) => live.setUnread(r.unread_count)).catch(() => {})
      }
    } catch {
      unreachable = true
    }
  }
  $effect(() => {
    boot()
    const t = setInterval(boot, 60_000)
    return () => clearInterval(t)
  })

  async function signOut() {
    await api.logout().catch(() => {})
    needsLogin = true
  }

  const route = $derived(router.route)
  const unread = $derived(live.unread)
  const tabs = $derived([
    { label: 'Inbox', href: '/', badge: unread, badgeLabel: `${unread} unread` },
    { label: 'Projects', href: '/projects' },
    { label: 'Devices', href: '/devices' },
    { label: 'Integrations', href: '/integrations' },
    { label: 'Settings', href: '/settings' },
  ])
  const activeTab = $derived(route.name === 'event' || route.name === 'group' ? '/' : router.pathname)
</script>

<div class="page">
  <header>
    <a class="brand" href="/" onclick={link}>
      <span class="mark"></span>
      <span class="wordmark">BoopBoop</span>
    </a>
    <div class="right">
      {#if unreachable}
        <StatusDot tone="bad">Server unreachable</StatusDot>
      {:else if needsLogin}
        <span></span>
      {:else if apnsConfigured === false}
        <a href="/settings" onclick={link} class="plain"><StatusDot tone="warn">APNs not configured</StatusDot></a>
      {:else if apnsConfigured}
        <StatusDot tone="ok">Push ready</StatusDot>
      {/if}
      {#if authRequired && !needsLogin}
        <button type="button" class="signout" onclick={signOut}>Sign out</button>
      {/if}
      <ThemeToggle />
    </div>
  </header>

  {#if needsLogin}
    <Login onsuccess={boot} />
  {:else if route.name === 'setup'}
    <Setup onfinished={() => (setupCompleted = true)} />
  {:else}
    <div class="tabs"><Tabs items={tabs} active={activeTab} /></div>
    {#key router.path}
      <div in:pageIn>
        {#if route.name === 'inbox'}
          <Inbox />
        {:else if route.name === 'event'}
          <EventDetail id={route.params.id} />
        {:else if route.name === 'group'}
          <Group project={route.params.project} fingerprint={route.params.fingerprint} />
        {:else if route.name === 'projects'}
          <Projects />
        {:else if route.name === 'devices'}
          <Devices />
        {:else if route.name === 'integrations'}
          <Integrations />
        {:else if route.name === 'settings'}
          <Settings />
        {:else}
          <p class="muted">Nothing here. <a href="/" onclick={link}>Back to the inbox</a>.</p>
        {/if}
      </div>
    {/key}
  {/if}

  <footer class="caption muted">BoopBoop · self-hosted · <a href="/settings" onclick={link}>status</a></footer>
</div>

<style>
  header { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 22px 0; }
  @media (max-width: 480px) {
    /* Keep only the coloured dot of the status line on phones; the text stays for screen readers. */
    .right :global(.s) { font-size: 0; gap: 0; }
  }
  .brand { display: inline-flex; align-items: center; gap: 10px; color: var(--up-ink); }
  .brand:hover { color: var(--up-ink); }
  .mark { width: 22px; height: 22px; border-radius: var(--up-radius-pill); background: var(--up-accent); position: relative; }
  .mark::after { content: ''; position: absolute; inset: 7px; border-radius: 50%; background: var(--up-canvas); }
  .wordmark { font: var(--up-type-wordmark); letter-spacing: 0.02em; }
  .right { display: flex; align-items: center; gap: 14px; min-width: 0; }
  .plain { color: inherit; }
  .signout { background: none; border: none; cursor: pointer; padding: 0; font: var(--up-type-ui); color: var(--up-text-muted); }
  .signout:hover { color: var(--up-ink); }
  .tabs { margin-bottom: var(--up-space-5); }
  footer { margin-top: var(--up-space-6); padding-top: var(--up-space-4); border-top: 1px solid var(--up-border-hairline); }
</style>
