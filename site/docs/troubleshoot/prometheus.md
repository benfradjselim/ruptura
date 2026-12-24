# Prometheus not found or refused

**Symptom:** only `crash_loop` is reported, or the report lists Prometheus under "Not checked".

The commands use an instance named `ruptura` in the namespace `ruptura`. On OpenShift, `oc` takes the same arguments as `kubectl`.

## Command to run

```bash
kubectl -n ruptura logs deploy/ruptura | grep -iE 'prometheus|unreachable|thanos' || echo "no line about Prometheus"
```

The engine writes one line when Prometheus stops answering, with the cause between brackets, and one when it answers again.

## Causes and solutions

| The line holds | Cause | Solution |
|---|---|---|
| `no such host` | The name of the Service or of the namespace is wrong | Correct `input.prometheus.url`, see [Find the address](../connect/prometheus.md#find-the-address) |
| `connection refused` | Wrong port, or Prometheus is not running | Add the port of the Service to the address |
| `context deadline exceeded` or `timeout` | A network policy blocks the engine, or Prometheus is too slow | Allow traffic from the namespace of the engine, or use the `minimal` [profile](../configure/input-profile.md) |
| `401` or `403` | Prometheus asks for a token or a password | Set `authorization`, see [TLS and authentication](../connect/prometheus.md#tls-and-authentication) |
| `certificate signed by unknown authority` | The certificate comes from a private authority | Set `tls.ca` |
| `certificate is valid for` another name | The address is not the name in the certificate | Set `tls.serverName` |
| `404` | The address misses a path, as with Mimir | Add the path, for example `/prometheus` |
| No line, and no address in the instance | `input.prometheus.url` is not set | Set it. On Kubernetes there is no default |

### Check the address from inside the cluster

Replace the address by yours:

```bash
kubectl -n ruptura run prometheus-check --rm -i --restart=Never --image=docker.io/curlimages/curl:8.11.1 -- \
  -sS -m 10 'http://prometheus-server.monitoring.svc/api/v1/query?query=count(kube_pod_info)'
```

### Correct the address

```bash
kubectl -n ruptura patch rupturainstance ruptura --type merge -p '{"spec":{"input":{"prometheus":{"url":"http://prometheus-server.monitoring.svc"}}}}'
```

### The instance is Failed or Degraded

Kubernetes refuses an address without `http://` or `https://` when you apply it. `kubectl` prints:

```text
spec.input.prometheus.url in body should match '^https?://.+'
```

The operator refuses a Secret or ConfigMap that is missing or has no such key. The instance is then `Failed`, and the message names it:

```bash
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.status.phase}: {.status.message}{"\n"}'
```
