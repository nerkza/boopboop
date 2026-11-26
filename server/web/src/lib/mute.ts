// Silence / mute helpers: labels, duration presets and expiry text.
import type { Event, MatchMode, SilenceField, SilenceInput, SuppressedReason } from './api'
import { duration, fullDate, parseTime } from './format'

export const FIELD_LABEL: Record<SilenceField, string> = {
  fingerprint: 'Fingerprint',
  title: 'Title',
  source: 'Source',
  type: 'Event type',
  level: 'Level',
  tag: 'Tag',
  all: 'All events',
}

export const SUPPRESSED_LABEL: Record<SuppressedReason, string> = {
  silence: 'Silenced',
  quiet_hours: 'Quiet hours',
  cooldown: 'Cooldown',
  project_disabled: 'Push off',
  below_min_level: 'Below min level',
}

export const SUPPRESSED_HINT: Record<SuppressedReason, string> = {
  silence: 'A silence rule matched, so this event was not pushed.',
  quiet_hours: 'Arrived during quiet hours, so it was not pushed.',
  cooldown: 'The same fingerprint pushed recently, so this one was held back.',
  project_disabled: 'Push notifications are off for this project.',
  below_min_level: "Below the project's minimum push level.",
}

/** The reason an event did not push, falling back to the v1 `silenced` flag. */
export function suppressedReason(e: Pick<Event, 'suppressed_reason' | 'silenced'>): SuppressedReason | null {
  if (e.suppressed_reason) return e.suppressed_reason
  return e.silenced ? 'silence' : null
}

/** Duration presets for quick mute. `seconds: 0` means forever. */
export const DURATION_PRESETS: { id: string; label: string; seconds: number }[] = [
  { id: '15m', label: '15 min', seconds: 15 * 60 },
  { id: '1h', label: '1 hour', seconds: 3600 },
  { id: '8h', label: '8 hours', seconds: 8 * 3600 },
  { id: '24h', label: '24 hours', seconds: 86400 },
  { id: '7d', label: '7 days', seconds: 7 * 86400 },
  { id: 'forever', label: 'Forever', seconds: 0 },
]

/** "Never expires", "Expires in 2h 14m", "Expired 3h 2m ago". */
export function expiryLabel(expiresAt: string | null | undefined, now: Date = new Date()): string {
  const d = parseTime(expiresAt)
  if (!d) return 'Never expires'
  const diff = Math.round((d.getTime() - now.getTime()) / 1000)
  if (diff <= 0) return `Expired ${duration(-diff)} ago`
  return `Expires in ${duration(diff)}`
}

/** Expiry plus the absolute time, for a tooltip. */
export function expiryTitle(expiresAt: string | null | undefined): string {
  return expiresAt ? fullDate(expiresAt) : 'No expiry'
}

/** One thing a quick mute can match, derived from an event. */
export interface MuteTarget {
  id: string
  field: SilenceField
  value: string
  label: string
  detail: string
  /** Title can be exact or contains; the rest are exact only. */
  modes: MatchMode[]
}

export function muteTargets(e: Event): MuteTarget[] {
  const out: MuteTarget[] = []
  if (e.fingerprint) out.push({ id: 'fingerprint', field: 'fingerprint', value: e.fingerprint, label: 'This fingerprint', detail: e.fingerprint, modes: ['exact'] })
  out.push({ id: 'title', field: 'title', value: e.title, label: 'This title', detail: e.title, modes: ['exact', 'contains'] })
  if (e.source) out.push({ id: 'source', field: 'source', value: e.source, label: 'This source', detail: e.source, modes: ['exact'] })
  if (e.type) out.push({ id: 'type', field: 'type', value: e.type, label: 'This event type', detail: e.type, modes: ['exact'] })
  out.push({ id: 'level', field: 'level', value: e.level, label: 'This level', detail: e.level, modes: ['exact'] })
  for (const [k, v] of Object.entries(e.tags ?? {})) {
    out.push({ id: `tag:${k}`, field: 'tag', value: `${k}=${v}`, label: 'A tag on this event', detail: `${k}=${v}`, modes: ['exact'] })
  }
  out.push({ id: 'all', field: 'all', value: '*', label: 'All events in this project', detail: e.project_name, modes: ['exact'] })
  return out
}

/**
 * Build the POST /api/v1/silences body. `seconds` > 0 is a timed mute,
 * 0 is forever, and `customUntil` (a datetime-local string) wins when set.
 */
export function buildSilenceInput(opts: {
  target: MuteTarget
  mode: MatchMode
  projectId?: string
  seconds: number
  customUntil?: string
  note?: string
}): SilenceInput {
  const { target, mode, projectId, seconds, customUntil, note } = opts
  const input: SilenceInput = { field: target.field, value: target.value }
  // "All events" only makes sense scoped to a project.
  if (projectId) input.project_id = projectId
  if (target.modes.includes(mode) && mode !== 'exact') input.match_mode = mode
  if (customUntil) {
    const d = new Date(customUntil)
    if (!isNaN(d.getTime())) input.expires_at = d.toISOString()
  } else if (seconds > 0) input.duration_seconds = seconds
  const n = note?.trim()
  if (n) input.note = n
  return input
}

/** Cooldown choices for a project; 0 = use the global default, -1 = off for this project. */
export const PROJECT_COOLDOWNS: { value: number; label: string }[] = [
  { value: 0, label: 'Use global default' },
  { value: -1, label: 'Off' },
  { value: 60, label: '1 min' },
  { value: 300, label: '5 min' },
  { value: 900, label: '15 min' },
  { value: 1800, label: '30 min' },
  { value: 3600, label: '1 hour' },
]

/** Global default cooldown choices; 0 = off. */
export const GLOBAL_COOLDOWNS: { value: number; label: string }[] = [
  { value: 0, label: 'Off' },
  ...PROJECT_COOLDOWNS.filter((c) => c.value > 0),
]

/** "Off", "5 min", "90s", "2h 30m". Zero and -1 both read "Off". */
export function cooldownLabel(seconds: number): string {
  if (seconds <= 0) return 'Off'
  const preset = PROJECT_COOLDOWNS.find((c) => c.value === seconds && c.value > 0)
  return preset ? preset.label : duration(seconds)
}

/** Project list metadata: " · cooldown off", " · cooldown 5 min", or "" when the project inherits the default. */
export function projectCooldownMeta(seconds: number): string {
  if (seconds === -1) return ' · cooldown off'
  if (seconds > 0) return ` · cooldown ${cooldownLabel(seconds)}`
  return ''
}
