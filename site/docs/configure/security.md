# Security

## What the engine may do

- It reads objects, events and metrics. It never changes your workloads and never reads your Secrets.
- Its container runs without root, without Linux capabilities and with a read-only root filesystem. No setting is needed. It fits the Pod Security level `restricted`.
- The [`node` profile](input-profile.md#the-node-agent) is the exception: its agent runs as root.
- The engine and the console have no public address on Kubernetes. On OpenShift, the operator creates a Route for each.

## The API key

| Question | Answer |
|---|---|
| What it does | `apiKeyRef` names a Secret of yours that holds the API key, under the key `api-key`. |
| Default | The operator creates a random key in the Secret `<name>-api-key`. |
| When to change it | Your keys come from a vault, or you want to choose when they change. |
| Effect | The engine, the console plugin and the MCP server use your key. |

Create the Secret first. Without it, or without the key `api-key` in it, the engine starts but answers `503` to every API call: see [Pod in error](../troubleshoot/pod-error.md#the-pod-runs-but-the-api-answers-503).

```bash
kubectl -n ruptura create secret generic ruptura-key --from-literal=api-key="$(openssl rand -hex 32)"
```

## Complete example: your own API key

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
  apiKeyRef: ruptura-key
```

Save the example as `ruptura.yaml` and run `kubectl apply -f ruptura.yaml`.

To change the key later, change the Secret, then restart the engine, which reads the key when it starts:

```bash
kubectl -n ruptura rollout restart deploy/ruptura
kubectl -n ruptura rollout status deploy/ruptura --timeout=5m
```

## Encrypted connections

| Connection | Where |
|---|---|
| Engine to Prometheus: TLS, client certificate, token or password | [Prometheus](../connect/prometheus.md#tls-and-authentication) |
| Your collectors to the engine: TLS and client certificates | [OpenTelemetry](../connect/otlp.md#turn-on-tls) |

Certificates, keys, tokens and passwords come from Secrets in the namespace of the instance. Never write them in the instance.

## Edition

`edition` accepts `community` and `autopilot`. Keep `community`, the default. `autopilot` does not install [Autopilot](../open-source-and-autopilot.md): the engine only reports another edition and opens two action routes in its API.
