# RupturaInstance

A `RupturaInstance` declares what one engine watches and where its results go. Every field is optional.

```yaml
apiVersion: ruptura.io/v1alpha1
kind: RupturaInstance
metadata:
  name: shop
  namespace: ruptura-demo
spec:
  level:
    scope: cluster
    selector:
      matchLabels: {team: shop}
  input:
    profile: standard
    prometheus:
      url: http://prometheus-server.monitoring.svc
  analysis:
    sensitivity: balanced
    horizon: 30m
  alerting:
    channels:
      - name: cluster
        alertmanager:
          url: https://alertmanager-main.openshift-monitoring.svc:9094
          serviceAccountToken: true
  logging:
    level: info
```

| Field | Values | Default | Effect |
|---|---|---|---|
| `level.scope` | `cluster`, `node`, `namespace`, `workload`, `pod` | `cluster` | Whether there is a reliability audit and what it covers, see [Scope and profile](#scope-and-profile). It does not change which failures are watched. Other values in the schema are planned and refused for now. |
| `level.selector.matchLabels` | labels | none | Only workloads with these labels are reported and alerted. |
| `level.namespaceSelector.matchLabels` | labels | none | Only namespaces with these labels are reported and alerted, for example `ruptura.io/enabled: "true"` with `oc label namespace shop ruptura.io/enabled=true`. Empty watches every namespace. |
| `input.profile` | `minimal`, `standard`, `node` | `standard` | Which Prometheus metrics are read: `minimal` reads what the core forecasts need, `standard` adds CPU, network, disk and requests, `node` also deploys the node agent. `deep` is accepted as the former name of `node`. `full` is in the schema but refused. The profile does not turn logs or traces on or off: the OTLP receiver always accepts them. |
| `input.prometheus.url` | `http` or `https` URL | OpenShift: the cluster Thanos querier. Kubernetes: none | Prometheus compatible query endpoint. Without it only `crash_loop` is reported. |
| `analysis.sensitivity` | `conservative`, `balanced`, `aggressive` | `balanced` | How early forecasts warn. |
| `analysis.horizon` | duration | `30m` | How far ahead forecasts look. |
| `alerting.channels` | list | none | Where results are sent, see [Alerting](alerting.md). |
| `logging.level` | `debug`, `info`, `warn`, `error` | `info` | Engine log level. |
| `report.language` | `en`, `fr` | `en` | Language of the first page of the [reliability audit](reliability-audit.md). The technical detail and the labels of the consoles stay in English. |
| `image` | image reference | engine version of the operator | Engine image. |
| `storageSize` | quantity | `10Gi` | Size of the engine volume. |
| `storage.type` | `persistent`, `ephemeral` | `persistent` | `persistent` keeps history in a volume claim. `ephemeral` uses an emptyDir, for clusters without working storage; history is lost when the pod restarts. |
| `storage.size` | quantity | `storageSize` | Size of the volume, or the emptyDir limit. |
| `storage.storageClassName` | StorageClass name | cluster default | StorageClass of the volume claim. |
| `storage.onDelete` | `Retain`, `Delete` | `Retain` | What happens to the volume claim `<name>-data` when the instance is deleted. `Retain` keeps it with the history, and an instance of the same name uses it again. `Delete` removes it. |
| `output.ui.enabled` | `true`, `false` | `true` | Deploy the web console as `<name>-console`, with its Service and, on OpenShift, its Route. Sign in with the API key. |
| `output.ui.image` | image reference | console of the operator release | Console image. |
| `output.consolePlugin.enabled` | `true`, `false` | `false` | On OpenShift, show the failures in the OpenShift console, see [Console plugin](console-plugin.md). |
| `output.consolePlugin.image` | image reference | plugin of the operator release | Console plugin image. |
| `output.mcp.enabled` | `true`, `false` | `false` | Deploy the read-only [MCP server](mcp.md) for AI assistants as `<name>-mcp`, with a generated client token in the Secret `<name>-mcp-token`. |
| `apiKeyRef` | Secret name | generated | Secret holding the API key under `api-key`. |
| `resources` | requests and limits | 100m and 128Mi, 1 CPU and 512Mi | Engine resources. |

## Scope and profile

The profile chooses the data the engine reads. The scope chooses whether there is a [reliability audit](reliability-audit.md) and what it covers.

| `level.scope` | Audit | `/api/v2/failures` |
|---|---|---|
| `cluster` | Everything: nodes, control plane, platform and applications | per workload |
| `node` | State and risks of the nodes, and the workloads failing on them | per workload |
| `namespace` | The namespaces the instance follows (`level.namespaceSelector`, `level.selector`): workloads, quotas, LimitRanges, incidents and risks. Nothing on the nodes or the platform | per namespace |
| `workload` | None | per workload |
| `pod` | None | per pod |

Forecasts, alerts, the API, the consoles and the MCP server work at every scope. Without an audit, they answer `No audit report at workload scope. Set scope to namespace, node or cluster.` The reports made before a change of scope stay readable, with their date.

The report names its scope in the header and ends with one line on what is outside it. Its state is computed on the scope only.

## Changes planned in 8.11

These are decided but not in this release; the table above describes 8.10.2.

- `input.profile`: `minimal` reads metrics, Kubernetes events and configuration; `standard` adds logs; `deep` adds traces and profiling and belongs to the paid edition.
- `deep` is no longer accepted as a name for `node`: the open source operator refuses it with an explicit status condition.
- `full` is removed from the schema.
- The node agent is deployed when the `node` level is active, not by the profile.
- `level.scope` selects the failures that are watched; `/api/v2/failures` shows only the active levels.
- `input.logs`: a list of log sources, each with a `type` (`otlp`, `vector` or `json`) and its own service account.

## Prometheus with TLS and authentication

```yaml
spec:
  input:
    prometheus:
      url: https://prometheus.example.com:9090
      tls:
        ca: {configMapKeyRef: {name: prom-ca, key: ca.crt}}
        cert: {secretKeyRef: {name: prom-client, key: tls.crt}}
        key: {secretKeyRef: {name: prom-client, key: tls.key}}
        serverName: prometheus.example.com
      authorization:
        basicAuth:
          username: {secretKeyRef: {name: prom-basic, key: user}}
          password: {secretKeyRef: {name: prom-basic, key: pass}}
```

| Field | Effect |
|---|---|
| `tls.ca` | Extra CA trusted on top of the system and cluster CAs. |
| `tls.cert`, `tls.key` | Client certificate for mutual TLS. Both or neither. The key must come from a Secret. |
| `tls.serverName` | Name checked in the server certificate. |
| `authorization` | Exactly one of `bearerToken` (Secret), `basicAuth`, or `serviceAccountToken: true`. Without it no credential is sent. |

On OpenShift, without `input.prometheus`, the engine reads the cluster Thanos querier with its service account.

## OTLP receiver with TLS

```yaml
spec:
  input:
    otlp:
      tls:
        cert: {secretKeyRef: {name: otlp-server, key: tls.crt}}
        key: {secretKeyRef: {name: otlp-server, key: tls.key}}
        clientCA: {configMapKeyRef: {name: otel-ca, key: ca.crt}}
```

The engine receives data the standard way, so an OpenTelemetry Collector or a Prometheus needs no special setting:

| Protocol | Port | Collector or Prometheus setting |
|---|---|---|
| OTLP gRPC | 4317 | `otlp` exporter, `endpoint: <instance>.<namespace>.svc:4317` |
| OTLP HTTP, protobuf or JSON, gzip | 4318 | `otlphttp` exporter, `endpoint: https://<instance>.<namespace>.svc:4318` |
| Prometheus remote write 1.0 | 4318 | `remote_write: url: https://<instance>.<namespace>.svc:4318/api/v1/write` |

TLS applies to both ports. With `clientCA`, clients must present a certificate signed by it. Over the ingest rate (`RUPTURA_INGEST_RPS`), gRPC answers `RESOURCE_EXHAUSTED` and HTTP answers 429 with `Retry-After`, which exporters retry.

## Secrets and ConfigMaps

Each value comes from exactly one `secretKeyRef` or `configMapKeyRef` in the namespace of the instance. Private keys, tokens and passwords must come from a Secret.

- A malformed block is refused when you apply it.
- The operator then reads every reference and checks certificates and key pairs. A new instance with a missing or invalid reference deploys nothing and reports `Failed`. A running instance keeps its engine and reports `Degraded` until the reference is fixed.
- When a referenced Secret or ConfigMap changes, the engine restarts with the new values.

## Status

| Field | Meaning |
|---|---|
| `phase` | `Running`, `Failed` (nothing deployed) or `Degraded` (change not applied, engine kept), with the reason in `message` |
| `readyReplicas`, `availableReplicas` | Engine pods ready |
| `observedGeneration`, `lastReconcileTime` | Last spec handled |
