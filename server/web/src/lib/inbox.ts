// Pure inbox helpers: client-side filter matching for live events and the
// list merges the SSE stream needs. Kept DOM-free for unit tests.
import type { Event, Project } from './api'
import { ICON_COLORS, parseIcon } from './icons'
import { isHex } from './colors'

export interface InboxFilter {
  project: string
  level: string
  silenced: string
  unread: boolean
  q: string
  tags: string[]
}

/** Does `tag` ("key" or "key=value") match the event's tags? Mirrors the server. */
export function tagMatches(tags: Record<string, string> | undefined, tag: string): boolean {
  if (!tags) return false
  const i = tag.indexOf('=')
  if (i < 0) return Object.prototype.hasOwnProperty.call(tags, tag.trim())
  const k = tag.slice(0, i).trim()
  const v = tag.slice(i + 1).trim()
  return Object.prototype.hasOwnProperty.call(tags, k) && tags[k] === v
}

/** Whether a live event belongs in the list for the current filter. */
export function matchesFilter(e: Event, f: InboxFilter): boolean {
  if (f.project && e.project_id !== f.project && e.project_slug !== f.project) return false
  if (f.level && e.level !== f.level) return false
  if (f.silenced === 'true' && !e.silenced) return false
  if (f.silenced === 'false' && e.silenced) return false
  if (f.unread && e.read) return false
  for (const t of f.tags) if (!tagMatches(e.tags, t)) return false
  const q = f.q.trim().toLowerCase()
  if (q) {
    const hay = [e.title, e.body, e.source, e.fingerprint, e.type, JSON.stringify(e.data ?? {}), JSON.stringify(e.tags ?? {})].join('\n').toLowerCase()
    if (!hay.includes(q)) return false
  }
  return true
}

/**
 * Insert a newly created event at the top. In grouped mode a row with the
 * same project + group_key is replaced by the new event with its counts bumped.
 */
export function mergeCreated(list: Event[], e: Event, grouped: boolean): Event[] {
  if (list.some((x) => x.id === e.id)) return list
  if (grouped && e.group_key) {
    const unread = e.read ? 0 : 1
    const i = list.findIndex((x) => x.project_id === e.project_id && x.group_key === e.group_key)
    if (i >= 0) {
      const old = list[i]
      const count = (old.group?.count ?? 1) + 1
      const oldUnread = old.group?.unread ?? (old.read ? 0 : 1)
      const merged: Event = { ...e, group: { count, unread: oldUnread + unread, first_seen: old.group?.first_seen ?? old.created_at, last_seen: e.created_at } }
      return [merged, ...list.slice(0, i), ...list.slice(i + 1)]
    }
    return [{ ...e, group: { count: 1, unread, first_seen: e.created_at, last_seen: e.created_at } }, ...list]
  }
  return [e, ...list]
}

/**
 * Replace an updated event in place, keeping its grouping info. When a filter
 * is supplied and the updated event no longer matches (for example marked read
 * under an unread-only filter), remove it from the list.
 */
export function mergeUpdated(list: Event[], e: Event, filter?: InboxFilter): Event[] {
  let hit = false
  const out: Event[] = []
  for (const x of list) {
    if (x.id !== e.id) {
      out.push(x)
      continue
    }
    hit = true
    const next = { ...x, ...e, group: x.group }
    if (!filter || matchesFilter(next, filter)) out.push(next)
  }
  return hit ? out : list
}

/** Apply a project change (name, icon, colour, logo) to the events already shown. */
export function applyProject(list: Event[], p: Pick<Project, 'id' | 'name' | 'icon' | 'color' | 'slug'> & Partial<Pick<Project, 'logo_version'>>): Event[] {
  return list.map((x) =>
    x.project_id === p.id
      ? { ...x, project_name: p.name, project_icon: p.icon, project_color: p.color, project_slug: p.slug, project_logo_version: p.logo_version ?? x.project_logo_version }
      : x,
  )
}

/** Accent colour for a project stripe: the custom colour, else the icon colour. */
export function projectAccent(color: string | undefined, icon: string | undefined): string {
  if (isHex(color)) return color
  const parsed = parseIcon(icon ?? '')
  return parsed ? ICON_COLORS[parsed.color] : 'transparent'
}

/** Tags as a sorted [key, value] list, limited to `max` with the overflow count. */
export function visibleTags(tags: Record<string, string> | undefined, max: number): { shown: [string, string][]; hidden: number } {
  const all = Object.entries(tags ?? {}).sort(([a], [b]) => a.localeCompare(b))
  const n = Math.max(0, max)
  return { shown: all.slice(0, n), hidden: Math.max(0, all.length - n) }
}

/**
 * Whether a live `event.updated` frame can change grouped list membership
 * (for example marking the head of a multi-unread group read in an unread-only
 * grouped view, where an older unread occurrence should become the new head).
 */
export function shouldReloadOnUpdate(grouped: boolean, filter: InboxFilter): boolean {
  return grouped && (filter.unread || filter.silenced !== '')
}

/** Toggle a tag in the active tag filter list. */
export function toggleTag(tags: string[], tag: string): string[] {
  return tags.includes(tag) ? tags.filter((t) => t !== tag) : [...tags, tag]
}
