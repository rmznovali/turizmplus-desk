import { describe, it, expect } from 'vitest'
import {
  instagramWindowRemainingMs,
  isInstagramWindowOpen,
  isInstagramWindowClosingSoon,
  formatWindowRemaining,
  instagramFileProblem,
  buildInstagramReplyParts
} from './instagramWindow'

const NOW = Date.parse('2026-11-21T12:00:00Z')
const conv = (iso) => ({ contact_last_inbound_at: iso })

describe('instagram window', () => {
  it('open 1h after the last message', () =>
    expect(isInstagramWindowOpen(conv('2026-11-21T11:00:00Z'), NOW)).toBe(true))
  it('closed after 24h', () =>
    expect(isInstagramWindowOpen(conv('2026-11-20T11:59:59Z'), NOW)).toBe(false))
  it('closed without inbound', () => expect(isInstagramWindowOpen({}, NOW)).toBe(false))
  it('remaining ms', () =>
    expect(instagramWindowRemainingMs(conv('2026-11-20T13:00:00Z'), NOW)).toBe(60 * 60 * 1000))
  it('closing soon under 4h', () =>
    expect(isInstagramWindowClosingSoon(conv('2026-11-20T15:00:00Z'), NOW)).toBe(true))
  it('not closing soon at 5h', () =>
    expect(isInstagramWindowClosingSoon(conv('2026-11-20T17:00:00Z'), NOW)).toBe(false))
  it('formats', () => {
    expect(formatWindowRemaining(3 * 3600000 + 5 * 60000)).toBe('3h 5m')
    expect(formatWindowRemaining(45 * 60000)).toBe('45m')
    expect(formatWindowRemaining(0)).toBe('')
  })
})

describe('instagram files and parts', () => {
  it('rejects pdf', () =>
    expect(instagramFileProblem({ type: 'application/pdf', size: 1 })).toBe('type'))
  it('rejects 9 MB png', () =>
    expect(instagramFileProblem({ type: 'image/png', size: 9 * 1024 * 1024 })).toBe('size'))
  it('accepts jpeg', () =>
    expect(instagramFileProblem({ type: 'image/jpeg', size: 1024 })).toBe(null))
  it('text first, one part per photo', () => {
    const a = { id: 1 }
    const b = { id: 2 }
    expect(buildInstagramReplyParts('<p>Hi</p>', true, [a, b])).toEqual([
      { content: '<p>Hi</p>', attachments: [] },
      { content: '', attachments: [a] },
      { content: '', attachments: [b] }
    ])
  })
  it('no empty text part', () =>
    expect(buildInstagramReplyParts('<p></p>', false, [{ id: 1 }])).toEqual([
      { content: '', attachments: [{ id: 1 }] }
    ]))
})
