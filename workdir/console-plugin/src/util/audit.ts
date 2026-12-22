// Labels of the reliability audit page, written as the engine's Markdown export
// writes them, so both read the same.
import { AuditFirstPage, AuditLevel, AuditReport, AuditRisk } from '../types';

const MINUTE_MS = 60 * 1000;
const HOUR_MS = 60 * MINUTE_MS;
const DAYS_FROM_MS = 48 * HOUR_MS;
const HOURS_FROM_MS = 2 * HOUR_MS;

/** Days, hours or minutes, as audit.Human in the engine. */
export function humanDuration(ms: number): string {
  const d = Math.max(0, ms);
  if (d >= DAYS_FROM_MS) return `${Math.round(d / (24 * HOUR_MS))} days`;
  if (d >= HOURS_FROM_MS) return `${Math.round(d / HOUR_MS)} hours`;
  return `${Math.round(d / MINUTE_MS)} minutes`;
}

/** 2026-12-18 15:00 UTC */
export function utcLabel(iso: string): string {
  return `${iso.slice(0, 10)} ${iso.slice(11, 16)} UTC`;
}

export interface DeadlineLabel {
  main: string;
  detail: string;
}

/** When a risk is due, or when its deadline becomes available. */
export function deadlineLabel(risk: Pick<AuditRisk, 'deadline' | 'calibration' | 'readyAt'>, now: number): DeadlineLabel {
  if (risk.calibration === 'calibrating' && risk.readyAt) {
    return { main: 'calibrating', detail: `deadline in about ${humanDuration(Date.parse(risk.readyAt) - now)}` };
  }
  if (!risk.deadline) return { main: 'no deadline', detail: '' };
  const left = Date.parse(risk.deadline) - now;
  return { main: left > 0 ? `in ${humanDuration(left)}` : 'passed', detail: utcLabel(risk.deadline) };
}

export function levelLabel(level: AuditLevel | string): string {
  return level.charAt(0).toUpperCase() + level.slice(1);
}

const STATE_LABELS: Record<AuditFirstPage['state'], string> = { critical: 'Critical', watch: 'To watch', healthy: 'Healthy' };

/** Milliseconds of a duration the engine writes, such as 36h0m0s; 0 when unknown. */
export function durationMs(text: string): number {
  const match = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(text);
  if (!match) return 0;
  const [hours, minutes, seconds] = match.slice(1).map((n) => Number(n || 0));
  return hours * HOUR_MS + minutes * MINUTE_MS + seconds * 1000;
}

/** The period in plain words, or unknown. */
export function periodLabel(text: string): string {
  const ms = durationMs(text);
  return ms > 0 ? humanDuration(ms) : 'unknown';
}

export function stateLabel(state: AuditFirstPage['state']): string {
  return STATE_LABELS[state] || state;
}

/** The results of the forecasts, as the Markdown export writes them. */
export function forecastLabel(f: AuditFirstPage['forecasts']): string {
  // Reports stored by an engine before 8.10.2 count neither.
  const late = f.late || 0;
  const count = f.recurrences || 0;
  const recurrences = `; out of the score, ${count} recurrence${count === 1 ? '' : 's'} nobody announced`;
  if (f.predicted + late + f.missed + f.falseAlerts === 0) {
    const none = f.since ? `No score yet, measuring since ${utcLabel(f.since)}` : 'No score yet';
    return count > 0 ? none + recurrences : none;
  }
  return `${f.predicted} predicted / ${late} late / ${f.missed} missed / ${f.falseAlerts} false alerts over ${periodLabel(f.period)}${recurrences}`;
}

/** How many entries are not shown; empty when all are. */
export function moreLabel(count: number): string {
  return count > 0 ? `and ${count} more in the detail` : '';
}

/** What is not shown, the platform apart from the applications; empty when all is shown. */
export function moreIncidentsLabel(page: Pick<AuditFirstPage, 'moreIncidents' | 'moreIncidentsPlatform'>): string {
  if (!page.moreIncidents) return '';
  const more = `and ${page.moreIncidents} more in the detail`;
  // Reports stored by an engine before 8.10.2 do not have the split.
  if (page.moreIncidentsPlatform === undefined) return more;
  return `${more}: ${page.moreIncidentsPlatform} platform, ${page.moreIncidents - page.moreIncidentsPlatform} applications`;
}

/** What happened, how often, when last and why. */
export function incidentLabel(i: AuditFirstPage['incidents'][number]): string {
  const times = `${i.count} time${i.count === 1 ? '' : 's'}`;
  const cause = i.causeProven && i.cause ? `proven cause: ${i.cause}` : 'unknown cause';
  return `${i.type}, ${times}, last ${utcLabel(i.last)}, ${cause}`;
}

/** The report, or why there is none: not ready yet, or none at this scope. */
export interface AuditAnswer {
  report: AuditReport | null;
  pending: string | null;
  noReport: string | null;
}

/** Tells a report from the engine saying the scope of the instance has none. */
export function reportAnswer(data: unknown): AuditAnswer {
  const message = (data as { message?: string } | null)?.message;
  if (message) return { report: null, pending: null, noReport: message };
  return { report: data as AuditReport, pending: null, noReport: null };
}

const SERVICE_UNAVAILABLE = 503;

/**
 * Turns the error of a report read into an answer when the engine says the
 * audit is not ready (503); any other error is thrown again.
 */
export function auditAnswer(error: unknown): AuditAnswer {
  // The console HttpError carries the status as code and in response.
  const http = error as { code?: number; response?: { status?: number } } | null;
  const status = http?.response?.status ?? http?.code;
  if (status === SERVICE_UNAVAILABLE) {
    return { report: null, pending: error instanceof Error ? error.message : 'reliability audit not ready', noReport: null };
  }
  throw error;
}
