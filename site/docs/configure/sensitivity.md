# Sensitivity

**`analysis.sensitivity` has no effect in 8.10.2.** The schema accepts `conservative`, `balanced` and `aggressive`, but the engine does not read the value: the three give the same forecasts and the same alerts. In 8.11 it is either connected or removed: see the [roadmap](../community/roadmap.md).

| Question | Answer |
|---|---|
| What it does | Nothing in this release |
| Default | `balanced` |
| When to change it | Do not set it |
| Effect | The engine restarts, with the same behaviour |

## What to use instead

| You want | Use |
|---|---|
| A workload to turn `degraded` earlier or later | [`analysis.horizon`](horizon.md) |
| Fewer workloads reported | [`level.selector` or `level.namespaceSelector`](scope.md) |
| Forecasts for pods without a memory limit | `analysis.defaultMemoryLimits`, below |
| Fewer notifications | Routes and silences of [Alertmanager](../alerting.md) |

## Pods without a memory limit

Kubernetes sets no ceiling for these pods, so the engine compares them with their usual level. It reports `memory_beyond_usual`, never an OOM kill.

| Setting | What it does | Default | When to change it |
|---|---|---|---|
| `analysis.defaultMemoryLimits` | Sets the usual level per namespace, for example `512Mi` | None | You know what is normal in a namespace |
| `analysis.inferMemoryCeilings` | Uses the 7-day 99th percentile plus 20% when no level is set | `true` | Set `false` when the use of memory changes every week |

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
  analysis:
    defaultMemoryLimits:
      shop: 512Mi
    inferMemoryCeilings: false
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts after a change of this setting. Its history stays.
