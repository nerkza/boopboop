// Theme preference (light / dark / system), stored per browser in
// localStorage `boop.theme` and applied as data-theme on <html>.
// index.html has a matching inline script so the first paint is already right.
import type { ResolvedTheme } from './colors'

export type ThemePref = 'system' | 'light' | 'dark'
export const THEME_KEY = 'boop.theme'
export const THEME_PREFS: ThemePref[] = ['system', 'light', 'dark']
export const THEME_LABEL: Record<ThemePref, string> = { system: 'System', light: 'Light', dark: 'Dark' }

export function parseThemePref(v: unknown): ThemePref {
  return v === 'light' || v === 'dark' || v === 'system' ? v : 'system'
}

export function resolveTheme(pref: ThemePref, systemDark: boolean): ResolvedTheme {
  if (pref === 'system') return systemDark ? 'dark' : 'light'
  return pref
}

/** The order the quick toggle in the nav bar cycles through. */
export function nextThemePref(pref: ThemePref): ThemePref {
  return THEME_PREFS[(THEME_PREFS.indexOf(pref) + 1) % THEME_PREFS.length]
}

function readPref(): ThemePref {
  try {
    return parseThemePref(localStorage.getItem(THEME_KEY))
  } catch {
    return 'system'
  }
}

const media = typeof matchMedia !== 'undefined' ? matchMedia('(prefers-color-scheme: dark)') : null
const state = $state({ pref: readPref(), systemDark: media?.matches ?? false })

function apply() {
  if (typeof document === 'undefined') return
  document.documentElement.dataset.theme = resolveTheme(state.pref, state.systemDark)
}

media?.addEventListener?.('change', (e) => {
  state.systemDark = e.matches
  apply()
})

if (typeof window !== 'undefined') {
  // Another tab changed the theme.
  window.addEventListener('storage', (e) => {
    if (e.key === THEME_KEY) {
      state.pref = parseThemePref(e.newValue)
      apply()
    }
  })
}
apply()

export const theme = {
  get pref(): ThemePref {
    return state.pref
  },
  get resolved(): ResolvedTheme {
    return resolveTheme(state.pref, state.systemDark)
  },
  set(pref: ThemePref) {
    state.pref = parseThemePref(pref)
    try {
      localStorage.setItem(THEME_KEY, state.pref)
    } catch {
      /* private mode */
    }
    apply()
  },
  cycle() {
    this.set(nextThemePref(state.pref))
  },
}
