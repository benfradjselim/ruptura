# OpenTelemetry and remote write

The engine receives data the standard way, so an OpenTelemetry Collector or a Prometheus needs no special setting. The receiver is always on.

It does not replace [`input.prometheus.url`](prometheus.md): memory forecasts read your Prometheus.

| Protocol | Port | Setting of the sender |
|---|---|---|
| OTLP gRPC | 4317 | `otlp` exporter, `endpoint: <instance>.<namespace>.svc:4317` |
| OTLP HTTP, protobuf or JSON, gzip | 4318 | `otlphttp` exporter, `endpoint: http://<instance>.<namespace>.svc:4318` |
| Prometheus remote write 1.0 | 4318 | `remote_write: url: http://<instance>.<namespace>.svc:4318/api/v1/write` |

Above [`ingestRPS`](../configure/resources.md#limit-what-others-send), gRPC answers `RESOURCE_EXHAUSTED` and HTTP answers 429 with `Retry-After`. Exporters then try again.

## Turn on TLS

Without this block the receiver speaks plain text. With it, both ports use TLS, and the addresses above start with `https`.

| Setting | What it does | Default |
|---|---|---|
| `input.otlp.tls.cert`, `tls.key` | Certificate and key of the receiver. The key comes from a Secret. | None |
| `input.otlp.tls.clientCA` | Accepts only the senders that show a certificate signed by this authority | None: any sender |

Create the references first. The certificate must be valid for `ruptura.ruptura.svc`, and `ca.crt` is the authority that signs your senders:

```bash
kubectl -n ruptura create secret tls otlp-server --cert=tls.crt --key=tls.key
kubectl -n ruptura create configmap otel-ca --from-file=ca.crt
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
    otlp:
      tls:
        cert: {secretKeyRef: {name: otlp-server, key: tls.crt}}
        key: {secretKeyRef: {name: otlp-server, key: tls.key}}
        clientCA: {configMapKeyRef: {name: otel-ca, key: ca.crt}}
```
