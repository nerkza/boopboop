// Google Play Console helpers: labels, collector chips and form validation.
import { PLAY_MAX_POLL_MINUTES, PLAY_MIN_POLL_MINUTES, type PlayApp, type PlayAppInput, type PlayRTDNAuthMode } from './api'

export const RTDN_MODE_LABEL: Record<PlayRTDNAuthMode, string> = {
  oidc: 'OIDC',
  token: 'Header token',
  unconfigured: 'Unconfigured',
}

export type Collector = 'rtdn' | 'reviews' | 'reports' | 'tracks'

export const COLLECTOR_LABEL: Record<Collector, string> = {
  rtdn: 'RTDN',
  reviews: 'Reviews',
  reports: 'Daily reports',
  tracks: 'Release tracks',
}

/** The collectors that are on, in display order. */
export function enabledCollectors(a: Pick<PlayApp, 'rtdn_enabled' | 'reviews_enabled' | 'reports_enabled' | 'tracks_enabled'>): Collector[] {
  const out: Collector[] = []
  if (a.rtdn_enabled) out.push('rtdn')
  if (a.reviews_enabled) out.push('reviews')
  if (a.reports_enabled) out.push('reports')
  if (a.tracks_enabled) out.push('tracks')
  return out
}

/** Mirrors the server's Android application id rule. */
const PACKAGE_RE = /^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$/
export function validPackageName(s: string): boolean {
  const v = s.trim()
  return v.length <= 255 && PACKAGE_RE.test(v)
}

/** Mirrors the server's bucket rule; accepts a gs:// prefix and a trailing slash. */
export function normalizeBucket(s: string): string {
  return s.trim().replace(/^gs:\/\//, '').replace(/\/$/, '')
}
const BUCKET_RE = /^[a-z0-9][a-z0-9._-]{1,220}[a-z0-9]$/
export function validBucket(s: string): boolean {
  const b = normalizeBucket(s)
  return b === '' || (BUCKET_RE.test(b) && !b.includes('..'))
}

export function validPollInterval(n: number): boolean {
  return Number.isInteger(n) && n >= PLAY_MIN_POLL_MINUTES && n <= PLAY_MAX_POLL_MINUTES
}

/** Form state for the add and edit panels. */
export interface PlayForm {
  project_id: string
  package_name: string
  app_name: string
  enabled: boolean
  rtdn_enabled: boolean
  reviews_enabled: boolean
  reports_enabled: boolean
  tracks_enabled: boolean
  gcs_bucket: string
  poll_interval_minutes: number
}

/** Defaults match the server: everything on except release tracks. */
export function emptyPlayForm(projectId = ''): PlayForm {
  return {
    project_id: projectId,
    package_name: '',
    app_name: '',
    enabled: true,
    rtdn_enabled: true,
    reviews_enabled: true,
    reports_enabled: true,
    tracks_enabled: false,
    gcs_bucket: '',
    poll_interval_minutes: 15,
  }
}

export function formFromApp(a: PlayApp): PlayForm {
  return {
    project_id: a.project_id,
    package_name: a.package_name,
    app_name: a.app_name,
    enabled: a.enabled,
    rtdn_enabled: a.rtdn_enabled,
    reviews_enabled: a.reviews_enabled,
    reports_enabled: a.reports_enabled,
    tracks_enabled: a.tracks_enabled,
    gcs_bucket: a.gcs_bucket,
    poll_interval_minutes: a.poll_interval_minutes,
  }
}

/** The first problem with the form, or "" when it can be sent. */
export function playFormError(f: PlayForm): string {
  if (!f.project_id) return 'Choose the BoopBoop project that receives the events.'
  if (!validPackageName(f.package_name)) return 'Enter an Android package name such as com.example.app.'
  if (f.app_name.trim().length > 100) return 'The app name must be 100 characters or fewer.'
  if (!validBucket(f.gcs_bucket)) return 'Enter a Cloud Storage bucket name, or leave it empty to use the server default.'
  if (!validPollInterval(f.poll_interval_minutes)) return `The poll interval must be a whole number from ${PLAY_MIN_POLL_MINUTES} to ${PLAY_MAX_POLL_MINUTES} minutes.`
  return ''
}

/** The request body for a form: trimmed strings, a bare bucket name. */
export function playInput(f: PlayForm): PlayAppInput & { project_id: string; package_name: string } {
  return {
    project_id: f.project_id,
    package_name: f.package_name.trim(),
    app_name: f.app_name.trim(),
    enabled: f.enabled,
    rtdn_enabled: f.rtdn_enabled,
    reviews_enabled: f.reviews_enabled,
    reports_enabled: f.reports_enabled,
    tracks_enabled: f.tracks_enabled,
    gcs_bucket: normalizeBucket(f.gcs_bucket),
    poll_interval_minutes: f.poll_interval_minutes,
  }
}

/** The result line under Poll now. */
export function pollSummary(emitted: number): string {
  if (emitted === 0) return 'Poll finished. No new events.'
  return `Poll finished. ${emitted} new event${emitted === 1 ? '' : 's'}.`
}
