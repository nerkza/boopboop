import { describe, it, expect } from 'vitest'
import { render } from '@testing-library/svelte'
import TagPill from './TagPill.svelte'
import { prefs } from '../prefs.svelte'
import { pillColors } from '../colors'

describe('TagPill overrides', () => {
  it('uses the saved style without overrides', () => {
    prefs.setTagStyles([{ id: '1', tag_key: 'env', tag_value: 'prod', color: '#e8735a', label: 'Production', created_at: '', updated_at: '' }])
    const { container } = render(TagPill, { tagKey: 'env', value: 'prod' })
    expect(container.textContent?.trim()).toBe('Production')
  })
  it('previews an unsaved colour and label', () => {
    prefs.setTagStyles([{ id: '1', tag_key: 'env', tag_value: 'prod', color: '#e8735a', label: 'Production', created_at: '', updated_at: '' }])
    const { container } = render(TagPill, { tagKey: 'env', value: 'prod', color: '#4a90e2', label: 'Live' })
    const el = container.querySelector('.tag') as HTMLElement
    expect(el.textContent?.trim()).toBe('Live')
    expect(el.getAttribute('style')).toContain(pillColors('#4a90e2', 'light').fg)
  })
  it('an empty label override shows key and value', () => {
    prefs.setTagStyles([{ id: '1', tag_key: 'env', tag_value: '', color: '#e8735a', label: 'Env', created_at: '', updated_at: '' }])
    const { container } = render(TagPill, { tagKey: 'env', value: 'prod', label: '' })
    expect(container.querySelector('.k')?.textContent).toBe('env')
    expect(container.querySelector('.v')?.textContent).toBe('prod')
  })
})
