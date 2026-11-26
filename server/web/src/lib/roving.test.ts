import { describe, it, expect } from 'vitest'
import { nextIndex } from './roving'

describe('roving tabindex', () => {
  it('moves with arrows and wraps', () => {
    expect(nextIndex('ArrowRight', 0, 3)).toBe(1)
    expect(nextIndex('ArrowRight', 2, 3)).toBe(0)
    expect(nextIndex('ArrowLeft', 0, 3)).toBe(2)
    expect(nextIndex('ArrowDown', 1, 3)).toBe(2)
    expect(nextIndex('ArrowUp', 1, 3)).toBe(0)
  })
  it('jumps with Home and End, and ignores other keys', () => {
    expect(nextIndex('Home', 2, 3)).toBe(0)
    expect(nextIndex('End', 0, 3)).toBe(2)
    expect(nextIndex('Enter', 0, 3)).toBeNull()
    expect(nextIndex('ArrowRight', 0, 0)).toBeNull()
  })
  it('starts from the first item when nothing is selected', () => {
    expect(nextIndex('ArrowRight', -1, 3)).toBe(1)
  })
})
