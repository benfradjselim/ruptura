# SLO target

`analysis.sloTarget` is the availability you aim for, in percent. Only one failure uses it: `error-budget-burn`, raised when requests fail fast enough to use up the errors this target allows.

| Question | Answer |
|---|---|
| What it does | Sets the share of requests that may fail: `99.9` allows 0.1%. |
| Default | `99.9` |
| When to change it | Your service promises another number. |
| Values | More than 0 and less than 100, in quotes: `"99.5"` |
| Effect | A higher target raises the failure with fewer errors. |

## What it needs

It works only when Prometheus holds the service graph metrics of an OpenTelemetry Collector (`servicegraph` connector) or of Tempo: `traces_service_graph_request_total` and `traces_service_graph_request_failed_total`. Without them, the setting changes nothing. It is one target for the whole instance, not one per service.

This command says whether your Prometheus has them. An empty `result` means no:

```bash
kubectl -n monitoring exec deploy/prometheus-server -c prometheus-server -- \
  wget -qO- 'http://localhost:9090/api/v1/query?query=count(traces_service_graph_request_total)'
```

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
    sloTarget: "99.5"
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts after a change of this setting. Its history stays.
