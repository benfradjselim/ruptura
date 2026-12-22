# Reliability audit

Every 15 minutes the engine audits the cluster and answers five questions, each with dated evidence:

1. What happened? The incidents of the period.
2. What is broken or badly configured?
3. Which risks are coming, and when?
4. What to do, and in which order?
5. What could not be checked?

It reads metrics, Kubernetes events and object configuration. It never reads Secrets and never changes the cluster: each action is a read-only `oc` command and a change for you to make.

## First page

The report opens with one page in plain words:

| Block | Content |
|---|---|
| State | `critical`: something is failing now, or is expected to fail within 24 hours. `watch`: an incident in the last 24 hours, something to correct, or essential data that cannot be read. `healthy` otherwise. |
| Do first | Up to five actions, with the evidence, the impact and what to do. Failures and dated risks with a proven impact come first, then the nearest deadline. |
| Incidents of the period | Past failures, repeated ones grouped with their count, and the cause when it is proven. |
| Upcoming risks | The failure expected, its date and the confidence. |
| Forecast reliability | Failures predicted, missed, and forecasts that did not happen. |
| Not checked | What Ruptura could not read, and why. |

An impact is shown only when it is proven by observed calls, a Service or a Route. Otherwise the page says it is not established.

## Read it

| Where | How |
|---|---|
| OpenShift console | **Observe > Reliability audit**, with the [console plugin](console-plugin.md) |
| Ruptura web console | The **Audit** page |
| API | `GET /api/v2/audit/report` (JSON) and `GET /api/v2/audit/report.md` (Markdown). `?lang=fr` gives the first page in French. |
| Cluster | `oc get rupturareports -n <instance namespace>`: an initial report, then daily and weekly ones. The newest 30 are kept. |
| AI assistant | `get_latest_report` and `list_findings` of the [MCP server](mcp.md) |

## Acknowledge an entry

When an entry is a choice you made, annotate the object with the reason:

```bash
oc -n shop annotate deployment/api ruptura.io/acknowledged="no limit on purpose"
```

The entry stays in the report and is still counted. It is marked as acknowledged and comes after the others in the actions. Annotating a namespace does not acknowledge its workloads.
