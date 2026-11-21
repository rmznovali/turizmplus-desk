import { describe, it, expect } from 'vitest'
import {
  instagramWindowRemainingMs,
  isInstagramWindowOpen,
  isInstagramWindowClosingSoon,
  formatWindowRemaining,
  instagramFileProblem,
  buildInstagramReplyParts,
  splitInstagramFiles,
  instagramFileMessage,
  instagramReplyBlock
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
  it('formats through i18n', () => {
    const t = (key, params = {}) => `${key}|${params.hours ?? ''}|${params.minutes ?? ''}`
    expect(formatWindowRemaining(3 * 3600000 + 5 * 60000, t)).toBe(
      'conversation.instagram.duration.hoursMinutes|3|5'
    )
    expect(formatWindowRemaining(45 * 60000, t)).toBe('conversation.instagram.duration.minutes||45')
    expect(formatWindowRemaining(30000, t)).toBe('conversation.instagram.duration.lessThanMinute||')
    expect(formatWindowRemaining(0, t)).toBe('')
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

describe('instagram file checks', () => {
  const pdf = { name: 'a.pdf', type: 'application/pdf', size: 1 }
  const big = { name: 'big.png', type: 'image/png', size: 9 * 1024 * 1024 }
  const ok = { name: 'ok.jpg', type: 'image/jpeg', size: 10 }
  // Attachments restored from a draft are media records, not File objects.
  const restored = { id: 7, filename: 'old.gif', content_type: 'image/gif', size: 10 }

  it('splits valid from rejected and names each file', () => {
    expect(splitInstagramFiles([pdf, ok, big, restored])).toEqual({
      valid: [ok],
      rejected: [
        { name: 'a.pdf', problem: 'type' },
        { name: 'big.png', problem: 'size' },
        { name: 'old.gif', problem: 'type' }
      ]
    })
  })
  it('toast text names the file', () => {
    const t = (key, p) => `${key} ${p.name} ${p.size ?? ''}`
    expect(instagramFileMessage(t, { name: 'a.pdf', problem: 'type' })).toBe(
      'conversation.instagram.error.imageOnly a.pdf '
    )
    expect(instagramFileMessage(t, { name: 'big.png', problem: 'size' })).toBe(
      'conversation.instagram.error.imageTooLarge big.png 8'
    )
  })
})

describe('instagram send decision', () => {
  const open = conv('2026-11-21T11:00:00Z')
  const closed = conv('2026-11-19T11:00:00Z')
  const pdf = { name: 'a.pdf', type: 'application/pdf', size: 1 }
  const ok = { name: 'ok.jpg', type: 'image/jpeg', size: 10 }

  it('blocks when the window is closed', () =>
    expect(instagramReplyBlock(closed, [ok], NOW)).toEqual({ reason: 'windowClosed' }))
  it('blocks restored files that fail the checks and keeps the good ones', () =>
    expect(instagramReplyBlock(open, [ok, pdf], NOW)).toEqual({
      reason: 'files',
      valid: [ok],
      rejected: [{ name: 'a.pdf', problem: 'type' }]
    }))
  it('lets a clean reply through', () => expect(instagramReplyBlock(open, [ok], NOW)).toBe(null))
})
