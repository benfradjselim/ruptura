import { AuditRisk } from '../types';
import { auditAnswer, deadlineLabel, humanDuration, levelLabel } from './audit';

const NOW = Date.parse('2026-12-18T12:00:00Z');

function risk(fields: Partial<AuditRisk>): AuditRisk {
  return { id: 'W1', level: 'workload', target: 'shop/Deployment/api', card: 'c', severity: 'warning', summary: 's', action: 'a', ...fields };
}

describe('humanDuration', () => {
  it.each([
    [30 * 60 * 1000, '30 minutes'],
    [2 * 3600 * 1000, '2 hours'],
    [47 * 3600 * 1000, '47 hours'],
    [50 * 3600 * 1000, '2 days'],
    [-5 * 60 * 1000, '0 minutes'],
  ])('%d ms is %s', (ms, want) => {
    expect(humanDuration(ms)).toBe(want);
  });
});

describe('deadlineLabel', () => {
  it('gives the date and the time left of a ready deadline', () => {
    expect(deadlineLabel(risk({ deadline: '2026-12-18T15:00:00Z', calibration: 'ready' }), NOW)).toEqual({
      main: 'in 3 hours',
      detail: '2026-12-18 15:00 UTC',
    });
  });

  it('says when a calibrating deadline becomes available', () => {
    expect(deadlineLabel(risk({ calibration: 'calibrating', readyAt: '2026-12-18T18:00:00Z' }), NOW)).toEqual({
      main: 'calibrating',
      detail: 'deadline in about 6 hours',
    });
  });

  it('says passed for a deadline already behind', () => {
    expect(deadlineLabel(risk({ deadline: '2026-12-18T11:00:00Z' }), NOW).main).toBe('passed');
  });

  it('has no deadline otherwise', () => {
    expect(deadlineLabel(risk({}), NOW)).toEqual({ main: 'no deadline', detail: '' });
  });
});

describe('levelLabel', () => {
  it('capitalizes', () => expect(levelLabel('namespace')).toBe('Namespace'));
});

describe('auditAnswer', () => {
  it('reads a 503 as an audit not ready, with its reason', () => {
    const error = Object.assign(new Error('predictive audit: first pass not finished yet'), { response: { status: 503 } });
    expect(auditAnswer(error)).toEqual({ report: null, pending: 'predictive audit: first pass not finished yet' });
  });

  it('reads the status from code as well', () => {
    const error = Object.assign(new Error('not ready'), { code: 503 });
    expect(auditAnswer(error).pending).toBe('not ready');
  });

  it('rethrows any other error', () => {
    const error = Object.assign(new Error('boom'), { response: { status: 502 } });
    expect(() => auditAnswer(error)).toThrow('boom');
  });
});
