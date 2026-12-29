import { describe, it, expect } from 'vitest'
import { expiryLabel, buildSilenceInput, muteTargets, cooldownLabel, suppressedReason, DURATION_PRESETS, PROJECT_COOLDOWNS, GLOBAL_COOLDOWNS, projectCooldownMeta } from './mute'
import type { Event } from './api'

const now = new Date('2026-11-26T12:00:00Z')
const ev = (over: Partial<Event> = {}): Event => ({
  id: 'evt_1', project_id: 'prj_1', project_name: 'Uini', project_slug: 'uini', project_icon: 'circle:mint', source: 'ci', type: 'deploy',
  level: 'error', title: 'Build failed', body: '', fingerprint: 'fp1', group_key: 'fp1', data: {}, occurred_at: '', created_at: '', silenced: false, read: false,
  tags: { env: 'prod' }, ...over,
})

describe('expiryLabel', () => {
  it('formats forever, future and past', () => {
    expect(expiryLabel(undefined, now)).toBe('Never expires')
    expect(expiryLabel('2026-11-26T14:14:00Z', now)).toBe('Expires in 2h 14m')
    expect(expiryLabel('2026-11-26T11:59:30Z', now)).toBe('Expired 30s ago')
    expect(expiryLabel('2026-11-29T13:00:00Z', now)).toBe('Expires in 3d 1h')
  })
})

describe('muteTargets', () => {
  it('lists every field the event can be muted by', () => {
    const t = muteTargets(ev())
    expect(t.map((x) => x.field)).toEqual(['fingerprint', 'title', 'source', 'type', 'level', 'tag', 'all'])
    expect(t.find((x) => x.field === 'tag')?.value).toBe('env=prod')
    expect(t.find((x) => x.field === 'title')?.modes).toEqual(['exact', 'contains'])
  })
  it('skips empty fields', () => {
    const t = muteTargets(ev({ fingerprint: '', source: '', type: '', tags: undefined }))
    expect(t.map((x) => x.field)).toEqual(['title', 'level', 'all'])
  })
})

describe('buildSilenceInput', () => {
  const [fp, title] = muteTargets(ev())
  it('uses duration_seconds for presets and nothing for forever', () => {
    expect(buildSilenceInput({ target: fp, mode: 'exact', projectId: 'prj_1', seconds: 3600 })).toEqual({ field: 'fingerprint', value: 'fp1', project_id: 'prj_1', duration_seconds: 3600 })
    expect(buildSilenceInput({ target: fp, mode: 'exact', seconds: 0, note: '  ' })).toEqual({ field: 'fingerprint', value: 'fp1' })
  })
  it('sends contains only where allowed', () => {
    expect(buildSilenceInput({ target: title, mode: 'contains', seconds: 0 }).match_mode).toBe('contains')
    expect(buildSilenceInput({ target: fp, mode: 'contains', seconds: 0 }).match_mode).toBeUndefined()
  })
  it('prefers a custom end time', () => {
    const r = buildSilenceInput({ target: fp, mode: 'exact', seconds: 900, customUntil: '2026-12-01T09:30', note: 'deploy window' })
    expect(r.duration_seconds).toBeUndefined()
    expect(r.expires_at).toBe(new Date('2026-12-01T09:30').toISOString())
    expect(r.note).toBe('deploy window')
  })
  it('has the agreed presets', () => {
    expect(DURATION_PRESETS.map((p) => p.label)).toEqual(['15 min', '1 hour', '8 hours', '24 hours', '7 days', 'Forever'])
  })
})

describe('misc labels', () => {
  it('offers a per-project Off (-1) next to the global default', () => {
    expect(PROJECT_COOLDOWNS.slice(0, 2)).toEqual([{ value: 0, label: 'Use global default' }, { value: -1, label: 'Off' }])
    expect(GLOBAL_COOLDOWNS[0]).toEqual({ value: 0, label: 'Off' })
    expect(GLOBAL_COOLDOWNS.some((c) => c.value < 0)).toBe(false)
    expect(GLOBAL_COOLDOWNS.filter((c) => c.label === 'Off')).toHaveLength(1)
  })
  it('describes a project cooldown in the list metadata', () => {
    expect(projectCooldownMeta(-1)).toBe(' · cooldown off')
    expect(projectCooldownMeta(0)).toBe('')
    expect(projectCooldownMeta(300)).toBe(' · cooldown 5 min')
    expect(cooldownLabel(-1)).toBe('Off')
  })
  it('formats cooldowns', () => {
    expect(cooldownLabel(0)).toBe('Off')
    expect(cooldownLabel(300)).toBe('5 min')
    expect(cooldownLabel(90)).toBe('1m')
    expect(cooldownLabel(9000)).toBe('2h 30m')
  })
  it('derives the suppressed reason', () => {
    expect(suppressedReason({ suppressed_reason: 'cooldown', silenced: false })).toBe('cooldown')
    expect(suppressedReason({ silenced: true })).toBe('silence')
    expect(suppressedReason({ silenced: false })).toBeNull()
  })
})
