import { whatsAppWindowInboundAt } from './whatsappTemplate.js'

export const INSTAGRAM_CHANNEL = 'instagram'
export const INSTAGRAM_WINDOW_MS = 24 * 60 * 60 * 1000
export const INSTAGRAM_CLOSING_SOON_MS = 4 * 60 * 60 * 1000
export const INSTAGRAM_MEDIA_ACCEPT = '.jpg,.jpeg,.png'
export const INSTAGRAM_IMAGE_TYPES = ['image/jpeg', 'image/png']
export const INSTAGRAM_MAX_IMAGE_BYTES = 8 * 1024 * 1024

export const instagramWindowRemainingMs = (conversation, now = Date.now()) => {
  const ts = whatsAppWindowInboundAt(conversation)
  if (!ts) return 0
  return Math.max(0, INSTAGRAM_WINDOW_MS - (now - ts))
}

export const isInstagramWindowOpen = (conversation, now = Date.now()) =>
  instagramWindowRemainingMs(conversation, now) > 0

export const isInstagramWindowClosingSoon = (conversation, now = Date.now()) => {
  const remaining = instagramWindowRemainingMs(conversation, now)
  return remaining > 0 && remaining <= INSTAGRAM_CLOSING_SOON_MS
}

export const formatWindowRemaining = (ms) => {
  if (ms <= 0) return ''
  const hours = Math.floor(ms / (60 * 60 * 1000))
  const minutes = Math.floor((ms % (60 * 60 * 1000)) / (60 * 1000))
  return hours > 0 ? `${hours}h ${minutes}m` : `${minutes}m`
}

export const instagramFileProblem = (file) => {
  if (!INSTAGRAM_IMAGE_TYPES.includes(file.type)) return 'type'
  if (file.size > INSTAGRAM_MAX_IMAGE_BYTES) return 'size'
  return null
}

// Instagram takes text or one photo per message, so the text goes first and each photo is its own message.
export const buildInstagramReplyParts = (content, hasText, files) => {
  const parts = hasText ? [{ content, attachments: [] }] : []
  files.forEach((file) => parts.push({ content: '', attachments: [file] }))
  return parts
}
