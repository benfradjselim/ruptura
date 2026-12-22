// The sections of the reliability audit page: ongoing failures, risks with a
// deadline, configuration findings, and what the audit sees.
import * as React from 'react';
import { AuditOngoing, AuditReport, AuditRisk } from '../types';
import { deadlineLabel, levelLabel } from '../util/audit';
import './plugin.css';

function Card({ title, note, children }: { title: string; note?: string; children: React.ReactNode }): JSX.Element {
  return (
    <section className="ruptura-card" aria-label={title}>
      <header className="ruptura-card__head">
        <h2>{title}</h2>
        {note && <span className="ruptura-muted">{note}</span>}
      </header>
      {children}
    </section>
  );
}

function Target({ level, target }: { level: string; target: string }): JSX.Element {
  return (
    <>
      <code className="ruptura-audit__target">{target}</code>
      <span className="ruptura-muted">{levelLabel(level)}</span>
    </>
  );
}

export function OngoingSection({ ongoing }: { ongoing: AuditOngoing[] }): JSX.Element {
  return (
    <Card title="Ongoing failures" note={ongoing.length === 0 ? 'None detected now.' : undefined}>
      {ongoing.length > 0 && (
        <table className="ruptura-list">
          <thead>
            <tr>
              <th>Target</th>
              <th>Failure</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {ongoing.map((o) => (
              <tr key={`${o.card}|${o.target}`} className="ruptura-list__static is-critical">
                <td data-label="Target">
                  <Target level={o.level} target={o.target} />
                </td>
                <td data-label="Failure">
                  {o.card}
                  {o.forgotten && <span className="ruptura-muted">Left alone for more than a day</span>}
                  {(o.evidence || []).map((e) => (
                    <span key={e} className="ruptura-muted">
                      {e}
                    </span>
                  ))}
                </td>
                <td data-label="Action">{o.action}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}

function Evidence({ risk }: { risk: AuditRisk }): JSX.Element | null {
  const items = (risk.evidence || []).filter((e) => e.value);
  if (items.length === 0 && !risk.history) return null;
  return (
    <details className="ruptura-audit__evidence">
      <summary>Evidence</summary>
      {risk.history && <span className="ruptura-muted">History behind it: {risk.history}</span>}
      {items.map((e) => (
        <span key={`${e.query}|${e.value}`} className="ruptura-muted">
          {e.query && <code>{e.query}</code>} {e.value}
        </span>
      ))}
    </details>
  );
}

export function RisksSection({ risks, now }: { risks: AuditRisk[]; now: number }): JSX.Element {
  return (
    <Card title="Risks with a deadline" note={risks.length === 0 ? 'None found.' : 'Computed on the data of this cluster.'}>
      {risks.length > 0 && (
        <table className="ruptura-list">
          <thead>
            <tr>
              <th>Deadline</th>
              <th>Target</th>
              <th>Risk</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {risks.map((r) => {
              const when = deadlineLabel(r, now);
              return (
                <tr key={`${r.id}|${r.target}`} className={`ruptura-list__static is-${r.severity === 'critical' ? 'critical' : 'degraded'}`}>
                  <td data-label="Deadline" className="ruptura-list__when">
                    <strong>{when.main}</strong>
                    {when.detail && <span className="ruptura-muted">{when.detail}</span>}
                    {r.confidence && <span className="ruptura-muted">Confidence {r.confidence}</span>}
                  </td>
                  <td data-label="Target">
                    <Target level={r.level} target={r.target} />
                  </td>
                  <td data-label="Risk">
                    <span className="ruptura-badge">{r.id}</span> {r.summary}
                    <Evidence risk={r} />
                  </td>
                  <td data-label="Action">{r.action}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </Card>
  );
}

export function FindingsSection({ findings }: { findings: AuditRisk[] }): JSX.Element {
  return (
    <Card title="Configuration findings" note={findings.length === 0 ? 'None found.' : 'No deadline: what the configuration allows.'}>
      {findings.length > 0 && (
        <table className="ruptura-list">
          <thead>
            <tr>
              <th>Target</th>
              <th>Finding</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {findings.map((f) => (
              <tr key={`${f.id}|${f.target}`} className="ruptura-list__static">
                <td data-label="Target">
                  <Target level={f.level} target={f.target} />
                </td>
                <td data-label="Finding">
                  <span className="ruptura-badge">{f.id}</span> {f.summary}
                  {f.exposed && f.exposed.length > 0 && <span className="ruptura-muted">Exposed first: {f.exposed.join(', ')}</span>}
                </td>
                <td data-label="Action">{f.action}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}

export function CoverageSection({ report }: { report: AuditReport }): JSX.Element {
  const { coverage, changes, outcomes } = report;
  return (
    <Card title="What the audit sees" note={coverage.calibration}>
      <dl className="ruptura-audit__facts">
        <dt>Platform</dt>
        <dd>
          {coverage.platform} {coverage.version}
          {coverage.nodes !== undefined && `, ${coverage.nodes} nodes`}
        </dd>
        {report.historyDepth && (
          <>
            <dt>History</dt>
            <dd>{report.historyDepth}</dd>
          </>
        )}
        {coverage.retention && (
          <>
            <dt>Retention</dt>
            <dd>{coverage.retention}</dd>
          </>
        )}
        <dt>Changes</dt>
        <dd>
          New {changes.new.length}, resolved {changes.resolved.length}, still open {changes.stillOpen.length}, deadline now estimated{' '}
          {changes.calibrated.length}
        </dd>
        <dt>Outcomes</dt>
        <dd>
          Predicted {outcomes.predicted}, late {outcomes.late || 0}, missed {outcomes.missed}, announced but not happened {outcomes.notHappened}
        </dd>
        {(coverage.notSeen || []).map((g) => (
          <React.Fragment key={g.what}>
            <dt>Not seen</dt>
            <dd>
              {g.what} <span className="ruptura-muted">{g.reason}</span>
            </dd>
          </React.Fragment>
        ))}
      </dl>
    </Card>
  );
}
