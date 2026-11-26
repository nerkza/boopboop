// Roving tabindex for custom radio groups: one Tab stop, arrows move the choice.

/** The index an arrow, Home or End key moves to, wrapping at the ends; null for other keys. */
export function nextIndex(key: string, current: number, count: number): number | null {
  if (count <= 0) return null
  const i = current < 0 ? 0 : current
  switch (key) {
    case 'ArrowRight':
    case 'ArrowDown':
      return (i + 1) % count
    case 'ArrowLeft':
    case 'ArrowUp':
      return (i - 1 + count) % count
    case 'Home':
      return 0
    case 'End':
      return count - 1
    default:
      return null
  }
}

/**
 * Keydown handler for a radiogroup of `[role=radio]` buttons. Moves focus to
 * the next radio and returns its index so the caller can select it.
 */
export function rovingKeydown(e: KeyboardEvent, current: number): number | null {
  const group = e.currentTarget as HTMLElement | null
  if (!group) return null
  const radios = [...group.querySelectorAll<HTMLElement>('[role="radio"]')]
  const n = nextIndex(e.key, current, radios.length)
  if (n === null) return null
  e.preventDefault()
  radios[n]?.focus()
  return n
}
