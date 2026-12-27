import { format, getDefaultOptions, differenceInMinutes, differenceInHours, differenceInDays, differenceInMonths, differenceInYears } from 'date-fns'

const EN_UNITS = { now: 'now', s: 's', m: 'm', h: 'h', d: 'd', mo: 'mo', y: 'y' }
const TR_UNITS = { now: 'şimdi', s: ' sn', m: ' dk', h: ' sa', d: ' gün', mo: ' ay', y: ' yıl' }

// Follows the date-fns locale each app sets at startup.
export const timeUnits = () => (getDefaultOptions().locale?.code === 'tr' ? TR_UNITS : EN_UNITS)

export function getRelativeTime (timestamp, now = new Date()) {
  try {
    const mins = differenceInMinutes(now, timestamp)
    const hours = differenceInHours(now, timestamp)
    const days = differenceInDays(now, timestamp)
    const months = differenceInMonths(now, timestamp)
    const years = differenceInYears(now, timestamp)

    const units = timeUnits()
    if (mins === 0) return units.now
    if (mins < 60) return `${mins}${units.m}`
    if (hours < 24) return `${hours}${units.h}`
    if (days < 31) return `${days}${units.d}`
    if (months < 12) return `${months}${units.mo}`
    return `${years}${units.y}`
  } catch (error) {
    console.error('Error parsing time', error, 'timestamp', timestamp)
    return ''
  }
}

export const formatDuration = (seconds, showSeconds = true) => {
  const units = timeUnits()
  const totalSeconds = Math.floor(seconds)
  if (totalSeconds < 60) return `${totalSeconds}${units.s}`
  if (totalSeconds < 3600) return `${Math.floor(totalSeconds / 60)}${units.m} ${totalSeconds % 60}${units.s}`
  const hours = Math.floor(totalSeconds / 3600)
  const mins = Math.floor((totalSeconds % 3600) / 60)
  const secs = totalSeconds % 60
  return `${hours}${units.h} ${mins}${units.m} ${showSeconds ? `${secs}${units.s}` : ''}`
}

export const formatMessageTimestamp = (time) => {
  return format(time, 'd MMM, hh:mm a')
}

export const formatFullTimestamp = (time) => {
  return format(time, 'd MMM yyyy, hh:mm a')
}
