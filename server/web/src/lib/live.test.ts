import { describe, it, expect } from 'vitest'
import { retryDelay, live } from './live.svelte'

describe('live stream helpers', () => {
  it('backs off exponentially with a cap', () => {
    expect(retryDelay(0)).toBe(2000)
    expect(retryDelay(1)).toBe(4000)
    expect(retryDelay(3)).toBe(16000)
    expect(retryDelay(20)).toBe(60000)
  })
  it('tracks the unread count', () => {
    live.setUnread(7)
    expect(live.unread).toBe(7)
    live.setUnread(undefined)
    expect(live.unread).toBe(7)
  })
})

describe('live stream reconnect', () => {
  it('signals handlers when the stream opens again after a drop, and checks the session on CLOSED', async () => {
    const { vi } = await import('vitest')
    const { RECONNECTED } = await import('./live.svelte')
    const api = await import('./api')
    const instances: any[] = []
    class FakeES {
      static CLOSED = 2
      readyState = 0
      onopen: (() => void) | null = null
      onerror: (() => void) | null = null
      constructor(public url: string) {
        instances.push(this)
      }
      addEventListener() {}
      close() {}
    }
    vi.stubGlobal('EventSource', FakeES)
    const login = vi.fn()
    api.setLoginHandler(login)
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ auth_required: true, authenticated: false }), { status: 200 })))
    vi.useFakeTimers()
    const seen: string[] = []
    const off = live.on((t) => seen.push(t))
    try {
      live.connect()
      instances[0].onopen()
      expect(live.status).toBe('live')
      expect(seen).toEqual([]) // the first open is not a reconnect

      instances[0].readyState = FakeES.CLOSED
      instances[0].onerror()
      expect(live.status).toBe('retrying')
      await vi.waitFor(() => expect(login).toHaveBeenCalled())

      vi.advanceTimersByTime(2000)
      instances[1].onopen()
      expect(seen).toEqual([RECONNECTED])
    } finally {
      off()
      live.disconnect()
      vi.useRealTimers()
      vi.unstubAllGlobals()
    }
  })
})
