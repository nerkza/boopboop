// Server-synced preferences and tag styles shared by every page. Custom level
// colours are applied as CSS variables on <html> so LevelBadge, the inbox and
// the event page pick them up immediately.
import { api, type Preferences, type TagStyle } from './api'
import { customLevelVars, CUSTOM_LEVEL_VAR_NAMES } from './colors'

const state = $state({ prefs: null as Preferences | null, tagStyles: [] as TagStyle[] })

export function applyLevelColors(custom: Preferences['custom_level_colors'] | null | undefined) {
  if (typeof document === 'undefined') return
  const root = document.documentElement.style
  for (const n of CUSTOM_LEVEL_VAR_NAMES) root.removeProperty(n)
  for (const [k, v] of Object.entries(customLevelVars(custom))) root.setProperty(k, v)
}

export const prefs = {
  get value(): Preferences | null {
    return state.prefs
  },
  get tagStyles(): TagStyle[] {
    return state.tagStyles
  },
  set(p: Preferences) {
    state.prefs = p
    applyLevelColors(p.custom_level_colors)
  },
  setTagStyles(list: TagStyle[]) {
    state.tagStyles = list
  },
  async load() {
    const [p, t] = await Promise.all([api.preferences().catch(() => null), api.tagStyles().catch(() => null)])
    if (p) this.set(p)
    if (t) state.tagStyles = t.tag_styles
  },
  async reloadTagStyles() {
    const t = await api.tagStyles().catch(() => null)
    if (t) state.tagStyles = t.tag_styles
  },
}
