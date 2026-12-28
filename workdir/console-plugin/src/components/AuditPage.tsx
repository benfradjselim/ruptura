// Observe > Reliability audit: the latest audit report of the engine, read
// only, limited by the plugin proxy to the namespaces the user may see.
import * as React from 'react';
import { fetchAudit, usePolling } from '../api';
import { ageLabel } from '../util/horizon';
import { utcLabel } from '../util/audit';
import { CoverageSection, FindingsSection, OngoingSection, RisksSection } from './AuditSections';
import { FirstPageSection } from './AuditFirstPage';
import { Banner, Loading, Stat } from './ui';
import './plugin.css';

export default function AuditPage(): JSX.Element {
  const { data, error, loaded, readAt } = usePolling(fetchAudit, []);
  const now = Date.now();
  const report = data?.report || null;
  const calibrating = report ? report.risks.filter((r) => r.calibration === 'calibrating').length : 0;

  return (
    <div className="ruptura-page">
      <header className="ruptura-header">
        <div className="ruptura-header__text">
          <h1 className="ruptura-header__title">Reliability audit</h1>
          <p className="ruptura-header__lead">What happened, what is failing or badly configured, what is coming and when, and what to do first.</p>
        </div>
        <p className="ruptura-header__meta">
          {report && <span>{`${report.type} report of ${utcLabel(report.generatedAt)}`}</span>}
          {readAt > 0 && <span>Updated {ageLabel(readAt, now)}</span>}
        </p>
      </header>

      <div className="ruptura-body">
        {error && <Banner variant="danger" title="Ruptura engine unreachable">{error}</Banner>}
        {data?.pending && (
          <Banner variant="info" title="No report yet">
            {data.pending}. The first report is written a few minutes after the engine starts.
          </Banner>
        )}
        {data?.noReport && (
          <Banner variant="info" title="No report at this scope">
            {data.noReport}
          </Banner>
        )}
        {report?.scope === 'namespaces' && (
          <Banner variant="info" title="Limited to your projects">
            The first page, node and cluster entries (except PodDisruptionBudgets in your projects), and changes resolved since the last report, are shown only to users who may list pods in every namespace.
          </Banner>
        )}
        {!loaded && <Loading label="Reading the audit report" />}

        {report && (
          <>
            {report.firstPage && <FirstPageSection page={report.firstPage} />}
            <div className="ruptura-stats">
              <Stat label="Ongoing" value={report.ongoing.length} tone={report.ongoing.length > 0 ? 'critical' : 'quiet'} />
              <Stat label="Risks with a deadline" value={report.risks.length - calibrating} />
              <Stat label="Calibrating" value={calibrating} />
              <Stat label="Findings" value={report.findings.length} />
            </div>
            <OngoingSection ongoing={report.ongoing} />
            <RisksSection risks={report.risks} now={now} />
            <FindingsSection findings={report.findings} />
            <CoverageSection report={report} />
          </>
        )}
      </div>
    </div>
  );
}
