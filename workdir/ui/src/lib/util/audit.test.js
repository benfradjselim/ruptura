import { describe, it, expect } from 'vitest'
import { humanDuration, deadlineLabel, levelLabel, pendingReason } from './audit.js'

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
    const e = Object.assign(new Error('predictive audit: first pass not finished yet'), { status: 503 })
    expect(pendingReason(e)).toBe('predictive audit: first pass not finished yet')
  })

  it('is null for any other error', () => {
    expect(pendingReason(Object.assign(new Error('boom'), { status: 500 }))).toBe(null)
  })
})
