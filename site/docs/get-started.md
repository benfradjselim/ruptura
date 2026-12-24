# Get started

You install Ruptura on a small local cluster, run an application that leaks memory, see the forecast, read the report, and delete everything. Your own clusters are not touched.

TIMES_SUMMARY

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

The engine needs at least 10 minutes of measures before it gives a date. This block opens a port to the engine, reads the API key, and waits for the forecast:

```bash
kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null &
sleep 3
KEY=$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | base64 -d)
until curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/failures | grep -q '"saturation"'; do sleep 10; done
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/failures | jq '.[] | select(.failureMode == "saturation")'
```

OUTPUT_FORECAST

`etaSeconds` is the time left before the kill. `etaEarlySeconds` and `etaLateSeconds` are the earliest and latest times.

To see the same thing in a browser, open the web console with `kubectl -n ruptura port-forward svc/ruptura-console 18081:8080` in another terminal, then go to <http://localhost:18081>. Sign in with the key that `echo $KEY` prints.

## 6. Read the report

The engine writes a new report every 15 minutes. This block waits for the one that names the leak:

```bash
until curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/audit/report.md | grep -q shop/leak; do sleep 10; done
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/audit/report.md | sed '/^# Technical detail/,$d'
```

This is the first page, as the test got it:

OUTPUT_REPORT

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
