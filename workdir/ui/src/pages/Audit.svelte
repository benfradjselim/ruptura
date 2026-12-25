<script>
  // Reliability audit: the latest report of the engine, read only, with the
  // Markdown export.
  import { onMount, onDestroy } from 'svelte'
  import AuditFirstPage from '../lib/components/AuditFirstPage.svelte'
  import { api } from '../lib/api.js'
  import { deadlineLabel, levelLabel, noReportMessage, pendingReason, utcLabel } from '../lib/util/audit.js'

  const REFRESH_MS = 30_000

  let report    = null
  let pending   = null
  let noReport  = null
  let error     = null
  let loading   = true
  let exportErr = null
  let now       = Date.now()
  let interval

  async function load() {
    try {
      const answer = await api.auditReport()
      noReport = noReportMessage(answer)
      report   = noReport ? null : answer
      pending  = null
      error    = null
    } catch (e) {
      pending = pendingReason(e)
      error   = pending ? null : e.message
    } finally {
      now     = Date.now()
      loading = false
    }
  }

  async function exportMarkdown() {
    try {
      const text = await api.auditMarkdown()
      const url = URL.createObjectURL(new Blob([text], { type: 'text/markdown' }))
      const link = Object.assign(document.createElement('a'), { href: url, download: 'ruptura-audit.md' })
      link.click()
      URL.revokeObjectURL(url)
      exportErr = null
    } catch (e) {
      exportErr = e.message
    }
  }

  onMount(() => {
    load()
    interval = setInterval(load, REFRESH_MS)
  })
  onDestroy(() => clearInterval(interval))

  $: calibrating = report ? report.risks.filter(r => r.calibration === 'calibrating').length : 0
</script>

<div class="audit-page">
  <div class="page-header">
    <div>
      <h1>Reliability audit</h1>
      <span class="subtitle">What happened, what is failing or badly configured, what is coming and when, and what to do first.</span>
    </div>
    {#if report}
      <div class="header-end">
        <span class="meta">{report.type} report of {utcLabel(report.generatedAt)}</span>
        <button class="export" on:click={exportMarkdown}>Export Markdown</button>
      </div>
    {/if}
  </div>

  {#if exportErr}<p class="page-error">Export failed: {exportErr}</p>{/if}

  {#if loading}
    <div class="loading"><div class="spinner"></div><p>Reading the audit report…</p></div>
  {:else if error}
    <div class="page-error">
      <p>⚠ {error}</p>
      <button on:click={load}>Retry</button>
    </div>
  {:else if noReport}
    <p class="notice">{noReport}</p>
  {:else if pending}
    <p class="notice">{pending}. The first report is written a few minutes after the engine starts.</p>
  {:else if report}
    {#if report.firstPage}<AuditFirstPage page={report.firstPage} />{/if}
    <div class="stats">
      <div class="stat" class:crit={report.ongoing.length > 0}><strong>{report.ongoing.length}</strong><span>Ongoing</span></div>
      <div class="stat"><strong>{report.risks.length - calibrating}</strong><span>Risks with a deadline</span></div>
      <div class="stat"><strong>{calibrating}</strong><span>Calibrating</span></div>
      <div class="stat"><strong>{report.findings.length}</strong><span>Findings</span></div>
    </div>

    <section class="panel">
      <h2 class="panel-title">Ongoing failures</h2>
      {#if report.ongoing.length === 0}
        <p class="panel-desc">None detected now.</p>
      {:else}
        <table>
          <thead><tr><th>Target</th><th>Failure</th><th>Action</th></tr></thead>
          <tbody>
            {#each report.ongoing as o (o.card + '|' + o.target)}
              <tr class="crit">
                <td data-label="Target"><code>{o.target}</code><small>{levelLabel(o.level)}</small></td>
                <td data-label="Failure">
                  {o.card}
                  {#if o.forgotten}<small>Left alone for more than a day</small>{/if}
                  {#each o.evidence || [] as e}<small>{e}</small>{/each}
                </td>
                <td data-label="Action">{o.action}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </section>

    <section class="panel">
      <h2 class="panel-title">Risks with a deadline</h2>
      {#if report.risks.length === 0}
        <p class="panel-desc">None found.</p>
      {:else}
        <p class="panel-desc">Computed on the data of this cluster.</p>
        <table>
          <thead><tr><th>Deadline</th><th>Target</th><th>Risk</th><th>Action</th></tr></thead>
          <tbody>
            {#each report.risks as r (r.id + '|' + r.target)}
              {@const when = deadlineLabel(r, now)}
              <tr class:crit={r.severity === 'critical'} class:warn={r.severity !== 'critical'}>
                <td data-label="Deadline" class="when">
                  <strong>{when.main}</strong>
                  {#if when.detail}<small>{when.detail}</small>{/if}
                  {#if r.confidence}<small>Confidence {r.confidence}</small>{/if}
                </td>
                <td data-label="Target"><code>{r.target}</code><small>{levelLabel(r.level)}</small></td>
                <td data-label="Risk">
                  <span class="id">{r.id}</span> {r.summary}
                  {#if r.history || (r.evidence || []).some(e => e.value)}
                    <details>
                      <summary>Evidence</summary>
                      {#if r.history}<small>History behind it: {r.history}</small>{/if}
                      {#each (r.evidence || []).filter(e => e.value) as e}
                        <small>{#if e.query}<code>{e.query}</code> {/if}{e.value}</small>
                      {/each}
                    </details>
                  {/if}
                </td>
                <td data-label="Action">{r.action}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </section>

    <section class="panel">
      <h2 class="panel-title">Configuration findings</h2>
      {#if report.findings.length === 0}
        <p class="panel-desc">None found.</p>
      {:else}
        <p class="panel-desc">No deadline: what the configuration allows.</p>
        <table>
          <thead><tr><th>Target</th><th>Finding</th><th>Action</th></tr></thead>
          <tbody>
            {#each report.findings as f (f.id + '|' + f.target)}
              <tr>
                <td data-label="Target"><code>{f.target}</code><small>{levelLabel(f.level)}</small></td>
                <td data-label="Finding">
                  <span class="id">{f.id}</span> {f.summary}
                  {#if f.exposed?.length}<small>Exposed first: {f.exposed.join(', ')}</small>{/if}
                </td>
                <td data-label="Action">{f.action}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </section>

    <section class="panel">
      <h2 class="panel-title">What the audit sees</h2>
      <p class="panel-desc">{report.coverage.calibration}</p>
      <dl>
        <dt>Platform</dt>
        <dd>{report.coverage.platform} {report.coverage.version || ''}, {report.coverage.nodes} nodes</dd>
        <dt>Prometheus</dt>
        <dd>{report.coverage.prometheus || 'none'}, retention {report.coverage.retention || 'unknown'}, history {report.historyDepth}</dd>
        <dt>Changes</dt>
        <dd>New {report.changes.new.length}, resolved {report.changes.resolved.length}, still open {report.changes.stillOpen.length}, deadline now estimated {report.changes.calibrated.length}</dd>
        <dt>Outcomes</dt>
        <dd>Predicted {report.outcomes.predicted}, missed {report.outcomes.missed}, announced but not happened {report.outcomes.notHappened}</dd>
        {#each report.coverage.notSeen || [] as g}
          <dt>Not seen</dt>
          <dd>{g.what} <small>{g.reason}</small></dd>
        {/each}
      </dl>
    </section>
  {/if}
</div>

<style>
  .audit-page {
    padding: 32px var(--margin, 24px);
    max-width: var(--maxw, 1280px);
    margin: 0 auto;
    display: flex;
    flex-direction: column;
    gap: 32px;
  }

  .page-header { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-end; gap: 12px; }
  h1           { font-size: 22px; font-weight: 800; color: var(--text); letter-spacing: -0.02em; margin: 0 0 4px; }
  .subtitle    { font-size: 12px; color: var(--text-3); }
  .header-end  { display: flex; align-items: center; gap: 12px; }
  .meta        { font: 400 12px var(--font-mono); color: var(--text-3); }
  .export {
    background: none; border: 1px solid var(--border-2); color: var(--text-2);
    padding: 4px 10px; font: 500 12px var(--font-mono); text-transform: uppercase; cursor: pointer;
  }
  .export:hover { color: var(--text); }
  .export:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }

  .loading {
    display: flex; flex-direction: column; align-items: center; gap: 12px;
    padding: 64px 0; color: var(--text-3); font-size: 13px;
  }
  .spinner {
    width: 20px; height: 20px; border-radius: 50%;
    border: 2px solid var(--border-2);
    border-top-color: var(--accent);
    animation: spin 0.7s linear infinite;
  }
  @keyframes spin { to { transform: rotate(360deg); } }

  .page-error {
    padding: 24px; background: var(--red-dim); border: 1px solid var(--red);
    border-radius: 4px; color: var(--red); font-size: 12px;
    display: flex; align-items: center; gap: 16px; margin: 0;
  }
  .page-error button {
    background: transparent; border: 1px solid var(--red); color: var(--red);
    padding: 4px 10px; border-radius: 3px; cursor: pointer; font-size: 11px;
  }
  .notice {
    margin: 0; padding: 16px; font-size: 13px; color: var(--text-2);
    background: var(--accent-dim); border: 1px solid var(--border-2);
  }

  .stats { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; }
  .stat {
    display: flex; flex-direction: column; gap: 2px; padding: 14px 16px;
    background: var(--surface); border: 1px solid var(--border-2);
  }
  .stat strong { font: 700 24px var(--font-mono); color: var(--text); }
  .stat span   { font-size: 11px; color: var(--text-3); text-transform: uppercase; letter-spacing: 0.05em; }
  .stat.crit strong { color: var(--red); }

  .panel       { display: flex; flex-direction: column; gap: 12px; }
  .panel-title { font-size: 13px; font-weight: 700; color: var(--text); letter-spacing: -0.01em; margin: 0; }
  .panel-desc  { font-size: 11px; color: var(--text-3); margin: 0; }

  table { width: 100%; border-collapse: collapse; font-size: 13px; }
  th {
    padding: 8px 12px; text-align: left; font: 500 11px var(--font-mono);
    text-transform: uppercase; letter-spacing: 0.06em; color: var(--text-3);
    border-bottom: 1px solid var(--border-2);
  }
  td { padding: 10px 12px; vertical-align: top; color: var(--text); border-bottom: 1px solid var(--border); }
  td:first-child { box-shadow: inset 3px 0 0 var(--border-2); }
  tr.crit td:first-child { box-shadow: inset 3px 0 0 var(--red); }
  tr.warn td:first-child { box-shadow: inset 3px 0 0 var(--amber); }
  td.when { white-space: nowrap; }
  small   { display: block; margin-top: 2px; font-size: 11px; color: var(--text-3); overflow-wrap: anywhere; }
  code    { font: 400 12px var(--font-mono); overflow-wrap: anywhere; }
  .id     { font: 600 11px var(--font-mono); color: var(--accent); }
  details { margin-top: 6px; }
  summary { cursor: pointer; font-size: 11px; color: var(--accent); }

  dl { display: grid; grid-template-columns: max-content 1fr; gap: 8px 16px; margin: 0; font-size: 13px; }
  dt { color: var(--text-3); font-weight: 600; }
  dd { margin: 0; color: var(--text); overflow-wrap: anywhere; }

  @media (max-width: 760px) {
    .audit-page { padding: 20px 16px; gap: 24px; }
    .stats { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    thead { display: none; }
    tr, td { display: block; }
    td { border-bottom: 0; padding: 4px 12px; }
    tr { padding: 8px 0; border-bottom: 1px solid var(--border); }
    td.when { white-space: normal; }
    dl { grid-template-columns: 1fr; }
  }
</style>
