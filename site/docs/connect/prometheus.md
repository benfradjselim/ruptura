# Prometheus

Ruptura makes its forecasts from the metrics in your Prometheus. Any server with the Prometheus query API works: Prometheus, Thanos Querier, Mimir or VictoriaMetrics.

## input.prometheus.url

| Question | Answer |
|---|---|
| What it does | Gives the address the engine sends its queries to. |
| Default on OpenShift | The Thanos querier of the cluster, read with the service account of the engine. Set nothing. |
| Default on Kubernetes | None. **Only `crash_loop` is then reported**: always set it. |
| Values | An `http` or `https` address |

What Prometheus must hold:

- the metrics of the containers (cAdvisor), for memory and CPU;
- kube-state-metrics, for limits, replicas and object states;
- node-exporter, for the failures of the nodes.

The Prometheus of the [installation](../install.md#1-prometheus) has the three.

## Find the address

```bash
kubectl get services --all-namespaces | grep -iE 'prometheus|thanos|mimir|victoria'
```

The address is `http://<service>.<namespace>.svc`, with `:<port>` when the port is not 80. Check that it answers from inside the cluster:

```bash
kubectl -n ruptura run prometheus-check --rm -i --restart=Never --image=docker.io/curlimages/curl:8.11.1 -- \
  -sS -m 10 'http://prometheus-server.monitoring.svc/api/v1/query?query=count(kube_pod_info)'
```

The answer holds `"status":"success"` and a number. An empty `result` means that this Prometheus does not read kube-state-metrics.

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
```

## TLS and authentication

| Setting | What it does | Default |
|---|---|---|
| `tls.ca` | Trusts one more authority, on top of those of the system and the cluster | None |
| `tls.cert`, `tls.key` | Client certificate. Set both or neither. The key comes from a Secret. | None |
| `tls.serverName` | Name to check in the certificate of the server | The host of `url` |
| `authorization` | One of `bearerToken`, `basicAuth`, or `serviceAccountToken: true` | None: no credential is sent |

Each value comes from a Secret or a ConfigMap in the namespace of the instance. When it changes, the engine restarts with the new one. When it is missing or wrong, a new instance goes to `Failed`; a running one keeps its engine and goes to `Degraded`.

### Complete example: private authority and password

Create the references first, with your own files and values. `ca.crt` is the certificate of your authority:

```bash
kubectl -n ruptura create configmap prom-ca --from-file=ca.crt
kubectl -n ruptura create secret generic prom-basic --from-literal=user=ruptura --from-literal=pass="$PROMETHEUS_PASSWORD"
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
      url: https://prometheus.example.com:9090
      tls:
        ca: {configMapKeyRef: {name: prom-ca, key: ca.crt}}
        serverName: prometheus.example.com
      authorization:
        basicAuth:
          username: {secretKeyRef: {name: prom-basic, key: user}}
          password: {secretKeyRef: {name: prom-basic, key: pass}}
```

### Complete example: token

```bash
kubectl -n ruptura create secret generic prom-token --from-literal=token="$PROMETHEUS_TOKEN"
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
      url: https://prometheus.example.com:9090
      authorization:
        bearerToken:
          secretKeyRef: {name: prom-token, key: token}
```

If it does not work, see [Prometheus not found or refused](../troubleshoot/prometheus.md).
