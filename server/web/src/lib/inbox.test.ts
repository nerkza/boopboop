import { describe, it, expect } from 'vitest'
import { matchesFilter, mergeCreated, mergeUpdated, shouldReloadOnUpdate, applyProject, projectAccent, visibleTags, toggleTag, tagMatches, type InboxFilter } from './inbox'
import type { Event } from './api'

const base: InboxFilter = { project: '', level: '', silenced: '', unread: false, q: '', tags: [] }
let n = 0
const ev = (over: Partial<Event> = {}): Event => ({
  id: `evt_${++n}`, project_id: 'prj_1', project_name: 'Uini', project_slug: 'uini', project_icon: 'circle:mint', source: 'ci', type: '',
  level: 'info', title: 'Deploy ok', body: '', fingerprint: 'fp', group_key: 'fp', data: {}, occurred_at: '', created_at: '2026-11-26T10:00:00Z', silenced: false, read: false, ...over,
})

describe('matchesFilter', () => {
  it('matches project by id or slug, level, read and silenced state', () => {
    const e = ev({ level: 'error', tags: { env: 'prod' } })
    expect(matchesFilter(e, base)).toBe(true)
    expect(matchesFilter(e, { ...base, project: 'uini' })).toBe(true)
    expect(matchesFilter(e, { ...base, project: 'prj_2' })).toBe(false)
    expect(matchesFilter(e, { ...base, level: 'info' })).toBe(false)
    expect(matchesFilter({ ...e, read: true }, { ...base, unread: true })).toBe(false)
    expect(matchesFilter(e, { ...base, silenced: 'true' })).toBe(false)
  })
  it('matches tags and search text', () => {
    const e = ev({ title: 'Disk Full', tags: { env: 'prod', team: 'core' } })
    expect(matchesFilter(e, { ...base, tags: ['env=prod', 'team'] })).toBe(true)
    expect(matchesFilter(e, { ...base, tags: ['env=dev'] })).toBe(false)
    expect(matchesFilter(e, { ...base, q: 'disk' })).toBe(true)
    expect(matchesFilter(e, { ...base, q: 'core' })).toBe(true)
    expect(matchesFilter(e, { ...base, q: 'memory' })).toBe(false)
    expect(tagMatches(undefined, 'env')).toBe(false)
  })
})

describe('list merges', () => {
  it('prepends new events and ignores duplicates', () => {
    const a = ev()
    const b = ev({ fingerprint: 'other', group_key: 'other' })
    const list = mergeCreated([a], b, false)
    expect(list.map((x) => x.id)).toEqual([b.id, a.id])
    expect(mergeCreated(list, b, false)).toBe(list)
  })
  it('folds repeats into the grouped row and moves it to the top', () => {
    const old = ev({ group: { count: 3, unread: 1, first_seen: '2026-11-26T08:00:00Z', last_seen: '2026-11-26T09:00:00Z' } })
    const other = ev({ fingerprint: 'x', group_key: 'x' })
    const fresh = ev({ created_at: '2026-11-26T11:00:00Z' })
    const list = mergeCreated([other, old], fresh, true)
    expect(list).toHaveLength(2)
    expect(list[0].id).toBe(fresh.id)
    expect(list[0].group).toEqual({ count: 4, unread: 2, first_seen: '2026-11-26T08:00:00Z', last_seen: '2026-11-26T11:00:00Z' })
  })
  it('groups on group_key, not fingerprint, and gives a new group a count of one', () => {
    const old = ev({ fingerprint: 'mc:signup:13:47', group_key: 'signups', group: { count: 1, unread: 1, first_seen: 'a', last_seen: 'a' } })
    const fresh = ev({ fingerprint: 'mc:signup:13:49', group_key: 'signups', created_at: 'b' })
    expect(mergeCreated([old], fresh, true)[0].group).toEqual({ count: 2, unread: 2, first_seen: 'a', last_seen: 'b' })
    const lone = ev({ fingerprint: '', group_key: 'ci||Deploy ok', read: true, created_at: 'c' })
    const out = mergeCreated([old], lone, true)
    expect(out).toHaveLength(2)
    expect(out[0].group).toEqual({ count: 1, unread: 0, first_seen: 'c', last_seen: 'c' })
  })
  it('updates in place keeping group info', () => {
    const g = ev({ group: { count: 2, unread: 2, first_seen: 'a', last_seen: 'b' } })
    const out = mergeUpdated([g], { ...g, read: true, group: undefined })
    expect(out[0].read).toBe(true)
    expect(out[0].group?.count).toBe(2)
    const same = [g]
    expect(mergeUpdated(same, ev())).toBe(same)
  })
  it('removes updated rows that no longer match the active filter', () => {
    const unread = ev({ title: 'Needs attention', read: false })
    const kept = mergeUpdated([unread], { ...unread, read: true }, base)
    expect(kept).toHaveLength(1)
    expect(kept[0].read).toBe(true)
    const dropped = mergeUpdated([unread], { ...unread, read: true }, { ...base, unread: true })
    expect(dropped).toHaveLength(0)
  })
  it('requests an authoritative reload when grouped membership filters are active', () => {
    expect(shouldReloadOnUpdate(true, { ...base, unread: true })).toBe(true)
    expect(shouldReloadOnUpdate(true, { ...base, silenced: 'false' })).toBe(true)
    expect(shouldReloadOnUpdate(true, base)).toBe(false)
    expect(shouldReloadOnUpdate(false, { ...base, unread: true })).toBe(false)
  })
  it('applies project changes', () => {
    const out = applyProject([ev(), ev({ project_id: 'prj_2' })], { id: 'prj_1', name: 'New', icon: 'ring:blush', color: '#ff0000', slug: 'new' })
    expect(out[0].project_name).toBe('New')
    expect(out[0].project_color).toBe('#ff0000')
    expect(out[1].project_name).toBe('Uini')
    const logo = applyProject([ev()], { id: 'prj_1', name: 'Uini', icon: 'circle:mint', color: '', slug: 'uini', logo_version: '0123456789abcdef' })
    expect(logo[0].project_logo_version).toBe('0123456789abcdef')
  })
})

describe('row helpers', () => {
  it('picks the project accent', () => {
    expect(projectAccent('#123456', 'circle:mint')).toBe('#123456')
    expect(projectAccent('', 'circle:mint')).toBe('#5FBF9F')
    expect(projectAccent('', '🚀')).toBe('transparent')
  })
  it('limits visible tags', () => {
    expect(visibleTags({ b: '2', a: '1', c: '3' }, 2)).toEqual({ shown: [['a', '1'], ['b', '2']], hidden: 1 })
    expect(visibleTags(undefined, 3)).toEqual({ shown: [], hidden: 0 })
    expect(visibleTags({ a: '1' }, 0)).toEqual({ shown: [], hidden: 1 })
  })
  it('toggles tag filters', () => {
    expect(toggleTag([], 'env=prod')).toEqual(['env=prod'])
    expect(toggleTag(['env=prod'], 'env=prod')).toEqual([])
  })
})
