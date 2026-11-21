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

export const formatWindowRemaining = (ms, t) => {
  if (ms <= 0) return ''
  const hours = Math.floor(ms / (60 * 60 * 1000))
  const minutes = Math.floor((ms % (60 * 60 * 1000)) / (60 * 1000))
  if (hours > 0) return t('conversation.instagram.duration.hoursMinutes', { hours, minutes })
  if (minutes > 0) return t('conversation.instagram.duration.minutes', { minutes })
  return t('conversation.instagram.duration.lessThanMinute')
}

// Fresh uploads are File objects; attachments restored from a draft are media records.
export const instagramFileProblem = (file) => {
  if (!INSTAGRAM_IMAGE_TYPES.includes(file.type ?? file.content_type)) return 'type'
  if (file.size > INSTAGRAM_MAX_IMAGE_BYTES) return 'size'
  return null
}

export const splitInstagramFiles = (files) => {
  const valid = []
  const rejected = []
  for (const file of files) {
    const problem = instagramFileProblem(file)
    if (problem) rejected.push({ name: file.name ?? file.filename, problem })
    else valid.push(file)
  }
  return { valid, rejected }
}

export const instagramFileMessage = (t, { name, problem }) =>
  problem === 'type'
    ? t('conversation.instagram.error.imageOnly', { name })
    : t('conversation.instagram.error.imageTooLarge', {
        name,
        size: INSTAGRAM_MAX_IMAGE_BYTES / (1024 * 1024)
      })

// Why a reply cannot go out yet, or null. Checks files again because drafts and private notes add files without the upload-time checks.
export const instagramReplyBlock = (conversation, files, now = Date.now()) => {
  if (!isInstagramWindowOpen(conversation, now)) return { reason: 'windowClosed' }
  const { valid, rejected } = splitInstagramFiles(files)
  return rejected.length ? { reason: 'files', valid, rejected } : null
}

// Instagram takes text or one photo per message, so the text goes first and each photo is its own message.
export const buildInstagramReplyParts = (content, hasText, files) => {
  const parts = hasText ? [{ content, attachments: [] }] : []
  files.forEach((file) => parts.push({ content: '', attachments: [file] }))
  return parts
}
