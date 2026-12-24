# Logs

The engine and the operator write their logs to the standard output. Read them with `kubectl`:

```bash
kubectl -n ruptura logs deploy/ruptura --tail=50
kubectl -n ruptura-system logs deploy/ruptura-operator --tail=50
```

## logging.level

**`logging.level` has no effect in 8.10.2.** The schema accepts `debug`, `info`, `warn` and `error`, but the engine writes the same lines with each: information, warnings and errors. In 8.11 it is either connected or removed: see the [roadmap](../community/roadmap.md).

| Question | Answer |
|---|---|
| What it does | Nothing in this release |
| Default | `info` |
| When to change it | Do not set it |
| Effect | The engine restarts, with the same log |

To read less, filter the output:

```bash
kubectl -n ruptura logs deploy/ruptura | grep -iE 'warn|error|unreachable' || echo "nothing to report"
```

## Lines worth knowing

| Line | Meaning |
|---|---|
| `failure modes active` | The engine watches the workloads. |
| `… unreachable (…), retrying quietly until it answers` | Prometheus stopped answering. The line is written once, not at each try. |
| `… reachable again after …` | It answers again. |
| `alert delivery failed` | Alertmanager did not accept the alerts. See [No alert](../troubleshoot/no-alert.md). |
| `reliability audit off` | The scope has no report. See [Report missing or empty](../troubleshoot/no-report.md). |

## Language of the report

`report.language` sets the language of the first page of the report: `en`, the default, or `fr`. The rest of the report, the consoles and the logs stay in English.

## Complete example

```yaml
apiVersion: ruptura.io/v1alpha1
kind: RupturaInstance
metadata:
  name: ruptura
  namespace: ruptura
spec:
  input:
    prometheus:
      url: http://prometheus-server.monitoring.svc
  report:
    language: fr
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts after a change of this setting. Its history stays.
