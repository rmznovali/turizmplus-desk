import { afterEach, describe, expect, it } from 'vitest'
import { setDefaultOptions } from 'date-fns'
import { tr } from 'date-fns/locale/tr'
import { formatDuration, getRelativeTime } from './datetime'

const now = new Date('2026-12-27T12:00:00Z')
const ago = (minutes) => getRelativeTime(new Date(now - minutes * 60000), now)

describe('short times', () => {
  afterEach(() => setDefaultOptions({ locale: undefined }))

  it('stays in English by default', () => {
    expect([0, 5, 180, 2880].map(ago)).toEqual(['now', '5m', '3h', '2d'])
    expect(formatDuration(3725)).toBe('1h 2m 5s')
  })

  it('follows the Turkish date locale', () => {
    setDefaultOptions({ locale: tr })
    expect([0, 5, 180, 2880].map(ago)).toEqual(['şimdi', '5 dk', '3 sa', '2 gün'])
    expect(formatDuration(3725)).toBe('1 sa 2 dk 5 sn')
  })
})
