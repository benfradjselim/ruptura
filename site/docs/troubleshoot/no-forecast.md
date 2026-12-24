# No forecast

**Symptom:** a workload uses more and more memory, and Ruptura announces nothing.

The commands use an instance named `ruptura` in the namespace `ruptura`. On OpenShift, `oc` takes the same arguments as `kubectl`.

## Command to run

Ask the engine what it can forecast:

```bash
kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null &
sleep 3
KEY=$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | base64 -d)
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/coverage
kill %1
```

`protected` counts the pods with a memory limit, `usualLevel` those compared with their usual level, `uncovered` the others. `unprotected` lists the pods without a limit.

## Causes and solutions

### The engine has less than 10 minutes of measures

It collects its own measures and needs 10 minutes of them, after each start of the container that leaks too.

**Check:** the age of both pods.

```bash
kubectl -n ruptura get pods
```

**Solution:** wait 10 minutes. Nothing else to do.

### No Prometheus address

On Kubernetes, without `input.prometheus.url`, only `crash_loop` is reported. The log can say that the audit found a Prometheus: the forecasts do not use that one.

**Check:** an empty answer means that the address is missing.

```bash
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.spec.input.prometheus.url}{"\n"}'
```

**Solution:** set the [address of your Prometheus](../connect/prometheus.md).

### Prometheus does not answer

**Check:** the log of the engine.

```bash
kubectl -n ruptura logs deploy/ruptura | grep -i unreachable || echo "Prometheus answers"
```

**Solution:** see [Prometheus not found or refused](prometheus.md).

### The pod has no memory limit

There is no OOM kill to forecast without a limit. The engine compares the pod with its usual level instead, and reports `memory_beyond_usual`.

**Check:** the pod is in the `unprotected` list of the first command.

**Solution:** set a memory limit on the workload, or a [usual level for the namespace](../configure/sensitivity.md#pods-without-a-memory-limit).

### A filter hides the workload

**Check:** the labels the instance asks for.

```bash
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.spec.level}{"\n"}'
```

**Solution:** add these labels to the workload or to its namespace, or remove the [filter](../configure/scope.md).

### The memory is not on course to reach the limit

No forecast is given when the growth slows down, when the memory already came back down by itself at least twice, or when the limit is more than an hour away. This is expected: see [Failure modes](../failures.md).

`analysis.sensitivity` does not change this: it has [no effect](../configure/sensitivity.md) in this release.
