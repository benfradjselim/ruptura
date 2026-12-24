# No alert

**Symptom:** Ruptura names a failure, and nothing arrives in Alertmanager or in your chat.

The commands use an instance named `ruptura` in the namespace `ruptura`. On OpenShift, `oc` takes the same arguments as `kubectl`.

## Command to run

First, is there a failure to send now?

```bash
kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null &
sleep 3
KEY=$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | base64 -d)
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/failures
kill %1
```

`[]` means that there is none: see [No forecast](no-forecast.md). Then ask for the channels and the delivery errors:

```bash
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.spec.alerting}{"\n"}'
kubectl -n ruptura logs deploy/ruptura | grep -i 'alert' || echo "no line about alerts"
```

## Causes and solutions

### No channel

The first line is empty. Ruptura sends nothing by default.

**Solution:** add an [Alertmanager](../alerting.md). It is the only type of channel: for a chat or an email, configure the receiver in Alertmanager.

### Alertmanager does not accept the alerts

The log says `alert delivery failed`, with the cause:

| The line holds | Cause | Solution |
|---|---|---|
| `no such host`, `connection refused` | Wrong address or port | Correct `alertmanager.url`. The usual port is 9093 |
| `status 401`, `status 403` | Alertmanager asks for a token | On OpenShift, set `serviceAccountToken: true` for the Alertmanager of the cluster |
| `status 404` | The address holds a path | Give the address without `/api/v2/alerts` |
| `certificate signed by unknown authority` | Private authority | Use an Alertmanager signed by the authority of the cluster, or `http` inside the cluster |

### Alertmanager has it and does not send it

Alerts end 3 minutes after the failure stops. A `critical` alert can also hide the `warning` ones of the same name.

**Check:** ask your Alertmanager for the alerts it holds, with its silences and inhibitions. Names start with `Ruptura`.

**Solution:** correct the silence, the route or the receiver in Alertmanager.

### A filter hides the workload

The filters of the [scope](../configure/scope.md) apply to alerts too.
