# Who can reach Ruptura

The API asks for the [API key](reference/api.md) on every call, except a few read-only addresses. One of them says which workloads are failing: limit who can reach it.

## What answers without the key

| Address | What it gives |
|---|---|
| `/api/v2/metrics` | **For each current failure: the namespace, the workload, sometimes the pod, the failure mode, the severity and the advice.** Also counters and the version of the engine. A healthy workload does not appear. |
| `/api/v2/health`, `/api/v2/version` | State, version, uptime |
| `/api/v2/ready` | A status code |

`/api/v2/metrics` has no key so that any Prometheus can read it. The web console forwards the same address. Who can read it depends on the install:

| Install | Who can read `/api/v2/metrics` |
|---|---|
| Operator, Kubernetes | Every pod of the cluster |
| Operator, OpenShift | Every pod of the cluster, **and whoever reaches the router of the cluster**, through the Routes of the engine and of the console |
| Helm, `install/ruptura.yaml` | Every pod of the cluster, and the Ingress or Route you turn on |

The sign-in addresses of the console (`/api/v2/auth/setup`, `login` and `logout`) take no key in the request header either. They give nothing to a caller who does not type the API key.

## On OpenShift: limit the Routes

The operator creates one Route for the engine, `<instance>`, and one for the console, `<instance>-console`. Give both the address ranges allowed to call them, separated by spaces:

```bash
oc -n <instance namespace> annotate route <instance> <instance>-console \
  haproxy.router.openshift.io/ip_whitelist='<your office or VPN range>'
```

- To close them to everyone outside the cluster, use `127.0.0.1` as the only range. The console stays reachable with `oc -n <instance namespace> port-forward svc/<instance>-console 8080:8080`.
- The operator keeps the annotation. Deleting a Route is not enough: the operator creates it again.
- If a load balancer in front of the router hides the address of the caller, the router sees the address of the load balancer.

Then check from a machine outside these ranges. No answer is the expected result:

```bash
curl -k https://<host of the Route>/api/v2/metrics
```

## Inside the cluster: a network policy

This policy lets in the namespace of Ruptura and your Prometheus, and no other pod. Change `monitoring` to the namespace of your Prometheus. If collectors send OTLP to Ruptura, keep the last rule and change `observability` to their namespace; otherwise delete it.

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: ruptura-access
  namespace: <instance namespace>
spec:
  podSelector:
    matchExpressions:
      - key: app.kubernetes.io/name
        operator: In
        values: [ruptura, ruptura-console]
  policyTypes: [Ingress]
  ingress:
    - from:
        - podSelector: {}
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: monitoring
      ports:
        - port: 8080
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: observability
      ports:
        - port: 4317
        - port: 4318
```

- Your network plugin must support network policies.
- With Helm or `install/ruptura.yaml`, the console is named `ruptura-ui`: change it in `values`.
- This policy is tested on Kubernetes. On OpenShift, when the router runs on the network of the nodes, a policy may not stop it: limit the Routes as above, and check from outside the cluster.
