import { describe, it, expect } from 'vitest'
import { parseThemePref, resolveTheme, nextThemePref, theme, THEME_KEY } from './theme.svelte'

describe('theme helpers', () => {
  it('parses stored values', () => {
    expect(parseThemePref('dark')).toBe('dark')
    expect(parseThemePref('light')).toBe('light')
    expect(parseThemePref('system')).toBe('system')
    expect(parseThemePref('neon')).toBe('system')
    expect(parseThemePref(null)).toBe('system')
  })
  it('resolves system against the OS setting', () => {
    expect(resolveTheme('system', true)).toBe('dark')
    expect(resolveTheme('system', false)).toBe('light')
    expect(resolveTheme('light', true)).toBe('light')
    expect(resolveTheme('dark', false)).toBe('dark')
  })
  it('cycles system → light → dark → system', () => {
    expect(nextThemePref('system')).toBe('light')
    expect(nextThemePref('light')).toBe('dark')
    expect(nextThemePref('dark')).toBe('system')
  })
  it('persists and applies data-theme', () => {
    theme.set('dark')
    expect(localStorage.getItem(THEME_KEY)).toBe('dark')
    expect(document.documentElement.dataset.theme).toBe('dark')
    theme.set('light')
    expect(document.documentElement.dataset.theme).toBe('light')
    theme.cycle()
    expect(theme.pref).toBe('dark')
  })
})
