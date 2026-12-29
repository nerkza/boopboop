// Thin typed client for the Boop API.

export type Level = 'info' | 'success' | 'warning' | 'error' | 'critical'
export const LEVELS: Level[] = ['info', 'success', 'warning', 'error', 'critical']

export type PushSound = 'default' | 'none' | 'bell' | 'chime' | 'ping' | 'urgent'
export const PUSH_SOUNDS: PushSound[] = ['default', 'none', 'bell', 'chime', 'ping', 'urgent']
export type InterruptionLevel = 'auto' | 'passive' | 'active' | 'time-sensitive'
export const INTERRUPTION_LEVELS: InterruptionLevel[] = ['auto', 'passive', 'active', 'time-sensitive']
export const MAX_COOLDOWN_SECONDS = 86400

export interface Project {
  id: string
  name: string
  slug: string
  icon: string
  notify: boolean
  min_level: Level
  /** "" or #rrggbb */
  color: string
  tags: string[]
  push_sound: PushSound
  interruption_level: InterruptionLevel
  /** 0 = use the global default cooldown, -1 = off for this project, > 0 = own window in seconds. */
  cooldown_seconds: number
  created_at: string
  updated_at: string
  /** Version of the uploaded logo, "" when none. */
  logo_version: string
}

/** Server limits for PUT /api/v1/projects/{id}/logo. */
export const LOGO_MAX_BYTES = 512 * 1024
export const LOGO_MAX_PIXELS = 1024
export const LOGO_TYPES = ['image/png', 'image/jpeg']

/** URL of a project logo; the version makes it cacheable for good. */
export function logoURL(projectId: string, version: string): string {
  return `/api/v1/projects/${encodeURIComponent(projectId)}/logo?v=${encodeURIComponent(version)}`
}

export type ProjectPatch = Partial<Pick<Project, 'name' | 'icon' | 'notify' | 'min_level' | 'color' | 'tags' | 'push_sound' | 'interruption_level' | 'cooldown_seconds'>>

export interface ProjectCreated extends Project {
  api_key: string
}

/** A button on the notification and in the event detail that opens a URL. */
export interface EventAction {
  label: string
  url: string
}

/** Present on every grouped row: this row stands for `count` occurrences of its group_key. */
export interface GroupInfo {
  count: number
  first_seen: string
  last_seen: string
  /** Unread occurrences in the group. */
  unread: number
}

export type SuppressedReason = 'silence' | 'quiet_hours' | 'cooldown' | 'project_disabled' | 'below_min_level'

export interface Event {
  id: string
  external_id?: string
  project_id: string
  project_name: string
  project_slug: string
  project_icon: string
  /** "" or #rrggbb */
  project_color?: string
  /** Version of the project's logo, "" when none. */
  project_logo_version?: string
  source: string
  type: string
  level: Level
  title: string
  body: string
  fingerprint: string
  /** What grouped listings collapse on: group_key, else fingerprint, else source|type|title. */
  group_key: string
  data: Record<string, unknown>
  occurred_at: string
  created_at: string
  silenced: boolean
  silence_id?: string
  suppressed_reason?: SuppressedReason
  read: boolean
  read_at?: string
  tags?: Record<string, string>
  actions?: EventAction[]
  group?: GroupInfo
}

export type SilenceField = 'fingerprint' | 'title' | 'source' | 'type' | 'level' | 'tag' | 'all'
export const SILENCE_FIELDS: SilenceField[] = ['fingerprint', 'title', 'source', 'type', 'level', 'tag', 'all']
export type MatchMode = 'exact' | 'contains'

export interface Silence {
  id: string
  project_id?: string
  project_name?: string
  field: SilenceField
  value: string
  match_mode: MatchMode
  note: string
  expires_at?: string
  active: boolean
  created_at: string
}

export interface SilenceInput {
  field: SilenceField
  value: string
  project_id?: string
  match_mode?: MatchMode
  note?: string
  expires_at?: string
  duration_seconds?: number
}

export interface EventPage {
  events: Event[]
  next_cursor?: string
  unread_count: number
}

export interface EventQuery {
  project?: string
  level?: string
  source?: string
  fingerprint?: string
  group_key?: string
  before?: string
  limit?: number
  silenced?: string
  grouped?: boolean
  q?: string
  type?: string
  /** Each entry is `key` or `key=value`; all must match. */
  tag?: string[]
  /** 'true' = unread only, 'false' = read only, '' = both. */
  unread?: string
}

/** Query string for GET /api/v1/events ("" when no filters). Empty values are dropped. */
export function buildEventsQuery(params: EventQuery): string {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '' || v === false) continue
    if (Array.isArray(v)) {
      for (const item of v) if (String(item).trim()) q.append(k, String(item).trim())
    } else if (k === 'q') {
      const t = String(v).trim()
      if (t) q.set(k, t)
    } else q.set(k, String(v))
  }
  const qs = q.toString()
  return qs ? '?' + qs : ''
}

export interface ReadState {
  event: Event
  unread_count: number
}

export interface ReadAllFilter {
  project_id?: string
  level?: string
  /** Mark one group read; needs project_id. */
  group_key?: string
  before?: string
}

export interface QuietHours {
  enabled: boolean
  /** HH:MM, 24-hour */
  start: string
  end: string
  /** IANA name */
  timezone: string
  /** '' = nothing bypasses */
  bypass_level: Level | ''
}

export interface LevelPush {
  sound: PushSound
  interruption_level: InterruptionLevel
}

export interface LevelColor {
  fill: string
  strong: string
}

export interface Preferences {
  quiet_hours: QuietHours
  default_cooldown_seconds: number
  level_push_config: Record<Level, LevelPush>
  custom_level_colors: Partial<Record<Level, LevelColor>>
}

export type PreferencesPatch = Partial<Preferences>

export interface TagCount {
  key: string
  value: string
  count: number
}

export interface TagStyle {
  id: string
  tag_key: string
  /** "" = applies to every value of tag_key */
  tag_value: string
  color: string
  label: string
  created_at: string
  updated_at: string
}

export interface TagStyleInput {
  tag_key: string
  tag_value?: string
  color: string
  label?: string
}

export interface Device {
  id: string
  name: string
  push_registered: boolean
  platform: string
  app_bundle_id: string
  last_seen_at: string | null
  created_at: string
  updated_at: string
}

export interface Delivery {
  id: string
  event_id: string
  device_id: string
  device_name: string
  status: 'sent' | 'failed' | 'skipped'
  apns_id?: string
  error?: string
  attempted_at: string
}

export interface PairingToken {
  id: string
  token?: string
  expires_at: string
  created_at: string
  qr?: { version: number; server: string; token: string }
}

export interface Status {
  version: string
  server: string
  database: string
  database_path: string
  base_url: string
  uptime_seconds: number
  apns: {
    configured: boolean
    error?: string
    missing?: string[]
    team_id?: string
    key_id?: string
    bundle_id?: string
    environment: string
  }
  devices: number
  pushable_devices: number
  projects: number
  events: number
  last_push: Delivery | null
  retention_days: number
  setup_completed: boolean
  admin_auth: boolean
}

export interface AuthState {
  auth_required: boolean
  authenticated: boolean
}

/** /api/v1/settings: admin settings with the user preferences flattened in. */
export interface Settings extends Preferences {
  retention_days: number
  redact_keys: string[]
  default_redact_keys: string[]
  setup_completed: boolean
  mcp_enabled: boolean
  mcp_token_set: boolean
}

export type PlayRTDNAuthMode = 'oidc' | 'token' | 'unconfigured'

/** GET /api/v1/integrations/play/status. Never contains a credential. */
export interface PlayStatus {
  service_account_configured: boolean
  service_account_email?: string
  service_account_error?: string
  rtdn_auth_mode: PlayRTDNAuthMode
  /** The X-Boop-Play-Token header fallback is set (it may also be set next to OIDC). */
  rtdn_token_fallback: boolean
  rtdn_audience?: string
  rtdn_service_account?: string
  webhook_url: string
  default_gcs_bucket: string
  apps_count: number
  enabled_apps_count: number
}

/** An Android app whose Play Console activity is routed into a project. */
export interface PlayApp {
  id: string
  project_id: string
  package_name: string
  app_name: string
  enabled: boolean
  rtdn_enabled: boolean
  reviews_enabled: boolean
  tracks_enabled: boolean
  reports_enabled: boolean
  /** "" = the server's default bucket. */
  gcs_bucket: string
  poll_interval_minutes: number
  /** YYYY-MM-DD of the last daily report sent, or "". */
  last_report_date: string
  last_polled_at?: string
  last_error: string
  reviews_baselined: boolean
  reviews_tracked: number
  tracks_baselined: boolean
  created_at: string
  updated_at: string
}

/** Writable fields; omitted fields keep their value on update. */
export type PlayAppInput = Partial<Pick<PlayApp, 'project_id' | 'package_name' | 'app_name' | 'enabled' | 'rtdn_enabled' | 'reviews_enabled' | 'tracks_enabled' | 'reports_enabled' | 'gcs_bucket' | 'poll_interval_minutes'>>

export interface PlayPollResult {
  app: PlayApp
  emitted_events: number
  warnings: string[]
}

export const PLAY_MIN_POLL_MINUTES = 5
export const PLAY_MAX_POLL_MINUTES = 1440

export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) {
    super(message)
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const raw = body instanceof Blob
  const res = await fetch(path, {
    method,
    headers: raw ? { 'Content-Type': body.type || 'application/octet-stream' } : body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: raw ? body : body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  let parsed: any = null
  try {
    parsed = text ? JSON.parse(text) : null
  } catch {
    parsed = null
  }
  if (!res.ok) {
    if (res.status === 401 && parsed?.error === 'login_required') onLoginRequired?.()
    throw new ApiError(res.status, parsed?.error ?? 'error', parsed?.message ?? `Request failed (${res.status})`)
  }
  return parsed as T
}

/** Called on any 401 with login_required so the app can show the sign-in screen. */
export let onLoginRequired: (() => void) | null = null
export function setLoginHandler(fn: () => void) {
  onLoginRequired = fn
}

export const api = {
  me: () => request<AuthState>('GET', '/api/v1/auth/me'),
  login: (username: string, password: string) => request<AuthState>('POST', '/api/v1/auth/login', { username, password }),
  logout: () => request<void>('POST', '/api/v1/auth/logout'),

  status: () => request<Status>('GET', '/api/v1/status'),
  settings: () => request<Settings>('GET', '/api/v1/settings'),
  updateSettings: (patch: Partial<Settings>) => request<Settings>('PATCH', '/api/v1/settings', patch),

  events: (params: EventQuery = {}) => request<EventPage>('GET', '/api/v1/events' + buildEventsQuery(params)),
  event: (id: string) => request<Event>('GET', `/api/v1/events/${encodeURIComponent(id)}`),
  markRead: (id: string) => request<ReadState>('POST', `/api/v1/events/${encodeURIComponent(id)}/read`),
  markUnread: (id: string) => request<ReadState>('POST', `/api/v1/events/${encodeURIComponent(id)}/unread`),
  readAll: (filter: ReadAllFilter = {}) => request<{ updated: number; unread_count: number }>('POST', '/api/v1/events/read-all', filter),
  unreadCount: () => request<{ unread_count: number; by_project: Record<string, number> }>('GET', '/api/v1/events/unread-count'),
  eventDeliveries: (id: string) => request<{ deliveries: Delivery[] }>('GET', `/api/v1/events/${encodeURIComponent(id)}/deliveries`),

  projects: () => request<{ projects: Project[] }>('GET', '/api/v1/projects'),
  createProject: (input: { name: string; icon?: string }) => request<ProjectCreated>('POST', '/api/v1/projects', input),
  updateProject: (id: string, patch: ProjectPatch) =>
    request<Project>('PATCH', `/api/v1/projects/${id}`, patch),
  deleteProject: (id: string) => request<void>('DELETE', `/api/v1/projects/${id}`),
  uploadLogo: (id: string, file: Blob) => request<Project>('PUT', `/api/v1/projects/${id}/logo`, file),
  removeLogo: (id: string) => request<Project>('DELETE', `/api/v1/projects/${id}/logo`),
  rotateKey: (id: string) => request<ProjectCreated>('POST', `/api/v1/projects/${id}/rotate-key`),

  devices: () => request<{ devices: Device[] }>('GET', '/api/v1/devices'),
  updateDevice: (id: string, patch: { name?: string }) => request<Device>('PATCH', `/api/v1/devices/${id}`, patch),
  deleteDevice: (id: string) => request<void>('DELETE', `/api/v1/devices/${id}`),

  createPairing: () => request<PairingToken>('POST', '/api/v1/pairing'),
  pendingPairings: () => request<{ pairing_tokens: PairingToken[] }>('GET', '/api/v1/pairing'),
  revokePairing: (id: string) => request<void>('DELETE', `/api/v1/pairing/${id}`),

  silences: (includeExpired = false) =>
    request<{ silences: Silence[]; fields: SilenceField[]; match_modes: MatchMode[]; silenced_events: number }>('GET', '/api/v1/silences' + (includeExpired ? '?include_expired=true' : '')),
  silence: (id: string) => request<Silence>('GET', `/api/v1/silences/${id}`),
  unsilence: (eventId: string) => request<{ event: Event; deliveries: Delivery[] }>('POST', `/api/v1/events/${encodeURIComponent(eventId)}/unsilence`),
  createSilence: (input: SilenceInput) => request<Silence>('POST', '/api/v1/silences', input),
  deleteSilence: (id: string) => request<void>('DELETE', `/api/v1/silences/${id}`),

  preferences: () => request<Preferences>('GET', '/api/v1/preferences'),
  updatePreferences: (patch: PreferencesPatch) => request<Preferences>('PATCH', '/api/v1/preferences', patch),

  tags: () => request<{ tags: TagCount[] }>('GET', '/api/v1/tags'),
  tagStyles: () => request<{ tag_styles: TagStyle[] }>('GET', '/api/v1/tag-styles'),
  putTagStyle: (input: TagStyleInput) => request<TagStyle>('PUT', '/api/v1/tag-styles', input),
  deleteTagStyle: (id: string) => request<void>('DELETE', `/api/v1/tag-styles/${encodeURIComponent(id)}`),

  playStatus: () => request<PlayStatus>('GET', '/api/v1/integrations/play/status'),
  playApps: () => request<{ apps: PlayApp[] }>('GET', '/api/v1/integrations/play/apps'),
  createPlayApp: (input: PlayAppInput & { project_id: string; package_name: string }) => request<PlayApp>('POST', '/api/v1/integrations/play/apps', input),
  updatePlayApp: (id: string, patch: PlayAppInput) => request<PlayApp>('PATCH', `/api/v1/integrations/play/apps/${encodeURIComponent(id)}`, patch),
  deletePlayApp: (id: string) => request<void>('DELETE', `/api/v1/integrations/play/apps/${encodeURIComponent(id)}`),
  pollPlayApp: (id: string) => request<PlayPollResult>('POST', `/api/v1/integrations/play/apps/${encodeURIComponent(id)}/poll`),

  test: (project_id?: string) =>
    request<{ event: Event; deliveries: Delivery[]; apns_configured: boolean }>('POST', '/api/v1/test', project_id ? { project_id } : {}),
}
