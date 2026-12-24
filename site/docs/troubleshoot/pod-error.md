# Pod in error

**Symptom:** the instance does not reach `Running`, or the engine pod restarts.

The commands use an instance named `ruptura` in the namespace `ruptura`. On OpenShift, `oc` takes the same arguments as `kubectl`.

## Command to run

```bash
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.status.phase}: {.status.message}{"\n"}'
kubectl -n ruptura get pods
```

The operator puts the cause Kubernetes gives in the message.

## Causes and solutions

| The message starts with | Cause | Solution |
|---|---|---|
| `engine container ImagePullBackOff` or `ErrImagePull` | The node cannot download the image | Check `spec.image` and the access to the registry. Without internet, see [Disconnected install](../install-disconnected.md) |
| `engine container CrashLoopBackOff` | The engine stops at start. The message ends with its last line | Read the log, below |
| `engine container OOMKilled` | The memory limit is too low for this cluster | Raise `resources.limits.memory`, see [Resources](../configure/resources.md) |
| `engine pod cannot be scheduled` and `Insufficient cpu` or `Insufficient memory` | No node has enough CPU or memory | Lower `resources.requests`, or add a node |
| `engine pod cannot be scheduled` and `unbound immediate PersistentVolumeClaims` | No StorageClass, or one that cannot create the volume. `kubectl -n ruptura describe pvc ruptura-data` gives the reason | Set `storage.storageClassName`, or `storage.type: ephemeral`, see [Storage](../configure/storage.md) |
| `engine pod not created` | A quota or a security rule refuses the pod | The message gives the rule |
| `volume claim ruptura-data is Pending`, and no engine pod | The same, when the StorageClass creates the volume only for a pod: the claim waits for a pod that is refused | `kubectl -n ruptura get events` names the rule, see below |
| `change not applied, the running engine is kept` | The new version of the instance names something missing | Correct what the message names |

When the phase is `Failed`, the operator refused the instance and deployed nothing. The message lists every value to correct, for example `level.scope: "container" is not available in this version`. See [Status of the options](../configure/options-status.md).

### The pod runs but the API answers 503

The instance is `Running`, but every call to the API, and so the console, fails. Call the API once:

```bash
kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null &
sleep 3
curl -s http://localhost:18080/api/v2/failures
kill %1
```

It answers:

```json
{"error":"RUPTURA_API_KEY is not configured — set it via env or --api-key flag"}
```

The Secret named in `apiKeyRef` is missing, or has no key `api-key`. The engine then refuses every call rather than open the API without a key. Create the Secret, see [Security](../configure/security.md#the-api-key).

### Restart the engine after creating its key

The engine reads its key when it starts:

```bash
kubectl -n ruptura rollout restart deploy/ruptura
kubectl -n ruptura rollout status deploy/ruptura --timeout=5m
```

### Read the logs

The last lines before the stop, or of the current start when there was no stop:

```bash
kubectl -n ruptura logs deploy/ruptura --previous --tail=30 || kubectl -n ruptura logs deploy/ruptura --tail=30 || true
```

### No phase at all

The operator did not see the instance. Check that it runs:

```bash
kubectl -n ruptura-system get pods
kubectl -n ruptura-system logs deploy/ruptura-operator --tail=30
```

If there is no pod, [install the operator](../install.md#2-operator).

### What Kubernetes says

```bash
kubectl -n ruptura get events --sort-by=.lastTimestamp
```
