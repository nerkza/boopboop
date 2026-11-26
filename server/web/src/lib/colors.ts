// Colour maths for custom level colours, tag pills and project accents.
// Everything here is pure so it can be unit-tested without a DOM.
import type { Level, TagStyle, LevelColor } from './api'

export type ResolvedTheme = 'light' | 'dark'

/** Card surfaces the colours sit on, per theme (mirrors --up-bg in app.css). */
export const SURFACE: Record<ResolvedTheme, string> = { light: '#FDFDFE', dark: '#161922' }
/** Ink the colours are mixed towards when they need more contrast. */
const INK: Record<ResolvedTheme, string> = { light: '#1A1B25', dark: '#F1F3F9' }

const HEX = /^#([0-9a-f]{6})$/i

export function isHex(c: string | null | undefined): c is string {
  return !!c && HEX.test(c.trim())
}

export function hexToRgb(hex: string): [number, number, number] {
  const m = HEX.exec(hex.trim())
  if (!m) return [0, 0, 0]
  const n = parseInt(m[1], 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

export function rgbToHex([r, g, b]: [number, number, number]): string {
  const h = (v: number) => Math.round(Math.min(255, Math.max(0, v))).toString(16).padStart(2, '0')
  return `#${h(r)}${h(g)}${h(b)}`.toUpperCase()
}

/** WCAG relative luminance. */
export function luminance(hex: string): number {
  const [r, g, b] = hexToRgb(hex).map((v) => {
    const s = v / 255
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** WCAG contrast ratio between two colours, 1..21. */
export function contrast(a: string, b: string): number {
  const la = luminance(a)
  const lb = luminance(b)
  const [hi, lo] = la > lb ? [la, lb] : [lb, la]
  return (hi + 0.05) / (lo + 0.05)
}

/** Linear blend: t = 0 gives a, t = 1 gives b. */
export function mix(a: string, b: string, t: number): string {
  const x = hexToRgb(a)
  const y = hexToRgb(b)
  return rgbToHex([x[0] + (y[0] - x[0]) * t, x[1] + (y[1] - x[1]) * t, x[2] + (y[2] - x[2]) * t])
}

/**
 * The ink from `dark` and `light` that gives the higher contrast on `bg`:
 * dark ink on a pale fill, light ink on a deep fill.
 */
export function inkFor(bg: string, dark = '#000000', light = '#FFFFFF'): string {
  return contrast(dark, bg) >= contrast(light, bg) ? dark : light
}

/**
 * Move `fg` towards `towards` in small steps until it reaches `min` contrast
 * against `bg`. Returns `fg` unchanged when it already passes. Without
 * `towards`, it moves towards black or white, whichever contrasts more with `bg`.
 */
export function ensureContrast(fg: string, bg: string, min = 4.5, towards?: string): string {
  if (contrast(fg, bg) >= min) return fg.toUpperCase()
  const target = towards ?? inkFor(bg)
  for (let i = 1; i <= 25; i++) {
    const c = mix(fg, target, i / 25)
    if (contrast(c, bg) >= min) return c
  }
  return target.toUpperCase()
}

/** Readable text colour for a pill tinted with `color` on the given theme. */
export function pillColors(color: string, theme: ResolvedTheme): { bg: string; fg: string; border: string } {
  const surface = SURFACE[theme]
  const bg = mix(surface, color, theme === 'dark' ? 0.2 : 0.14)
  const fg = ensureContrast(color, bg, 4.5, INK[theme])
  const border = mix(surface, color, theme === 'dark' ? 0.36 : 0.3)
  return { bg, fg, border }
}

/** Stable 32-bit FNV-1a hash, so a tag always gets the same tint. */
export function hash(s: string): number {
  let h = 0x811c9dc5
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

export function hslToHex(h: number, s: number, l: number): string {
  s /= 100
  l /= 100
  const k = (n: number) => (n + h / 30) % 12
  const a = s * Math.min(l, 1 - l)
  const f = (n: number) => l - a * Math.max(-1, Math.min(k(n) - 3, Math.min(9 - k(n), 1)))
  return rgbToHex([f(0) * 255, f(8) * 255, f(4) * 255])
}

/** A muted, deterministic tint for a tag key with no custom style. */
export function mutedTint(key: string): string {
  return hslToHex(hash(key) % 360, 32, 56)
}

/**
 * Look up the style for a tag: an exact `key=value` style first, then a
 * key-only style, else null (callers fall back to `mutedTint`).
 */
export function findTagStyle(styles: TagStyle[], key: string, value: string): TagStyle | null {
  let keyOnly: TagStyle | null = null
  for (const s of styles) {
    if (s.tag_key !== key) continue
    if (s.tag_value && s.tag_value === value) return s
    if (!s.tag_value && !keyOnly) keyOnly = s
  }
  return keyOnly
}

export function tagColor(styles: TagStyle[], key: string, value: string): { color: string; label: string; custom: boolean } {
  const s = findTagStyle(styles, key, value)
  if (s && isHex(s.color)) return { color: s.color, label: s.label, custom: true }
  return { color: mutedTint(key), label: '', custom: false }
}

/**
 * tagColor with optional overrides, for a live preview of an unsaved style.
 * A hex `color` replaces the saved colour; a defined `label` (also "")
 * replaces the saved label.
 */
export function tagPillStyle(
  styles: TagStyle[],
  key: string,
  value: string,
  override: { color?: string; label?: string } = {},
): { color: string; label: string; custom: boolean } {
  const base = tagColor(styles, key, value)
  const color = isHex(override.color) ? override.color : base.color
  const label = override.label !== undefined ? override.label : base.label
  return { color, label, custom: base.custom || isHex(override.color) }
}

/** Built-in level pairs (light theme), mirrored from app.css. */
export const DEFAULT_LEVEL_COLORS: Record<Level, LevelColor> = {
  info: { fill: '#DBDFF8', strong: '#A9ADD9' },
  success: { fill: '#DDF3EA', strong: '#5FBF9F' },
  warning: { fill: '#FCE8D0', strong: '#E0912F' },
  error: { fill: '#E8DFFA', strong: '#8A63E0' },
  critical: { fill: '#9B7BEA', strong: '#6A45C4' },
}

/**
 * CSS custom properties that apply custom level colours. app.css reads
 * `--boop-c-*` in light mode and `--boop-cd-*` in dark mode, so one custom
 * pair works on both themes: dark fills are blended into the dark surface
 * and text variants are pushed to >= 4.5:1 against each surface.
 */
export function customLevelVars(custom: Partial<Record<string, Partial<LevelColor>>> | null | undefined): Record<string, string> {
  const out: Record<string, string> = {}
  if (!custom) return out
  for (const [level, c] of Object.entries(custom)) {
    if (!(level in DEFAULT_LEVEL_COLORS) || !c) continue
    const fill = isHex(c.fill) ? c.fill : null
    const strong = isHex(c.strong) ? c.strong : null
    if (fill) {
      out[`--boop-c-${level}`] = fill.toUpperCase()
      out[`--boop-cd-${level}`] = mix(SURFACE.dark, fill, 0.24)
    }
    if (strong) {
      const lvl = level as Level
      const lightFill = fill ?? DEFAULT_LEVEL_COLORS[lvl].fill
      const darkFill = mix(SURFACE.dark, fill ?? strong, fill ? 0.24 : 0.2)
      out[`--boop-c-${level}-strong`] = strong.toUpperCase()
      // Text must read on the bare surface and on the level's own fill. On a
      // deep custom fill dark ink cannot reach 4.5:1, so the fill step moves
      // towards whichever ink (dark or white) contrasts more with that fill.
      out[`--boop-c-${level}-text`] = ensureContrast(ensureContrast(strong, SURFACE.light, 4.5, INK.light), lightFill, 4.5, inkFor(lightFill, INK.light))
      const darkStrong = ensureContrast(ensureContrast(strong, SURFACE.dark, 4.5, INK.dark), darkFill, 4.5, INK.dark)
      out[`--boop-cd-${level}-strong`] = darkStrong
      out[`--boop-cd-${level}-text`] = darkStrong
    }
  }
  return out
}

/** Every property name customLevelVars can set, so stale ones can be cleared. */
export const CUSTOM_LEVEL_VAR_NAMES: string[] = Object.keys(DEFAULT_LEVEL_COLORS).flatMap((l) => [
  `--boop-c-${l}`,
  `--boop-cd-${l}`,
  `--boop-c-${l}-strong`,
  `--boop-c-${l}-text`,
  `--boop-cd-${l}-strong`,
  `--boop-cd-${l}-text`,
])

/** Curated project accent swatches, distinct from each other on both themes. */
export const PROJECT_SWATCHES: { name: string; hex: string }[] = [
  { name: 'Periwinkle', hex: '#7C83E8' },
  { name: 'Violet', hex: '#9B6BE8' },
  { name: 'Blush', hex: '#E0699A' },
  { name: 'Coral', hex: '#E8735A' },
  { name: 'Amber', hex: '#D9952B' },
  { name: 'Lime', hex: '#7FAF3A' },
  { name: 'Mint', hex: '#3FAE8A' },
  { name: 'Teal', hex: '#2FA3B5' },
  { name: 'Sky', hex: '#4A90E2' },
  { name: 'Slate', hex: '#7C8094' },
]
