# Report missing or empty

**Symptom:** there is no `RupturaReport`, the Audit page is empty, or the report says little.

The commands use an instance named `ruptura` in the namespace `ruptura`. On OpenShift, `oc` takes the same arguments as `kubectl`.

## Command to run

```bash
kubectl -n ruptura get rupturareports
```

Then ask the engine for its latest report. When there is none, it says why:

```bash
kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null &
sleep 3
KEY=$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | base64 -d)
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/audit/report.md
kill %1
```

## Causes and solutions

### The scope has no report

The answer is `No audit report at workload scope. Set scope to namespace, node or cluster.` The scopes `workload` and `pod` have forecasts and alerts, but no report.

**Check:**

```bash
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.spec.level.scope}{"\n"}'
```

**Solution:** choose a scope that has one.

```bash
kubectl -n ruptura patch rupturainstance ruptura --type merge -p '{"spec":{"level":{"scope":"cluster"}}}'
```

### The first pass is not finished

The first report comes a few minutes after the install, then a new one every 15 minutes.

**Solution:** wait, and look at the log if nothing comes.

```bash
kubectl -n ruptura logs deploy/ruptura | grep -iE 'audit|report' || echo "no line about the audit yet"
```

### The report has no date of failure

The report says `no Prometheus found: set spec.input.prometheus.url; deadline risks are off`, or lists Prometheus under "Not checked".

**Solution:** set the [address of your Prometheus](../connect/prometheus.md). A new install also needs history: the first report lists what is already wrong.

### The report exists but has no content

The instance says `RupturaReport … has no content`: the engine could not write it, and tries again at each pass.

**Check:** the message of the instance, then the log with the command above.

```bash
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.status.message}{"\n"}'
```

**Solution:** correct what the log says. When it is a missing permission, apply the manifest of the operator again: it holds the permissions of its release.

### The report covers less than expected

With the scopes `namespace` and `node`, the report covers only that part of the cluster. Its last line says what is outside. See [Scope](../configure/scope.md).
