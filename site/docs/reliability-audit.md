# Reliability audit

Every 15 minutes the engine audits what [`level.scope`](rupturainstance.md#scope-and-profile) covers, the whole cluster by default, and answers five questions, each with dated evidence:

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
| State | `critical`: something is failing now, or is expected to fail within 24 hours. `watch`: an incident in the last 24 hours, a risk or a warning, or essential data that cannot be read. `healthy` otherwise: the configuration alone never changes the state. |
| Do first | Only what is failing now and the risks with a date: up to five actions, with the evidence, the impact and what to do. Outages always come before degraded workloads. Then come entries with a proven impact, then the nearest deadline. One line counts the warnings without a date and one the configuration findings; the technical detail lists them. |
| Incidents of the period | Up to five past failures, grouped by workload and cause, the most serious first, then the most frequent, with the cause when it is proven. One line counts the others, applications and platform apart. |
| Upcoming risks | The failure expected, its date and the confidence. |
| Forecast reliability | Four numbers: failures predicted, late (announced, but they came after the announced window), missed, and false alerts. Next to them, out of the score, the recurrences of an open failure that nobody announced. Until a first forecast reaches its date: "no score yet", with the date the measure started. |
| Not checked | What Ruptura could not read, and why. |

Each workload has one number of stops in the whole report: the stops of its containers over the period covered. The time and the reason of the last one come from Kubernetes.

An impact is stated only with an observed or configured caller, a Route or an Ingress. A Service alone does not prove that anyone uses the workload: the page says `not established (exposed by Service X)`.

## Read it

| Where | How |
|---|---|
| OpenShift console | **Observe > Reliability audit**, with the [console plugin](console-plugin.md) |
| Ruptura web console | The **Audit** page |
| API | `GET /api/v2/audit/report` (JSON) and `GET /api/v2/audit/report.md` (Markdown). `?lang=fr` or `?lang=en` sets the language of the first page for one request. |
| Cluster | `oc get rupturareports -n <instance namespace>`: an initial report, then daily and weekly ones. The newest 30 are kept. |
| AI assistant | `get_latest_report` and `list_findings` of the [MCP server](mcp.md) |

## Language

The report is in English. To get the first page in French, set it in the instance:

```bash
oc -n <instance namespace> patch rupturainstance <name> --type merge -p '{"spec":{"report":{"language":"fr"}}}'
```

The engine restarts and the next report is in French. The technical detail and the labels of the consoles stay in English.

## Acknowledge an entry

When an entry is a choice you made, annotate the object with the reason:

```bash
oc -n shop annotate deployment/api ruptura.io/acknowledged="no limit on purpose"
```

The entry stays in the report and is still counted. It is marked as acknowledged and comes after the others in the actions. Annotating a namespace does not acknowledge its workloads.
