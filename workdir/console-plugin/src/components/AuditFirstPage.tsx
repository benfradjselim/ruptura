// The first page of the reliability audit: what to do first, what happened,
// what is coming, how good the forecasts are and what was not checked.
import * as React from 'react';
import { AuditFirstPage } from '../types';
import { forecastLabel, incidentLabel, moreIncidentsLabel, moreLabel, periodLabel, stateLabel, utcLabel } from '../util/audit';
import './plugin.css';
import './audit-page.css';

const STATE_BADGES: Record<AuditFirstPage['state'], string> = { critical: 'critical', watch: 'degraded', healthy: 'info' };

function More({ text }: { text: string }): JSX.Element | null {
  return text ? <p className="ruptura-muted">{text}</p> : null;
}

function Lines({ title, more, children }: { title: string; more: string; children: React.ReactNode[] }): JSX.Element {
  return (
    <>
      <h3>{title}</h3>
      {children.length === 0 ? <p>None.</p> : <ul>{children}</ul>}
      <More text={more} />
    </>
  );
}

function Actions({ page }: { page: AuditFirstPage }): JSX.Element {
  return (
    <>
      <h3>Do first</h3>
      {page.actions.length === 0 && <p>Nothing.</p>}
      <ol>
        {page.actions.map((a) => (
          <li key={`${a.target}|${a.problem}`}>
            <strong>{a.target}</strong>
            {a.acknowledged && ' (already known)'}: {a.problem}
            <span className="ruptura-muted">Evidence: {a.evidence}</span>
            <span className="ruptura-muted">Impact: {a.impact}</span>
            <span>Action: {a.action}</span>
            {a.command && <code>{a.command}</code>}
          </li>
        ))}
      </ol>
      <More text={moreLabel(page.moreActions)} />
      {!!page.warnings && <p>Warnings without a date: {page.warnings}, see the detail.</p>}
      {!!page.configuration && (
        <p>
          Configuration: {page.configuration} point{page.configuration === 1 ? '' : 's'} to review, see the detail.
        </p>
      )}
    </>
  );
}

export function FirstPageSection({ page }: { page: AuditFirstPage }): JSX.Element {
  return (
    <section className="ruptura-card ruptura-audit__page" aria-label="First page">
      <header className="ruptura-card__head">
        <h2>{page.cluster}</h2>
        <span className="ruptura-muted">
          {utcLabel(page.generatedAt)}, period covered {periodLabel(page.covered)}
        </span>
      </header>
      {page.scope && <p>Scope: {page.scope}</p>}
      <p>
        <span className={`ruptura-badge ruptura-badge--${STATE_BADGES[page.state]}`}>{stateLabel(page.state)}</span> {page.reason}
      </p>
      <Actions page={page} />
      <Lines title="Incidents of the period" more={moreIncidentsLabel(page)}>
        {page.incidents.map((i) => (
          <li key={`${i.target}|${i.type}|${i.cause || ''}`}>
            <strong>{i.target}</strong>: {incidentLabel(i)}
          </li>
        ))}
      </Lines>
      <Lines title="Upcoming risks" more={moreLabel(page.moreUpcoming)}>
        {page.upcoming.map((r) => (
          <li key={`${r.target}|${r.failure}`}>
            <strong>{r.target}</strong>: {r.failure}, around {utcLabel(r.date)}, {r.confidence || 'unknown'} confidence
          </li>
        ))}
      </Lines>
      <h3>Forecast reliability</h3>
      <p>{forecastLabel(page.forecasts)}</p>
      <Lines title="Not checked" more={moreLabel(page.moreNotChecked)}>
        {page.notChecked.map((g) => (
          <li key={`${g.what}|${g.reason}`}>
            {g.what}: {g.reason}
          </li>
        ))}
      </Lines>
      {page.outsideScope && page.outsideScope.length > 0 && <p>Outside this scope: {page.outsideScope.join(', ')}</p>}
    </section>
  );
}
