import { describe, it, expect, vi, afterEach } from 'vitest'
import { api, type PlayApp } from './api'
import { emptyPlayForm, enabledCollectors, formFromApp, normalizeBucket, playFormError, playInput, pollSummary, validBucket, validPackageName, validPollInterval, RTDN_MODE_LABEL } from './play'

const app: PlayApp = {
  id: 'pca_1', project_id: 'prj_1', package_name: 'uk.co.petrolpal.app', app_name: 'PetrolPal', enabled: true,
  rtdn_enabled: true, reviews_enabled: false, tracks_enabled: true, reports_enabled: true, gcs_bucket: '', poll_interval_minutes: 30,
  last_report_date: '2026-11-25', last_polled_at: '2026-11-26T08:00:00Z', last_error: '', reviews_baselined: false, reviews_tracked: 0,
  tracks_baselined: true, created_at: '', updated_at: '',
}

function mockFetch(status: number, body: unknown) {
  const fn = vi.fn(async (_url: string, _init?: RequestInit) => new Response(status === 204 ? null : JSON.stringify(body), { status }))
  vi.stubGlobal('fetch', fn)
  return fn
}

afterEach(() => vi.unstubAllGlobals())

describe('Play Console API client', () => {
  it('reads the status and the app list', async () => {
    const f = mockFetch(200, { rtdn_auth_mode: 'oidc', webhook_url: 'https://b.example/api/v1/integrations/play/rtdn' })
    const s = await api.playStatus()
    expect(f.mock.calls[0][0]).toBe('/api/v1/integrations/play/status')
    expect(f.mock.calls[0][1]?.method).toBe('GET')
    expect(s.rtdn_auth_mode).toBe('oidc')
    mockFetch(200, { apps: [app] })
    expect((await api.playApps()).apps[0].package_name).toBe('uk.co.petrolpal.app')
  })
  it('creates, updates, polls and deletes with the right method and path', async () => {
    let f = mockFetch(201, app)
    await api.createPlayApp({ project_id: 'prj_1', package_name: 'uk.co.petrolpal.app' })
    expect(f.mock.calls[0][0]).toBe('/api/v1/integrations/play/apps')
    expect(f.mock.calls[0][1]?.method).toBe('POST')
    expect(JSON.parse(String(f.mock.calls[0][1]?.body))).toEqual({ project_id: 'prj_1', package_name: 'uk.co.petrolpal.app' })

    f = mockFetch(200, app)
    await api.updatePlayApp('pca 1', { tracks_enabled: false })
    expect(f.mock.calls[0][0]).toBe('/api/v1/integrations/play/apps/pca%201')
    expect(f.mock.calls[0][1]?.method).toBe('PATCH')

    f = mockFetch(200, { app, emitted_events: 2, warnings: ['reports: no file yet'] })
    const r = await api.pollPlayApp('pca_1')
    expect(f.mock.calls[0][0]).toBe('/api/v1/integrations/play/apps/pca_1/poll')
    expect(f.mock.calls[0][1]?.method).toBe('POST')
    expect(r.emitted_events).toBe(2)

    f = mockFetch(204, null)
    await expect(api.deletePlayApp('pca_1')).resolves.toBeUndefined()
    expect(f.mock.calls[0][1]?.method).toBe('DELETE')
  })
  it('surfaces server errors', async () => {
    mockFetch(409, { error: 'poll_in_progress', message: 'a poll is already running' })
    await expect(api.pollPlayApp('pca_1')).rejects.toMatchObject({ status: 409, code: 'poll_in_progress', message: 'a poll is already running' })
  })
})

describe('Play Console helpers', () => {
  it('labels the RTDN modes', () => {
    expect(RTDN_MODE_LABEL).toEqual({ oidc: 'OIDC', token: 'Header token', unconfigured: 'Unconfigured' })
  })
  it('lists the enabled collectors in order', () => {
    expect(enabledCollectors(app)).toEqual(['rtdn', 'reports', 'tracks'])
    expect(enabledCollectors({ ...app, rtdn_enabled: false, reports_enabled: false, tracks_enabled: false })).toEqual([])
  })
  it('validates package names like the server', () => {
    expect(validPackageName('uk.co.petrolpal.app')).toBe(true)
    expect(validPackageName(' com.example.app ')).toBe(true)
    expect(validPackageName('app')).toBe(false)
    expect(validPackageName('1com.example')).toBe(false)
    expect(validPackageName('com..example')).toBe(false)
  })
  it('normalises and validates buckets', () => {
    expect(normalizeBucket(' gs://pubsite_prod_rev_123/ ')).toBe('pubsite_prod_rev_123')
    expect(validBucket('')).toBe(true)
    expect(validBucket('gs://pubsite_prod_rev_123')).toBe(true)
    expect(validBucket('Bad_Bucket')).toBe(false)
    expect(validBucket('a..b')).toBe(false)
  })
  it('bounds the poll interval to 5-1440 whole minutes', () => {
    expect(validPollInterval(5)).toBe(true)
    expect(validPollInterval(1440)).toBe(true)
    expect(validPollInterval(4)).toBe(false)
    expect(validPollInterval(1441)).toBe(false)
    expect(validPollInterval(7.5)).toBe(false)
    expect(validPollInterval(NaN)).toBe(false)
  })
  it('defaults release tracks to off', () => {
    const f = emptyPlayForm('prj_1')
    expect(f.tracks_enabled).toBe(false)
    expect(f.rtdn_enabled && f.reviews_enabled && f.reports_enabled).toBe(true)
    expect(f.poll_interval_minutes).toBe(15)
  })
  it('reports the first form problem', () => {
    const f = emptyPlayForm()
    expect(playFormError(f)).toMatch(/project/)
    f.project_id = 'prj_1'
    expect(playFormError(f)).toMatch(/package/)
    f.package_name = 'uk.co.petrolpal.app'
    expect(playFormError(f)).toBe('')
    f.poll_interval_minutes = 2
    expect(playFormError(f)).toMatch(/5 to 1440/)
  })
  it('builds a trimmed request body from an app', () => {
    const f = formFromApp({ ...app, gcs_bucket: 'gs://pubsite_prod_rev_9/' })
    f.app_name = '  PetrolPal  '
    expect(playInput(f)).toEqual({
      project_id: 'prj_1', package_name: 'uk.co.petrolpal.app', app_name: 'PetrolPal', enabled: true, rtdn_enabled: true,
      reviews_enabled: false, reports_enabled: true, tracks_enabled: true, gcs_bucket: 'pubsite_prod_rev_9', poll_interval_minutes: 30,
    })
  })
  it('summarises a poll', () => {
    expect(pollSummary(0)).toBe('Poll finished. No new events.')
    expect(pollSummary(1)).toBe('Poll finished. 1 new event.')
    expect(pollSummary(3)).toBe('Poll finished. 3 new events.')
  })
})
