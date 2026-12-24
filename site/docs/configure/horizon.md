# Horizon

`analysis.horizon` sets how long before a failure the workload is called `degraded`.

| Question | Answer |
|---|---|
| What it does | Under this time left, a memory forecast turns the workload `degraded`. |
| Default | `30m` |
| When to change it | Raise it when your team needs more than 30 minutes to act. Lower it when 30 minutes is too early to be useful. |
| Values | A duration such as `45m`, `1h` or `1h30m` |

## Effect

| Time left | What happens |
|---|---|
| Under 10 minutes | The failure is `critical`. This limit is fixed. |
| Under the horizon | The workload is `degraded`. |
| Up to 1 hour | The forecast is listed, even when the horizon is lower. |
| More than 1 hour | The forecast is listed only when the horizon is longer than that. |

So a horizon under one hour does not hide forecasts. Failures of nodes, quotas and other objects have their own horizon, which this setting does not change: see [Failure modes](../failures.md).

A longer horizon gives more time and less certain dates.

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
    horizon: 1h
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts after a change of this setting. Its history stays.
