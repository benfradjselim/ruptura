// Labels of the predictive audit page, written as the engine's Markdown export
// writes them, so both read the same.
import { AuditLevel, AuditReport, AuditRisk } from '../types';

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

/** The report, or the reason the engine gives while it is not ready. */
export interface AuditAnswer {
  report: AuditReport | null;
  pending: string | null;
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
    return { report: null, pending: error instanceof Error ? error.message : 'predictive audit not ready' };
  }
  throw error;
}
