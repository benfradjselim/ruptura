<script>
  // The first page of the reliability audit: what to do first, what happened,
  // what is coming, how good the forecasts are and what was not checked.
  import { forecastLabel, incidentLabel, moreIncidentsLabel, periodLabel, stateLabel, utcLabel } from '../util/audit.js'

  export let page
</script>

<section class="first" aria-label="First page">
  <header>
    <h2>{page.cluster}</h2>
    <small>{utcLabel(page.generatedAt)}, period covered {periodLabel(page.covered)}</small>
  </header>
  {#if page.scope}<p>Scope: {page.scope}</p>{/if}
  <p class="state {page.state}"><strong>{stateLabel(page.state)}</strong> {page.reason}</p>

  <h3>Do first</h3>
  {#if page.actions.length === 0}<p>Nothing.</p>{/if}
  <ol>
    {#each page.actions as a}
      <li>
        <strong>{a.target}</strong>{#if a.acknowledged}&nbsp;(already known){/if}: {a.problem}
        <small>Evidence: {a.evidence}</small>
        <small>Impact: {a.impact}</small>
        <span>Action: {a.action}</span>
        {#if a.command}<code>{a.command}</code>{/if}
      </li>
    {/each}
  </ol>
  {#if page.moreActions}<small>and {page.moreActions} more in the detail</small>{/if}
  {#if page.warnings}<p>Warnings without a date: {page.warnings}, see the detail.</p>{/if}
  {#if page.configuration}<p>Configuration: {page.configuration} point{page.configuration === 1 ? '' : 's'} to review, see the detail.</p>{/if}

  <h3>Incidents of the period</h3>
  {#if page.incidents.length === 0}<p>None.</p>{/if}
  <ul>
    {#each page.incidents as i}<li><strong>{i.target}</strong>: {incidentLabel(i)}</li>{/each}
  </ul>
  {#if page.moreIncidents}<small>{moreIncidentsLabel(page)}</small>{/if}

  <h3>Upcoming risks</h3>
  {#if page.upcoming.length === 0}<p>None.</p>{/if}
  <ul>
    {#each page.upcoming as r}
      <li><strong>{r.target}</strong>: {r.failure}, around {utcLabel(r.date)}, {r.confidence || 'unknown'} confidence</li>
    {/each}
  </ul>
  {#if page.moreUpcoming}<small>and {page.moreUpcoming} more in the detail</small>{/if}

  <h3>Forecast reliability</h3>
  <p>{forecastLabel(page.forecasts)}</p>

  <h3>Not checked</h3>
  {#if page.notChecked.length === 0}<p>None.</p>{/if}
  <ul>
    {#each page.notChecked as g}<li>{g.what}: {g.reason}</li>{/each}
  </ul>
  {#if page.moreNotChecked}<small>and {page.moreNotChecked} more in the detail</small>{/if}
  {#if page.outsideScope?.length}<p>Outside this scope: {page.outsideScope.join(', ')}</p>{/if}
</section>

<style>
  .first {
    display: flex; flex-direction: column; gap: 8px; padding: 20px;
    background: var(--surface); border: 1px solid var(--border-2);
    font-size: 13px; color: var(--text); overflow-wrap: anywhere;
  }
  h2 { font-size: 16px; font-weight: 700; margin: 0; }
  h3 { font-size: 13px; font-weight: 700; margin: 12px 0 0; }
  p  { margin: 0; }
  ol, ul { margin: 0; padding-left: 20px; }
  ol:empty, ul:empty { display: none; }
  li { margin-bottom: 8px; }
  li span, li code, small { display: block; }
  small { margin-top: 2px; font-size: 12px; color: var(--text-3); }
  code  { margin-top: 4px; font: 400 12px var(--font-mono); }
  .state { padding-left: 10px; border-left: 3px solid var(--border-2); }
  .state.critical { border-color: var(--red); }
  .state.watch    { border-color: var(--amber); }
</style>
