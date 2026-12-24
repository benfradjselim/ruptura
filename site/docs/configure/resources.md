# Resources

`resources` sets the CPU and memory of the engine container.

| Setting | Default | When to change it |
|---|---|---|
| `resources.requests.cpu` | `100m` | The engine is slow because the node is busy |
| `resources.requests.memory` | `128Mi` | The engine always uses more than this |
| `resources.limits.cpu` | `1000m` | The engine is throttled |
| `resources.limits.memory` | `512Mi` | The engine is killed with `OOMKilled` |

## Effect

- The defaults apply only when you set neither requests nor limits. As soon as you set one of them, you get exactly what you wrote. Write all four.
- The console, the MCP server and the node agent have their own fixed resources. This setting does not change them.

## How much does it use?

The engine needs more memory when the cluster has more pods. Ask your Prometheus for the highest use of the last day, in bytes:

```bash
kubectl -n monitoring exec deploy/prometheus-server -c prometheus-server -- \
  wget -qO- 'http://localhost:9090/api/v1/query?query=max_over_time(container_memory_working_set_bytes{namespace="ruptura",container="ruptura"}[1d])'
```

Set the memory limit to about twice this number.

## Limit what others send

`ingestRPS` limits how many requests per second the [OTLP receiver](../connect/otlp.md) accepts, from 1 to 100000. The default is 1000. Above it, senders are asked to try again later. Lower it when a sender uses too much of the engine.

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
  resources:
    requests: {cpu: 200m, memory: 256Mi}
    limits: {cpu: "2", memory: 1Gi}
  ingestRPS: 500
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts after a change of this setting. Its history stays.
