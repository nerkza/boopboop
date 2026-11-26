// Live updates over Server-Sent Events (GET /api/v1/events/stream) plus the
// shared unread count. App.svelte connects once signed in; pages subscribe.
import { api, onLoginRequired } from './api'

export type LiveStatus = 'off' | 'connecting' | 'live' | 'retrying'
export type LiveType = 'event.created' | 'event.updated' | 'events.read_all' | 'silence.changed' | 'project.changed' | 'preferences.changed'
export const LIVE_TYPES: LiveType[] = ['event.created', 'event.updated', 'events.read_all', 'silence.changed', 'project.changed', 'preferences.changed']

/**
 * Sent to handlers (not by the server) when the stream opens again after a
 * drop. Events that arrived while it was down were missed, so pages reload.
 */
export const RECONNECTED = 'stream.reconnected'
export type LiveSignal = LiveType | typeof RECONNECTED

type Handler = (type: LiveSignal, data: any) => void

const state = $state({ status: 'off' as LiveStatus, unread: null as number | null })
const handlers = new Set<Handler>()
let source: EventSource | null = null
let retryTimer: ReturnType<typeof setTimeout> | null = null
let attempts = 0
let wanted = false
// True after the stream dropped, until it opens again.
let dropped = false

/** Backoff for a stream the browser gave up on: 2s, 4s, 8s … capped at 60s. */
export function retryDelay(attempt: number): number {
  return Math.min(60_000, 2000 * 2 ** Math.max(0, attempt))
}

function dispatch(type: LiveType, raw: string) {
  let data: any = null
  try {
    data = raw ? JSON.parse(raw) : null
  } catch {
    return
  }
  if (data && typeof data.unread_count === 'number') state.unread = data.unread_count
  notify(type, data)
}

function notify(type: LiveSignal, data: any) {
  for (const h of handlers) {
    try {
      h(type, data)
    } catch (e) {
      console.error('live handler failed', e)
    }
  }
}

function open() {
  if (typeof EventSource === 'undefined' || !wanted) return
  close()
  state.status = 'connecting'
  const es = new EventSource('/api/v1/events/stream')
  source = es
  es.onopen = () => {
    attempts = 0
    state.status = 'live'
    if (dropped) {
      dropped = false
      notify(RECONNECTED, null)
    }
  }
  es.onerror = () => {
    if (source !== es) return
    dropped = true
    if (es.readyState === EventSource.CLOSED) {
      // The browser will not retry (e.g. 401 or 503); schedule our own.
      state.status = 'retrying'
      source = null
      retryTimer = setTimeout(open, retryDelay(attempts++))
      checkSession()
    } else {
      state.status = 'retrying' // native retry in progress
    }
  }
  for (const t of LIVE_TYPES) es.addEventListener(t, (m) => dispatch(t, (m as MessageEvent).data))
}

/** A closed stream can mean an expired session: ask the server, and show the sign-in screen at once if so. */
function checkSession() {
  api
    .me()
    .then((m) => {
      if (m.auth_required && !m.authenticated) onLoginRequired?.()
    })
    .catch(() => {})
}

function close() {
  if (retryTimer) clearTimeout(retryTimer)
  retryTimer = null
  source?.close()
  source = null
}

if (typeof document !== 'undefined') {
  // Reconnect straight away when a backgrounded tab comes back.
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible' && wanted && state.status !== 'live' && !source) open()
  })
}

export const live = {
  get status(): LiveStatus {
    return state.status
  },
  get unread(): number | null {
    return state.unread
  },
  setUnread(n: number | null | undefined) {
    if (typeof n === 'number') state.unread = n
  },
  connect() {
    if (wanted && source) return
    wanted = true
    attempts = 0
    dropped = false
    open()
  },
  disconnect() {
    wanted = false
    close()
    state.status = 'off'
  },
  /** Subscribe to stream messages; returns the unsubscribe function. */
  on(h: Handler): () => void {
    handlers.add(h)
    return () => handlers.delete(h)
  },
}
