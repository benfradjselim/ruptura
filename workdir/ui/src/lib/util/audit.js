// Labels of the predictive audit page, written as the engine's Markdown export
// writes them, so both read the same.

const MINUTE_MS = 60 * 1000
const HOUR_MS = 60 * MINUTE_MS
const DAYS_FROM_MS = 48 * HOUR_MS
const HOURS_FROM_MS = 2 * HOUR_MS
const SERVICE_UNAVAILABLE = 503

/**
 * Days, hours or minutes, as audit.Human in the engine.
 * @param {number} ms
 * @returns {string}
 */
export function humanDuration(ms) {
  const d = Math.max(0, ms)
  if (d >= DAYS_FROM_MS) return `${Math.round(d / (24 * HOUR_MS))} days`
  if (d >= HOURS_FROM_MS) return `${Math.round(d / HOUR_MS)} hours`
  return `${Math.round(d / MINUTE_MS)} minutes`
}

/**
 * @param {string} iso
 * @returns {string} 2026-12-18 15:00 UTC
 */
export function utcLabel(iso) {
  return `${iso.slice(0, 10)} ${iso.slice(11, 16)} UTC`
}

/**
 * When a risk is due, or when its deadline becomes available.
 * @param {{ deadline?: string, calibration?: string, readyAt?: string }} risk
 * @param {number} now milliseconds since the epoch
 * @returns {{ main: string, detail: string }}
 */
export function deadlineLabel(risk, now) {
  if (risk.calibration === 'calibrating' && risk.readyAt) {
    return { main: 'calibrating', detail: `deadline in about ${humanDuration(Date.parse(risk.readyAt) - now)}` }
  }
  if (!risk.deadline) return { main: 'no deadline', detail: '' }
  const left = Date.parse(risk.deadline) - now
  return { main: left > 0 ? `in ${humanDuration(left)}` : 'passed', detail: utcLabel(risk.deadline) }
}

/** @param {string} level */
export function levelLabel(level) {
  return level.charAt(0).toUpperCase() + level.slice(1)
}

/**
 * The reason the engine gives while the audit is not ready (503), else null.
 * @param {{ status?: number, message?: string }} error
 * @returns {string | null}
 */
export function pendingReason(error) {
  return error?.status === SERVICE_UNAVAILABLE ? error.message || 'predictive audit not ready' : null
}
