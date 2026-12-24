# Get started

You install Ruptura on a small local cluster, run an application that leaks memory, see the forecast, read the report, and delete everything. Your own clusters are not touched.

It took 17 minutes 13 seconds in CI on 24 December 2026, on a GitHub runner (2 CPUs, 7 GB). Most of it is waiting: the engine needs 10 minutes of measures before it gives a date.

| Step | Time | Since the start |
|---|---|---|
| 1. Create a cluster | 41 s | 41 s |
| 2. Install Prometheus | 49 s | 1 min 30 s |
| 3. Install Ruptura | 1 min 3 s | 2 min 33 s |
| 4. Run an application that leaks | 2 s | 2 min 35 s |
| 5. See the forecast | 11 min 4 s | 13 min 39 s |
| 6. Read the report | 3 min 30 s | 17 min 9 s |
| 7. Delete everything | 4 s | 17 min 13 s |

The Ruptura images were already on the runner. Your first run also downloads them, and the images of kind and Prometheus.

You need Docker, [kind](https://kind.sigs.k8s.io/docs/user/quick-start/), `kubectl`, `helm`, `curl` and `jq`. Run every command in the same terminal.

## 1. Create a cluster

```bash
kind create cluster --name ruptura --wait 3m
```

## 2. Install Prometheus

Ruptura reads the metrics of the containers in Prometheus.

```bash
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo update prometheus-community
helm install prometheus prometheus-community/prometheus \
  --namespace monitoring --create-namespace \
  --set alertmanager.enabled=false --set prometheus-pushgateway.enabled=false \
  --wait --timeout 10m
```

## 3. Install Ruptura

The operator first, then one `RupturaInstance`, which starts the engine and its web console:

```bash
kubectl apply -f https://raw.githubusercontent.com/benfradjselim/ruptura/main/install/operator.yaml
kubectl -n ruptura-system rollout status deploy/ruptura-operator --timeout=5m
kubectl create namespace ruptura
kubectl apply -f - <<'YAML'
apiVersion: ruptura.io/v1alpha1
kind: RupturaInstance
metadata:
  name: ruptura
  namespace: ruptura
spec:
  input:
    prometheus:
      url: http://prometheus-server.monitoring.svc
YAML
kubectl -n ruptura wait rupturainstance/ruptura --for=jsonpath='{.status.phase}'=Running --timeout=5m
```

## 4. Run an application that leaks

It keeps 1 MiB more every 8 seconds. Its limit is 256 MiB, so Kubernetes kills it after about 33 minutes.

```bash
kubectl create namespace shop
kubectl apply -f - <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: leak
  namespace: shop
spec:
  selector:
    matchLabels: {app: leak}
  template:
    metadata:
      labels: {app: leak}
    spec:
      containers:
        - name: app
          image: docker.io/library/python:3.13-alpine
          command: ["python3", "-c"]
          args:
            - |
              import time
              held = []
              while True:
                  held.append(b"\x01" * (1 << 20))
                  time.sleep(8)
          resources:
            requests: {cpu: 10m, memory: 32Mi}
            limits: {memory: 256Mi}
YAML
kubectl -n shop rollout status deploy/leak --timeout=5m
```

## 5. See the forecast

The engine needs at least 10 minutes of measures before it gives a date. This block opens a port to the engine, reads the API key, and waits for the forecast, 20 minutes at most:

```bash
kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null &
sleep 3
KEY=$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | base64 -d)
for _ in $(seq 120); do
  curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/failures | grep -q '"saturation"' && break
  sleep 10
done
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/failures | grep -q '"saturation"' ||
  echo "No forecast after 20 minutes. See https://docs.getruptura.dev/troubleshoot/no-forecast/"
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/failures | jq '.[] | select(.failureMode == "saturation")'
```

The test got:

```json
{
  "level": "workload",
  "target": "shop/Deployment/leak",
  "workload": "shop/Deployment/leak",
  "pod": "shop/leak-778479b888-r65jj",
  "failureMode": "saturation",
  "kind": "predicted",
  "state": "degraded",
  "etaSeconds": 1376,
  "etaEarlySeconds": 1279,
  "etaLateSeconds": 1488,
  "confidence": 1,
  "recommendedAction": "Find the leak first (heap profile, recent release); a higher limit only buys time",
  "evidence": [
    "Memory at 32% of its limit"
  ]
}
```

`etaSeconds` is the time left before the kill. `etaEarlySeconds` and `etaLateSeconds` are the earliest and latest times.

To see the same thing in a browser, open the web console with `kubectl -n ruptura port-forward svc/ruptura-console 18081:8080` in another terminal, then go to <http://localhost:18081>. Sign in with the key that `echo $KEY` prints.

## 6. Read the report

The engine writes a new report every 15 minutes. This block waits for the one that names the leak, 30 minutes at most:

```bash
for _ in $(seq 180); do
  curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/audit/report.md | grep -q shop/leak && break
  sleep 10
done
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/audit/report.md | grep -q shop/leak ||
  echo "No report names the leak after 30 minutes. See https://docs.getruptura.dev/troubleshoot/no-report/"
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/audit/report.md | sed '/^# Technical detail/,$d'
```

This is the first page, as the test got it:

```markdown
# RELIABILITY AUDIT: Kubernetes v1.37.0, 2026-12-24 10:56 UTC, period covered 15 minutes

Scope: cluster

**State: critical**, shop/leak is expected to fail around 2026-12-24 11:15 UTC

## DO FIRST

1. **shop/leak**: its memory keeps rising: it will be stopped when it reaches its limit  
   Evidence: Memory at 43% of its limit   Impact: not established  
   Action: Find the leak first (heap profile, recent release); a higher limit only buys time

Configuration: 6 points to review, see the technical detail.

## INCIDENTS OF THE PERIOD

None.

## UPCOMING RISKS

- shop/leak: its memory keeps rising: it will be stopped when it reaches its limit, around 2026-12-24 11:15 UTC, high confidence

## FORECAST RELIABILITY

no score yet, measuring since 2026-12-24 10:41 UTC

## NOT CHECKED

- history: Prometheus holds 16 minutes; Ruptura keeps its own samples and gives deadlines once each target has enough
```

[Reliability audit](reliability-audit.md) explains each part.

## 7. Delete everything

```bash
kill %1
kind delete cluster --name ruptura
```

Nothing stays, except the images Docker downloaded for kind and the Helm repository: `helm repo remove prometheus-community` removes it.

## Next

- [Install on a real cluster](install.md)
- [What Ruptura can name](failures.md)
- [Send alerts to Alertmanager](alerting.md)
- [Change the settings](rupturainstance.md)
