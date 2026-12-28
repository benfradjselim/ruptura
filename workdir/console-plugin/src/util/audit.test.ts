import { AuditRisk } from '../types';
import { auditAnswer, deadlineLabel, forecastLabel, humanDuration, incidentLabel, levelLabel, moreIncidentsLabel, periodLabel, reportAnswer, stateLabel } from './audit';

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
    const error = Object.assign(new Error('reliability audit: first pass not finished yet'), { response: { status: 503 } });
    expect(auditAnswer(error)).toEqual({ report: null, pending: 'reliability audit: first pass not finished yet', noReport: null });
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

describe('first page labels', () => {
  it.each([
    ['36h0m0s', '36 hours'],
    ['169h30m0s', '7 days'],
    ['45m10s', '45 minutes'],
    ['0s', 'unknown'],
    ['nonsense', 'unknown'],
  ])('period %s is %s', (text, want) => {
    expect(periodLabel(text)).toBe(want);
  });

  it('names the state in plain words', () => expect(stateLabel('watch')).toBe('To watch'));

  it('counts the forecasts over their period', () => {
    expect(forecastLabel({ period: '48h0m0s', predicted: 3, missed: 1, falseAlerts: 0 }))
      .toBe('3 predicted / 0 late / 1 missed / 0 false alerts over 2 days; out of the score, 0 recurrences nobody announced');
  });

  it('counts a late failure apart and shows the recurrences next to the score', () => {
    expect(forecastLabel({ period: '48h0m0s', predicted: 0, late: 2, missed: 0, falseAlerts: 0, recurrences: 1 }))
      .toBe('0 predicted / 2 late / 0 missed / 0 false alerts over 2 days; out of the score, 1 recurrence nobody announced');
    expect(forecastLabel({ period: '48h0m0s', predicted: 0, missed: 0, falseAlerts: 0, recurrences: 3 }))
      .toBe('No score yet; out of the score, 3 recurrences nobody announced');
  });

  it('gives no score before the first result', () => {
    const none = { period: '48h0m0s', predicted: 0, missed: 0, falseAlerts: 0 };
    expect(forecastLabel({ ...none, since: '2026-12-18T11:00:00Z' })).toBe('No score yet, measuring since 2026-12-18 11:00 UTC');
    expect(forecastLabel(none)).toBe('No score yet');
  });

  it('tells the platform from the applications in the incidents not shown', () => {
    expect(moreIncidentsLabel({ moreIncidents: 190, moreIncidentsPlatform: 150 })).toBe('and 190 more in the detail: 150 platform, 40 applications');
    expect(moreIncidentsLabel({ moreIncidents: 3 })).toBe('and 3 more in the detail');
    expect(moreIncidentsLabel({ moreIncidents: 0, moreIncidentsPlatform: 0 })).toBe('');
  });

  it('gives a cause only when it is proven', () => {
    const incident = { target: 'shop/api', type: 'out of memory kill', count: 1, last: '2026-12-18T11:00:00Z', causeProven: false };
    expect(incidentLabel(incident)).toBe('out of memory kill, 1 time, last 2026-12-18 11:00 UTC, unknown cause')
    expect(incidentLabel({ ...incident, count: 4, cause: 'no memory left', causeProven: true }))
      .toBe('out of memory kill, 4 times, last 2026-12-18 11:00 UTC, proven cause: no memory left');
  });
});

describe('reportAnswer', () => {
  it('gives the reason the scope has no report', () => {
    const message = 'No audit report at workload scope. Set scope to namespace, node or cluster.';
    expect(reportAnswer({ scope: 'workload', message })).toEqual({ report: null, pending: null, noReport: message });
  });

  it('passes a report through', () => {
    const report = { id: 'initial' };
    expect(reportAnswer(report)).toEqual({ report, pending: null, noReport: null });
  });
});
