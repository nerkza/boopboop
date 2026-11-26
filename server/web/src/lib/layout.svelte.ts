// Inbox layout and presentation preferences, stored per browser in
// localStorage `boop.layout`.

export type Density = 'compact' | 'comfortable' | 'cards'
export type TimestampStyle = 'relative' | 'absolute'

export interface LayoutPrefs {
  density: Density
  showBody: boolean
  showTags: boolean
  showSource: boolean
  showProjectStripe: boolean
  timestampStyle: TimestampStyle
  maxVisibleTags: number
}

export const LAYOUT_KEY = 'boop.layout'
export const MAX_TAGS_LIMIT = 10

export const DEFAULT_LAYOUT: LayoutPrefs = {
  density: 'comfortable',
  showBody: true,
  showTags: true,
  showSource: true,
  showProjectStripe: true,
  timestampStyle: 'relative',
  maxVisibleTags: 3,
}

/** Coerce anything (stored JSON, partial objects) into valid layout prefs. */
export function normalizeLayout(raw: unknown): LayoutPrefs {
  const r = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
  const bool = (k: keyof LayoutPrefs) => (typeof r[k] === 'boolean' ? (r[k] as boolean) : (DEFAULT_LAYOUT[k] as boolean))
  const n = Number(r.maxVisibleTags)
  return {
    density: r.density === 'compact' || r.density === 'cards' || r.density === 'comfortable' ? r.density : DEFAULT_LAYOUT.density,
    showBody: bool('showBody'),
    showTags: bool('showTags'),
    showSource: bool('showSource'),
    showProjectStripe: bool('showProjectStripe'),
    timestampStyle: r.timestampStyle === 'absolute' ? 'absolute' : 'relative',
    maxVisibleTags: Number.isFinite(n) && r.maxVisibleTags !== null && r.maxVisibleTags !== '' ? Math.min(MAX_TAGS_LIMIT, Math.max(0, Math.round(n))) : DEFAULT_LAYOUT.maxVisibleTags,
  }
}

function read(): LayoutPrefs {
  try {
    const v = localStorage.getItem(LAYOUT_KEY)
    return normalizeLayout(v ? JSON.parse(v) : null)
  } catch {
    return { ...DEFAULT_LAYOUT }
  }
}

const state = $state<LayoutPrefs>(read())

function save() {
  try {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify(state))
  } catch {
    /* private mode */
  }
}

export const layout = {
  get prefs(): LayoutPrefs {
    return state
  },
  set<K extends keyof LayoutPrefs>(key: K, value: LayoutPrefs[K]) {
    Object.assign(state, normalizeLayout({ ...state, [key]: value }))
    save()
  },
  reset() {
    Object.assign(state, DEFAULT_LAYOUT)
    save()
  },
  get isDefault(): boolean {
    return (Object.keys(DEFAULT_LAYOUT) as (keyof LayoutPrefs)[]).every((k) => state[k] === DEFAULT_LAYOUT[k])
  },
}
