import { describe, it, expect } from 'vitest'
import { createFormSchema } from './instagramFormSchema.js'

const schema = createFormSchema((key) => key)

describe('instagram inbox form schema', () => {
  it('turns the reopen window into a number', () => {
    const parsed = schema.parse({ name: 'IG', reopen_window_hours: '24' })
    expect(parsed.reopen_window_hours).toBe(24)
  })

  it('requires a name', () => {
    expect(() => schema.parse({ name: '' })).toThrow()
  })

  it('rejects a negative reopen window', () => {
    expect(() => schema.parse({ name: 'IG', reopen_window_hours: -1 })).toThrow()
  })
})
