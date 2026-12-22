// Labels of the reliability audit page, written as the engine's Markdown export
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

const STATE_LABELS = { critical: 'Critical', watch: 'To watch', healthy: 'Healthy' }

/** Milliseconds of a duration the engine writes, such as 36h0m0s; 0 when unknown. */
export function durationMs(text) {
  const match = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(text)
  if (!match) return 0
  const [hours, minutes, seconds] = match.slice(1).map((n) => Number(n || 0))
  return hours * HOUR_MS + minutes * MINUTE_MS + seconds * 1000
}

/** The period in plain words, or unknown. */
export function periodLabel(text) {
  const ms = durationMs(text)
  return ms > 0 ? humanDuration(ms) : 'unknown'
}

export function stateLabel(state) {
  return STATE_LABELS[state] || state
}

/** The results of the forecasts, as the Markdown export writes them. */
export function forecastLabel(f) {
  // Reports stored by an engine before 8.10.2 count neither.
  const late = f.late || 0
  const count = f.recurrences || 0
  const recurrences = `; out of the score, ${count} recurrence${count === 1 ? '' : 's'} nobody announced`
  if (f.predicted + late + f.missed + f.falseAlerts === 0) {
    const none = f.since ? `No score yet, measuring since ${utcLabel(f.since)}` : 'No score yet'
    return count > 0 ? none + recurrences : none
  }
  return `${f.predicted} predicted / ${late} late / ${f.missed} missed / ${f.falseAlerts} false alerts over ${periodLabel(f.period)}${recurrences}`
}

/** What is not shown, the platform apart from the applications; empty when all is shown. */
export function moreIncidentsLabel(page) {
  if (!page.moreIncidents) return ''
  const more = `and ${page.moreIncidents} more in the detail`
  // Reports stored by an engine before 8.10.2 do not have the split.
  if (page.moreIncidentsPlatform === undefined) return more
  return `${more}: ${page.moreIncidentsPlatform} platform, ${page.moreIncidents - page.moreIncidentsPlatform} applications`
}

/** What happened, how often, when last and why. */
export function incidentLabel(i) {
  const times = `${i.count} time${i.count === 1 ? '' : 's'}`
  const cause = i.causeProven && i.cause ? `proven cause: ${i.cause}` : 'unknown cause'
  return `${i.type}, ${times}, last ${utcLabel(i.last)}, ${cause}`
}

/**
 * The reason the engine gives while the audit is not ready (503), else null.
 * @param {{ status?: number, message?: string }} error
 * @returns {string | null}
 */
export function pendingReason(error) {
  return error?.status === SERVICE_UNAVAILABLE ? error.message || 'reliability audit not ready' : null
}

/**
 * Why the scope of the instance has no report, null when there is one.
 * @param {{ message?: string }} answer
 * @returns {string | null}
 */
export function noReportMessage(answer) {
  return answer?.message || null
}
