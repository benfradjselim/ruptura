# Storage

The engine keeps its history in one volume: measures, past failures and forecast results.

| Setting | What it does | Default | When to change it |
|---|---|---|---|
| `storage.type` | `persistent` uses a volume claim, `ephemeral` a temporary volume | `persistent` | `ephemeral` for a test, or when the cluster has no storage |
| `storage.size` | Size of the volume | `10Gi` | Your storage needs another size |
| `storage.storageClassName` | StorageClass of the claim | The default one of the cluster | The default one is slow, or there is none |
| `storage.onDelete` | What happens to the claim when you delete the instance: `Retain` keeps it, `Delete` removes it | `Retain` | `Delete` for a test |

## Effect

- With `ephemeral`, the history is lost each time the pod restarts. Forecasts then need 10 minutes of new measures.
- With `Retain`, an instance created again with the same name and namespace uses the same history.
- Kubernetes refuses to shrink a claim or to change its StorageClass. It can grow one only when the StorageClass allows it. Choose both before the first install.
- `storageSize` is the former name of `storage.size`. When both are set, `storage.size` wins.
- `replicas` accepts only `1`: one engine writes to the volume.

## Complete example: persistent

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
  storage:
    type: persistent
    size: 10Gi
    onDelete: Retain
```

## Complete example: temporary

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
  storage:
    type: ephemeral
    size: 2Gi
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts.
