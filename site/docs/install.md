# Installation

## With the operator

This section uses `oc` on OpenShift. On another Kubernetes cluster, follow [Kubernetes, step by step](#kubernetes-step-by-step). Both need cluster administrator rights.

One manifest installs the `RupturaInstance` and `RupturaReport` resource definitions, the operator and its permissions in `ruptura-system`.

```bash
oc apply -f https://raw.githubusercontent.com/benfradjselim/ruptura/main/install/operator.yaml
oc -n ruptura-system rollout status deploy/ruptura-operator
```

Create a namespace with `oc create namespace ruptura-demo`, save this instance as `shop.yaml` and run `oc apply -f shop.yaml`. It reports only the workloads labelled `team: shop`; without `selector` it reports all of them.

```yaml
apiVersion: ruptura.io/v1alpha1
kind: RupturaInstance
metadata:
  name: shop
  namespace: ruptura-demo
spec:
  level:
    scope: cluster
    selector:
      matchLabels: {team: shop}
```

```bash
oc get rupturainstance -n ruptura-demo
```

The instance reaches `Running` in about a minute. The operator creates, in the namespace of the instance: the engine Deployment, a Service, a PersistentVolumeClaim (an emptyDir with `storage.type: ephemeral`), an API key Secret, a ServiceAccount, and the web console `<name>-console` (turn it off with `output.ui.enabled: false`). On OpenShift it also creates Routes for the engine and the console, a ConfigMap filled with the service CA, and bindings to `cluster-monitoring-view` so the engine reads cluster metrics through Thanos.

On a cluster without internet access, see [Disconnected install](install-disconnected.md).

An invalid instance deploys nothing: its status reports phase `Failed` with every problem found.

To remove Ruptura, see [Uninstall](#uninstall).

While the engine is not ready, `status.message` gives the cause Kubernetes reports: a failing container with its last log line, a pod the scheduler cannot place, an unbound volume claim, or a pod refused at creation. `oc get rupturainstance` shows it in the Message column.

One operator manages an instance at a time. It holds a Lease named `<instance>-operator` in the namespace of the instance, and `status.operator` names its namespace. A second operator on the same cluster leaves the instance alone, and takes it over only after the holder stops renewing for two minutes. Operators older than 1.4.0 do not use the Lease: remove them before installing 1.4.0.

### Upgrading to 1.6.2

- `level.scope` now decides whether there is a [reliability audit](reliability-audit.md) and what it covers. An instance with `level.scope: workload` or `pod` no longer gets a report. This includes instances where nobody chose it: `workload` was the default, written in the resource as soon as it had a `level` block, for example with only a selector. Forecasts, alerts and `/api/v2/failures` do not change. To see the scope, then keep the report:

    ```bash
    oc get rupturainstances -A -o custom-columns=NAMESPACE:.metadata.namespace,NAME:.metadata.name,SCOPE:.spec.level.scope
    oc -n <instance namespace> patch rupturainstance <name> --type merge -p '{"spec":{"level":{"scope":"cluster"}}}'
    ```

- The default is now `cluster`: a new instance without a scope gets the audit of the whole cluster. The `RupturaReport` objects made before stay readable, with their date.
- Deleting an instance keeps its volume, unless `storage.onDelete` is `Delete`.
- The engine pod restarts once after the upgrade.

### Upgrading to 1.4.2

- The engine pod meets the Pod Security `restricted` profile: seccomp `RuntimeDefault`, all capabilities dropped, read-only root filesystem. It restarts once after the upgrade.
- `status.conditions` reports `Available`, `Progressing` and `Degraded`, read by the OpenShift console, Argo CD and kstatus.
- The operator no longer lists or watches Secrets across the cluster.
- The web console image listens on 8080 with any user ID and proxies `/api/` to `RUPTURA_BACKEND_URL`.

### Upgrading to 1.4.0

- OTLP over HTTP moved from port 4317, paths `/otlp/v1/*`, to the standard port 4318, paths `/v1/metrics`, `/v1/logs`, `/v1/traces`. Port 4317 now serves OTLP gRPC. Point `otlphttp` exporters at `:4318`, and `otlp` exporters at `:4317`.
- Prometheus remote write is received at `:4318/api/v1/write`.
- The engine pod restarts once after the upgrade.

## Kubernetes, step by step

You need `kubectl` with cluster administrator rights, `helm`, and a default StorageClass (`kubectl get storageclass` shows one marked `(default)`).

### 1. Prometheus

Ruptura reads the metrics of the containers and of kube-state-metrics in Prometheus. Without Prometheus only `crash_loop` is reported. If the cluster has none, install it:

```bash
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo update prometheus-community
helm install prometheus prometheus-community/prometheus \
  --namespace monitoring --create-namespace \
  --set alertmanager.enabled=false --set prometheus-pushgateway.enabled=false \
  --wait --timeout 10m
```

If you already have one, note the address of its Service for step 3.

### 2. Operator

```bash
kubectl apply -f https://raw.githubusercontent.com/benfradjselim/ruptura/main/install/operator.yaml
kubectl -n ruptura-system rollout status deploy/ruptura-operator --timeout=5m
```

### 3. Instance

`url` is the address of Prometheus inside the cluster. This one matches step 1.

```bash
kubectl apply -f - <<'YAML'
apiVersion: v1
kind: Namespace
metadata:
  name: ruptura
---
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

If it does not reach `Running`, `kubectl -n ruptura get rupturainstance` shows the cause in the Message column.

### 4. First report

The engine writes a first report after its first pass. Wait for it:

```bash
until kubectl -n ruptura get rupturareports -o name | grep -q .; do sleep 5; done
kubectl -n ruptura get rupturareports
```

Then read it. The first page tells what to do first:

```bash
kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null &
sleep 3
KEY=$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | base64 -d)
curl -s -H "Authorization: Bearer $KEY" http://localhost:18080/api/v2/audit/report.md
kill %1
```

Dated forecasts need history: the first report lists what is already wrong, and says what it could not check yet. See [Reliability audit](reliability-audit.md).

## Kubernetes, with Helm

```bash
helm install ruptura oci://ghcr.io/benfradjselim/charts/ruptura \
  --namespace ruptura-system --create-namespace \
  --set apiKey=$(openssl rand -hex 32) \
  --set ui.enabled=true \
  --set thanos.url=http://prometheus-server.monitoring.svc
```

`thanos.url` is your Prometheus or Thanos query endpoint; this address is the one of the Prometheus of [step 1](#1-prometheus). With `--set openshift.enabled=true` the chart uses the OpenShift Thanos querier instead.

## Uninstall

This removes Ruptura installed with the operator. On OpenShift, `oc` takes the same arguments as `kubectl`.

### 1. Delete the instances

```bash
kubectl delete rupturainstances --all --all-namespaces
```

Kubernetes then removes what the operator created for each instance: the engine and its console, Services, Routes, the generated API key and the reports. The operator removes the cluster bindings within a minute.

The volume claim `<name>-data` stays, **with the history of the engine**: an instance created again with the same name and namespace uses it. Its API key is a new one. To delete the claim with the instance, set `spec.storage.onDelete` to `Delete` a minute before you delete the instance, while the operator is running.

### 2. Delete the operator

```bash
kubectl delete -f https://raw.githubusercontent.com/benfradjselim/ruptura/main/install/operator.yaml
```

This removes the operator, its permissions, both resource definitions and the namespace `ruptura-system` with everything in it. Deleting the resource definitions also deletes the remaining instances and reports. Keep the order of the steps: when step 2 runs first, right after an upgrade of the operator, Kubernetes can miss the deletion and leave the objects of the instance, engine included. [Remove them by label](#objects-left-after-the-operator).

### 3. What stays

Ruptura keeps the history, and never deletes what you created:

| What | Remove it with |
|---|---|
| The volume claim of each instance, with its history | `kubectl -n <namespace> delete pvc <name>-data` |
| The namespace of the instance, volume claim included | `kubectl delete namespace <namespace>` |
| A Secret you named in `apiKeyRef` | `kubectl -n <namespace> delete secret <name>` |
| The Prometheus of step 1 | `helm -n monitoring uninstall prometheus`, then `kubectl delete namespace monitoring` |
| A volume whose StorageClass has the reclaim policy `Retain` | `kubectl get pv`, then `kubectl delete pv <name>` and the disk at your storage provider |

Once you have removed those, check that nothing else is left; both commands must print no Ruptura object:

```bash
kubectl get crd,clusterrole,clusterrolebinding -o name | grep ruptura || true
kubectl get all,pvc,secret,configmap,serviceaccount,role,rolebinding --all-namespaces | grep ruptura || true
```

The namespace you created for the instance still shows its `default` ServiceAccount and `kube-root-ca.crt`: Kubernetes makes them in every namespace.

### Objects left after the operator

Once every instance and the operator are deleted, this removes whatever the operator created, in all namespaces, **volume claims and history included**:

```bash
kubectl delete deployments,daemonsets,services,secrets,configmaps,serviceaccounts,persistentvolumeclaims,roles,rolebindings,leases --all-namespaces -l app.kubernetes.io/managed-by=ruptura-operator
kubectl delete clusterrolebindings -l app.kubernetes.io/managed-by=ruptura-operator
```

On OpenShift, add `routes` to the first command.

### Instance stuck in Terminating

Operators up to 1.6.1 set a finalizer on each instance. If you deleted such an operator before its instances, remove the finalizer by hand:

```bash
kubectl -n <namespace> patch rupturainstance <name> --type merge -p '{"metadata":{"finalizers":null}}'
```

The cluster bindings of that instance then need `kubectl delete clusterrolebinding <name>`; the check of step 3 lists them. Operator 1.6.2 removes the finalizer when it starts.

## Locally

```bash
git clone https://github.com/benfradjselim/ruptura && cd ruptura
docker compose up --build
```

Open <http://localhost:8081> and sign in with password `ruptura-local-dev`.

## Images

| Component | Image |
|---|---|
| Engine | `docker.io/selimbf/ruptura` |
| Operator | `ghcr.io/benfradjselim/ruptura-operator` |
| UI | `ghcr.io/benfradjselim/ruptura-ui` |
| Helm chart | `oci://ghcr.io/benfradjselim/charts/ruptura` |
