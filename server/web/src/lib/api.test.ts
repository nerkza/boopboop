import { describe, it, expect } from 'vitest'
import { buildEventsQuery } from './api'

describe('buildEventsQuery', () => {
  it('is empty with no filters', () => {
    expect(buildEventsQuery({})).toBe('')
    expect(buildEventsQuery({ project: '', grouped: false, q: '   ', tag: [], unread: '' })).toBe('')
  })
  it('encodes filters and repeats tags', () => {
    const qs = buildEventsQuery({ project: 'prj_1', level: 'error', grouped: true, q: ' disk full ', tag: ['env=prod', 'team'], unread: 'true', limit: 50 })
    const p = new URLSearchParams(qs.slice(1))
    expect(qs.startsWith('?')).toBe(true)
    expect(p.get('project')).toBe('prj_1')
    expect(p.get('level')).toBe('error')
    expect(p.get('grouped')).toBe('true')
    expect(p.get('q')).toBe('disk full')
    expect(p.getAll('tag')).toEqual(['env=prod', 'team'])
    expect(p.get('unread')).toBe('true')
    expect(p.get('limit')).toBe('50')
  })
  it('escapes awkward values', () => {
    expect(buildEventsQuery({ tag: ['path=a&b=c'] })).toBe('?tag=path%3Da%26b%3Dc')
  })
})
