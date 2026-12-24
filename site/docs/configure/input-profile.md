# Input profile

`input.profile` chooses which metrics the engine reads in Prometheus, and so which failures it can name.

| Question | Answer |
|---|---|
| What it does | Sets the list of metrics to read. |
| Default | `standard` |
| When to change it | `minimal` when Prometheus is small or slow. `node` when you want the failures only a node agent can see. |
| Effect | More metrics means more failures named and more queries to Prometheus. |

| Value | Reads | Failures it adds |
|---|---|---|
| `minimal` | Memory, restarts, replicas, node conditions, autoscalers, quotas, Jobs and other object states | The core ones, memory forecasts included |
| `standard` | The same, plus CPU, memory requests, network and disk | Node filesystem or memory filling up, inodes, connection table, clock, TCP retransmits, ephemeral storage |
| `node` | The same, plus an agent on each node | Process IDs running out on a node or in a pod, and packets dropped by a network policy (OVN) |

`deep` is the former name of `node`. It still works in 8.10.2 and will be refused in 8.11: write `node`. `full` is in the schema but the operator refuses it.

The profile does not turn logs or traces on or off: the [OTLP receiver](../connect/otlp.md) always accepts them.

## The node agent

The `node` profile deploys the DaemonSet `<name>-agent`. It runs as root and reads files of the node, because process counts are not in Prometheus. A namespace with the Pod Security level `baseline` or `restricted` refuses it. Use this profile only if your security rules allow it.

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
    profile: minimal
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`. The engine restarts after a change of this setting. Its history stays.
