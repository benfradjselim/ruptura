// Shapes of the engine read API, as served under /api/v2.

export type FailureKind = 'predicted' | 'detected';

/** One failure the engine names, from GET /api/v2/failures. */
export interface Failure {
  level: string;
  target: string;
  /** namespace/Kind/name */
  workload: string;
  pod?: string;
  failureMode: string;
  kind: FailureKind;
  state: string;
  etaSeconds?: number;
  etaEarlySeconds?: number;
  etaLateSeconds?: number;
  confidence?: number;
  recommendedAction?: string;
  evidence?: string[];
  /** Workloads this failure can take down, as namespace/Kind/name. */
  affects?: string[];
}

/** One memory reading of a pod, as a share of its limit. */
export interface SeriesPoint {
  t: number;
  usage: number;
}

/** Memory readings of one pod, from GET /api/v2/failures/series. */
export interface PodSeries {
  pod: string;
  points: SeriesPoint[];
}

/** Response of GET /api/v2/failures/series?workload=... */
export interface FailureSeries {
  workload: string;
  pods: PodSeries[];
}

/** A workload reference parsed from namespace/Kind/name. */
export interface WorkloadRef {
  namespace: string;
  kind: string;
  name: string;
}

/** One pod of GET /api/v2/failures/closest: memory as a share of its limit. */
export interface ClosestPod {
  workload: string;
  /** namespace/pod */
  pod: string;
  usage: number;
  /** Change of usage per hour, as a share of the limit. */
  trendPerHour?: number;
}

/** What the plugin reads of GET /api/v2/health. */
export interface EngineHealth {
  version?: string;
  uptime_seconds?: number;
}

/** One query and the value it returned, as evidence of an audit entry. */
export interface AuditEvidence {
  query?: string;
  value: string;
}

export type AuditLevel = 'workload' | 'node' | 'namespace' | 'cluster';

/** A risk with a deadline, or a configuration finding (never a deadline). */
export interface AuditRisk {
  id: string;
  level: AuditLevel;
  target: string;
  card: string;
  severity: 'critical' | 'warning' | 'info';
  summary: string;
  deadline?: string;
  deadlineEarly?: string;
  deadlineLate?: string;
  confidence?: 'low' | 'medium' | 'high';
  calibration?: 'calibrating' | 'ready';
  readyAt?: string;
  history?: string;
  evidence?: AuditEvidence[];
  action: string;
  exposed?: string[];
}

/** A failure the engine detects now. */
export interface AuditOngoing {
  card: string;
  level: AuditLevel;
  target: string;
  kind: string;
  state?: string;
  action: string;
  evidence?: string[];
  impact?: string[];
  forgotten?: boolean;
}

export interface AuditCoverage {
  platform?: string;
  version?: string;
  nodes?: number;
  prometheus?: string;
  retention?: string;
  seen?: string[];
  notSeen?: { what: string; reason: string }[];
  calibratedPercent?: number;
  calibration?: string;
}

/** The first page of the report, in plain words. */
export interface AuditFirstPage {
  cluster: string;
  generatedAt: string;
  covered: string;
  /** Left out by an engine before 8.10.2. */
  scope?: string;
  outsideScope?: string[];
  state: 'critical' | 'watch' | 'healthy';
  reason: string;
  actions: {
    target: string;
    problem: string;
    evidence: string;
    impact: string;
    impactProven: boolean;
    action: string;
    command?: string;
    acknowledged?: boolean;
  }[];
  moreActions: number;
  /** Left out by an engine before 8.10.2. */
  warnings?: number;
  configuration?: number;
  incidents: { target: string; type: string; count: number; last: string; cause?: string; causeProven: boolean }[];
  moreIncidents: number;
  /** Left out by an engine before 8.10.2. */
  moreIncidentsPlatform?: number;
  upcoming: { target: string; failure: string; date: string; confidence: string }[];
  moreUpcoming: number;
  /** since is left out by an engine before 8.10.2. */
  forecasts: { since?: string; period: string; predicted: number; late?: number; missed: number; falseAlerts: number; recurrences?: number };
  notChecked: { what: string; reason: string }[];
  moreNotChecked: number;
}

/** GET /api/v2/audit/report through the plugin proxy. */
export interface AuditReport {
  id: string;
  type: 'initial' | 'daily' | 'weekly' | 'audit-pass';
  generatedAt: string;
  /** Left out by the proxy for a user limited to some namespaces. */
  firstPage?: AuditFirstPage;
  coverage: AuditCoverage;
  historyDepth?: string;
  ongoing: AuditOngoing[];
  risks: AuditRisk[];
  findings: AuditRisk[];
  changes: { previous?: string; new: string[]; resolved: string[]; stillOpen: string[]; calibrated: string[] };
  outcomes: { predicted: number; late?: number; missed: number; notHappened: number };
  /** Added by the proxy: cluster for a reader of every namespace, else namespaces. */
  scope?: 'cluster' | 'namespaces';
}
