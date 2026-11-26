import { describe, it, expect } from 'vitest'
import { normalizeLayout, DEFAULT_LAYOUT, layout, LAYOUT_KEY, MAX_TAGS_LIMIT } from './layout.svelte'

describe('normalizeLayout', () => {
  it('returns defaults for junk', () => {
    expect(normalizeLayout(null)).toEqual(DEFAULT_LAYOUT)
    expect(normalizeLayout('nope')).toEqual(DEFAULT_LAYOUT)
    expect(normalizeLayout({ density: 'huge', showBody: 'yes', maxVisibleTags: 'x' })).toEqual(DEFAULT_LAYOUT)
  })
  it('keeps valid values and clamps tag counts', () => {
    const l = normalizeLayout({ density: 'cards', showBody: false, timestampStyle: 'absolute', maxVisibleTags: 99 })
    expect(l.density).toBe('cards')
    expect(l.showBody).toBe(false)
    expect(l.timestampStyle).toBe('absolute')
    expect(l.maxVisibleTags).toBe(MAX_TAGS_LIMIT)
    expect(normalizeLayout({ maxVisibleTags: -3 }).maxVisibleTags).toBe(0)
    expect(normalizeLayout({ maxVisibleTags: 2.6 }).maxVisibleTags).toBe(3)
  })
})

describe('layout store', () => {
  it('saves changes and resets', () => {
    layout.set('density', 'compact')
    expect(layout.prefs.density).toBe('compact')
    expect(JSON.parse(localStorage.getItem(LAYOUT_KEY)!).density).toBe('compact')
    expect(layout.isDefault).toBe(false)
    layout.reset()
    expect(layout.prefs).toEqual(DEFAULT_LAYOUT)
    expect(layout.isDefault).toBe(true)
  })
})
