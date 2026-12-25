import { describe, it, expect } from 'vitest'
import { humanDuration, deadlineLabel, forecastLabel, incidentLabel, levelLabel, moreIncidentsLabel, noReportMessage, pendingReason, periodLabel, stateLabel } from './audit.js'

const NOW = Date.parse('2026-12-18T12:00:00Z')

describe('humanDuration', () => {
  it.each([
    [30 * 60 * 1000, '30 minutes'],
    [2 * 3600 * 1000, '2 hours'],
    [50 * 3600 * 1000, '2 days'],
    [-1000, '0 minutes'],
  ])('%d ms is %s', (ms, want) => {
    expect(humanDuration(ms)).toBe(want)
  })
})

describe('deadlineLabel', () => {
  it('gives the time left and the date of a deadline', () => {
    expect(deadlineLabel({ deadline: '2026-12-18T15:00:00Z', calibration: 'ready' }, NOW))
      .toEqual({ main: 'in 3 hours', detail: '2026-12-18 15:00 UTC' })
  })

  it('says when a calibrating deadline becomes available', () => {
    expect(deadlineLabel({ calibration: 'calibrating', readyAt: '2026-12-18T18:00:00Z' }, NOW))
      .toEqual({ main: 'calibrating', detail: 'deadline in about 6 hours' })
  })

  it('says passed for a deadline behind', () => {
    expect(deadlineLabel({ deadline: '2026-12-18T11:00:00Z' }, NOW).main).toBe('passed')
  })

  it('has no deadline otherwise', () => {
    expect(deadlineLabel({}, NOW)).toEqual({ main: 'no deadline', detail: '' })
  })
})

describe('levelLabel', () => {
  it('capitalizes', () => expect(levelLabel('node')).toBe('Node'))
})

describe('pendingReason', () => {
  it('reads a 503 as an audit not ready', () => {
    const e = Object.assign(new Error('reliability audit: first pass not finished yet'), { status: 503 })
    expect(pendingReason(e)).toBe('reliability audit: first pass not finished yet')
  })

  it('is null for any other error', () => {
    expect(pendingReason(Object.assign(new Error('boom'), { status: 500 }))).toBe(null)
  })
})

describe('first page labels', () => {
  it.each([
    ['36h0m0s', '36 hours'],
    ['169h30m0s', '7 days'],
    ['45m10s', '45 minutes'],
    ['0s', 'unknown'],
    ['nonsense', 'unknown'],
  ])('period %s is %s', (text, want) => {
    expect(periodLabel(text)).toBe(want)
  })

  it('names the state in plain words', () => expect(stateLabel('watch')).toBe('To watch'))

  it('counts the forecasts over their period', () => {
    expect(forecastLabel({ period: '48h0m0s', predicted: 3, missed: 1, falseAlerts: 0 }))
      .toBe('3 predicted / 0 late / 1 missed / 0 false alerts over 2 days; out of the score, 0 recurrences nobody announced')
  })

  it('counts a late failure apart and shows the recurrences next to the score', () => {
    expect(forecastLabel({ period: '48h0m0s', predicted: 0, late: 2, missed: 0, falseAlerts: 0, recurrences: 1 }))
      .toBe('0 predicted / 2 late / 0 missed / 0 false alerts over 2 days; out of the score, 1 recurrence nobody announced')
    expect(forecastLabel({ period: '48h0m0s', predicted: 0, missed: 0, falseAlerts: 0, recurrences: 3 }))
      .toBe('No score yet; out of the score, 3 recurrences nobody announced')
  })

  it('gives no score before the first result', () => {
    const none = { period: '48h0m0s', predicted: 0, missed: 0, falseAlerts: 0 }
    expect(forecastLabel({ ...none, since: '2026-12-18T11:00:00Z' })).toBe('No score yet, measuring since 2026-12-18 11:00 UTC')
    expect(forecastLabel(none)).toBe('No score yet')
  })

  it('tells the platform from the applications in the incidents not shown', () => {
    expect(moreIncidentsLabel({ moreIncidents: 190, moreIncidentsPlatform: 150 })).toBe('and 190 more in the detail: 150 platform, 40 applications')
    expect(moreIncidentsLabel({ moreIncidents: 3 })).toBe('and 3 more in the detail')
    expect(moreIncidentsLabel({ moreIncidents: 0, moreIncidentsPlatform: 0 })).toBe('')
  })

  it('gives a cause only when it is proven', () => {
    const incident = { target: 'shop/api', type: 'out of memory kill', count: 1, last: '2026-12-18T11:00:00Z', causeProven: false }
    expect(incidentLabel(incident)).toBe('out of memory kill, 1 time, last 2026-12-18 11:00 UTC, unknown cause')
    expect(incidentLabel({ ...incident, count: 4, cause: 'no memory left', causeProven: true }))
      .toBe('out of memory kill, 4 times, last 2026-12-18 11:00 UTC, proven cause: no memory left')
  })
})

describe('noReportMessage', () => {
  it('gives the reason the scope has no report', () => {
    const message = 'No audit report at workload scope. Set scope to namespace, node or cluster.'
    expect(noReportMessage({ scope: 'workload', message })).toBe(message)
  })

  it('is null for a report', () => {
    expect(noReportMessage({ id: 'initial', firstPage: {} })).toBe(null)
  })
})
