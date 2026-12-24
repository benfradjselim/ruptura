# Scope

`level.scope` chooses whether there is a [reliability audit](../reliability-audit.md) and what it covers. Two label filters choose which workloads are reported.

## level.scope

| Question | Answer |
|---|---|
| What it does | Sets what the audit covers. It does not change which failures are watched. |
| Default | `cluster` |
| When to change it | You want a report on some namespaces only, on the nodes only, or no report. |

| Value | Audit report | Failures in the API |
|---|---|---|
| `cluster` | The whole cluster | per workload |
| `node` | The nodes, and the workloads failing on them | per workload |
| `namespace` | The namespaces the filters select. Nothing on the nodes or the platform | per namespace |
| `workload` | None | per workload |
| `pod` | None | per pod |

`container`, `service`, `application` and `customResource` are in the schema but not ready: the operator refuses them, and the instance goes to phase `Failed`.

## level.namespaceSelector

| Question | Answer |
|---|---|
| What it does | Reports and alerts only on the namespaces that have these labels. |
| Default | None: every namespace |
| When to change it | Several teams share the cluster and you follow only some of them. |
| Effect | Failures of the nodes and of the whole cluster are hidden too. The audit uses this filter at `namespace` scope only. |

## level.selector

| Question | Answer |
|---|---|
| What it does | Reports and alerts only on the workloads that have these labels. |
| Default | None: every workload |
| When to change it | You follow one application and not its neighbours. |
| Effect | Failures of nodes, namespaces, quotas and other objects are still reported. The audit uses this filter at `namespace` scope only. |

## Complete example

This instance follows the namespaces labelled `ruptura.io/enabled=true` and reports on them only.

```bash
kubectl create namespace shop --dry-run=client -o yaml | kubectl apply -f -
kubectl label namespace shop ruptura.io/enabled=true --overwrite
```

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
  level:
    scope: namespace
    namespaceSelector:
      matchLabels: {ruptura.io/enabled: "true"}
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts after a change of this setting. Its history stays.
