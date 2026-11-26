import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import {
  contrast, ensureContrast, mix, findTagStyle, tagColor, tagPillStyle, inkFor, mutedTint, pillColors, customLevelVars,
  CUSTOM_LEVEL_VAR_NAMES, PROJECT_SWATCHES, SURFACE, isHex, DEFAULT_LEVEL_COLORS,
} from './colors'
import type { TagStyle } from './api'

const style = (id: string, tag_key: string, tag_value: string, color: string, label = ''): TagStyle => ({ id, tag_key, tag_value, color, label, created_at: '', updated_at: '' })

describe('contrast maths', () => {
  it('matches the WCAG reference values', () => {
    expect(contrast('#000000', '#FFFFFF')).toBeCloseTo(21, 5)
    expect(contrast('#FFFFFF', '#FFFFFF')).toBeCloseTo(1, 5)
    expect(contrast('#767676', '#FFFFFF')).toBeGreaterThanOrEqual(4.5)
  })
  it('mixes linearly', () => {
    expect(mix('#000000', '#FFFFFF', 0)).toBe('#000000')
    expect(mix('#000000', '#FFFFFF', 1)).toBe('#FFFFFF')
    expect(mix('#000000', '#FFFFFF', 0.5)).toBe('#808080')
  })
  it('ensureContrast only changes colours that fail', () => {
    expect(ensureContrast('#1A1B25', '#FDFDFE')).toBe('#1A1B25')
    const fixed = ensureContrast('#A9ADD9', '#FDFDFE', 4.5)
    expect(contrast(fixed, '#FDFDFE')).toBeGreaterThanOrEqual(4.5)
    const dark = ensureContrast('#3A2A80', SURFACE.dark, 4.5)
    expect(contrast(dark, SURFACE.dark)).toBeGreaterThanOrEqual(4.5)
  })
  it('validates hex', () => {
    expect(isHex('#a1b2c3')).toBe(true)
    expect(isHex('a1b2c3')).toBe(false)
    expect(isHex('#abc')).toBe(false)
    expect(isHex(undefined)).toBe(false)
  })
})

describe('tag styles', () => {
  const styles = [style('1', 'env', '', '#4a90e2', 'Env'), style('2', 'env', 'prod', '#e8735a', 'Production'), style('3', 'team', 'core', '#3fae8a')]
  it('prefers an exact key=value style', () => {
    expect(findTagStyle(styles, 'env', 'prod')?.id).toBe('2')
  })
  it('falls back to the key-only style', () => {
    expect(findTagStyle(styles, 'env', 'staging')?.id).toBe('1')
  })
  it('returns null when nothing matches', () => {
    expect(findTagStyle(styles, 'team', 'web')).toBeNull()
    expect(findTagStyle(styles, 'region', 'eu')).toBeNull()
  })
  it('gives unstyled tags a stable muted tint', () => {
    const a = tagColor(styles, 'region', 'eu')
    expect(a.custom).toBe(false)
    expect(a.color).toBe(mutedTint('region'))
    expect(tagColor([], 'region', 'us').color).toBe(a.color)
    expect(tagColor(styles, 'env', 'prod')).toEqual({ color: '#e8735a', label: 'Production', custom: true })
  })
  it('tagPillStyle applies preview overrides', () => {
    expect(tagPillStyle(styles, 'env', 'prod')).toEqual(tagColor(styles, 'env', 'prod'))
    expect(tagPillStyle(styles, 'env', 'prod', { color: '#123456', label: 'Live' })).toEqual({ color: '#123456', label: 'Live', custom: true })
    expect(tagPillStyle(styles, 'env', 'prod', { label: '' }).label).toBe('')
    expect(tagPillStyle(styles, 'env', 'prod', { color: 'nope' }).color).toBe('#e8735a')
    expect(tagPillStyle([], 'region', 'eu', { color: '#4a90e2' }).custom).toBe(true)
  })
  it('keeps pill text at AA on both themes for swatches and tints', () => {
    const colors = [...PROJECT_SWATCHES.map((s) => s.hex), mutedTint('env'), mutedTint('region'), '#FFFF00', '#000000', '#00FF00']
    for (const theme of ['light', 'dark'] as const) {
      for (const c of colors) {
        const p = pillColors(c, theme)
        expect(contrast(p.fg, p.bg), `${c} on ${theme}`).toBeGreaterThanOrEqual(4.5)
      }
    }
  })
})

describe('customLevelVars', () => {
  it('ignores bad input', () => {
    expect(customLevelVars(null)).toEqual({})
    expect(customLevelVars({ fatal: { fill: '#ffffff', strong: '#000000' } })).toEqual({})
    expect(customLevelVars({ info: { fill: 'red', strong: '' } })).toEqual({})
  })
  it('sets light and dark variables with readable text', () => {
    const v = customLevelVars({ warning: { fill: '#fff3b0', strong: '#f5d000' } })
    expect(v['--boop-c-warning']).toBe('#FFF3B0')
    expect(v['--boop-c-warning-strong']).toBe('#F5D000')
    expect(contrast(v['--boop-c-warning-text'], SURFACE.light)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(v['--boop-c-warning-text'], '#FFF3B0')).toBeGreaterThanOrEqual(4.5)
    expect(contrast(v['--boop-cd-warning-text'], SURFACE.dark)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(v['--boop-cd-warning-text'], v['--boop-cd-warning'])).toBeGreaterThanOrEqual(4.5)
    for (const k of Object.keys(v)) expect(CUSTOM_LEVEL_VAR_NAMES).toContain(k)
  })
  it('a deep custom fill in light mode gets light ink, not dark ink', () => {
    const v = customLevelVars({ critical: { fill: '#2a1a5e', strong: '#6a45c4' } })
    expect(contrast(v['--boop-c-critical-text'], '#2A1A5E')).toBeGreaterThanOrEqual(4.5)
  })
  it('a pale custom fill keeps dark ink', () => {
    const v = customLevelVars({ info: { fill: '#eef0ff', strong: '#a9add9' } })
    const text = v['--boop-c-info-text']
    expect(contrast(text, '#EEF0FF')).toBeGreaterThanOrEqual(4.5)
    expect(contrast(text, SURFACE.light)).toBeGreaterThanOrEqual(4.5)
  })
  it('picks the ink with more contrast', () => {
    expect(inkFor('#FFFFFF')).toBe('#000000')
    expect(inkFor('#101020')).toBe('#FFFFFF')
    expect(ensureContrast('#2A1A5E', '#2A1A5E')).not.toBe('#000000')
  })
  it('keeps the built-in fill when only strong is set', () => {
    const v = customLevelVars({ info: { fill: '', strong: '#123456' } })
    expect(v['--boop-c-info']).toBeUndefined()
    expect(contrast(v['--boop-c-info-text'], DEFAULT_LEVEL_COLORS.info.fill)).toBeGreaterThanOrEqual(4.5)
  })
})

// Parse the token blocks out of app.css and check the shipped colours.
function tokens(block: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const m of block.matchAll(/(--[\w-]+):\s*([^;]+);/g)) {
    const v = m[2].trim()
    const fallback = /var\([^,]+,\s*(#[0-9a-fA-F]{6})\)/.exec(v)
    out[m[1]] = fallback ? fallback[1] : v
  }
  return out
}
const css = readFileSync(resolve(__dirname, '../app.css'), 'utf8')
const light = tokens(css.slice(css.indexOf(':root {'), css.indexOf(':root[data-theme="dark"]')))
const dark = tokens(css.slice(css.indexOf(':root[data-theme="dark"] {'), css.indexOf('@media (prefers-color-scheme: dark)')))

describe('theme tokens', () => {
  const levels = ['info', 'success', 'warning', 'error', 'critical'] as const
  it('dark text tokens reach AA on the card, hover and canvas surfaces', () => {
    for (const t of ['--up-text', '--up-text-secondary', '--up-text-muted', '--up-accent', '--up-accent-hover']) {
      for (const bg of ['--up-bg', '--up-bg-hover', '--up-canvas']) {
        expect(contrast(dark[t], dark[bg]), `${t} on ${bg}`).toBeGreaterThanOrEqual(4.5)
      }
    }
  })
  it('level text reaches AA on the surface and on its own fill in both themes', () => {
    for (const [name, t] of [['light', light], ['dark', dark]] as const) {
      for (const l of levels) {
        expect(contrast(t[`--boop-${l}-text`], t['--up-bg']), `${name} ${l} on surface`).toBeGreaterThanOrEqual(4.5)
        if (l !== 'critical') expect(contrast(t[`--boop-${l}-text`], t[`--boop-${l}`]), `${name} ${l} on fill`).toBeGreaterThanOrEqual(4.5)
      }
    }
  })
  it('the media-query fallback matches the data-theme block', () => {
    const media = tokens(css.slice(css.indexOf('@media (prefers-color-scheme: dark)'), css.indexOf('*, *::before')))
    expect(media).toEqual(dark)
  })
})
