<p align="center">
  <img src="assets/logo/ruptura-icon-256.png" alt="Ruptura" width="140" />
</p>

<h1 align="center">Ruptura</h1>

<p align="center">
  <b>Know which Kubernetes failure is coming, and stay quiet when nothing is.</b><br/>
  Open-source predictive observability for Kubernetes and OpenShift. It runs in your cluster, on the Prometheus you already have.
</p>

<p align="center">
  <img src="assets/demo.gif" alt="Ruptura dashboard: a memory leak forecast before the OOM kill, the failure named with what to do, and healthy neighbours staying silent" width="900" /><br/>
  <sub>Demo mode, simulated failures</sub>
</p>

<p align="center">
  <a href="https://github.com/benfradjselim/ruptura/releases"><img alt="Release" src="https://img.shields.io/github/v/release/benfradjselim/ruptura"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/License-Apache%202.0-blue.svg"></a>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go">
  <a href="https://codecov.io/gh/benfradjselim/ruptura"><img alt="Coverage" src="https://codecov.io/gh/benfradjselim/ruptura/branch/main/graph/badge.svg"></a>
  <a href="https://github.com/benfradjselim/ruptura/discussions"><img alt="Discussions" src="https://img.shields.io/github/discussions/benfradjselim/ruptura"></a>
</p>

<p align="center">
  <a href="#try-it-in-60-seconds">Try it in 60 seconds</a> ·
  <a href="#proof-not-promises">Proof</a> ·
  <a href="#getting-started">Install</a> ·
  <a href="https://benfradjselim.github.io/ruptura/">Documentation</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

---

Most memory alerts fail in one of two ways: they fire when the pod is already dead, or they fire all day on healthy pods until someone mutes them. Ruptura warns before the OOM kill, names the failure and what it will take down, and stays silent on workloads that are fine.

## Try it in 60 seconds

No cluster needed. The local demo runs the engine and the UI with simulated failures:

```bash
git clone https://github.com/benfradjselim/ruptura && cd ruptura
docker compose up --build
```

Open <http://localhost:8081> and sign in with password `ruptura-local-dev`. To run it on a real cluster, see [Getting started](#getting-started).

## Proof, not promises

Our first public benchmark (16 November 2026) was **pre-registered**: rules, scripts and pass criteria were published before the runs, each part was scored once, and **losses are published like wins**. Memory failures against Prometheus `predict_linear`, on a single-node OpenShift lab:

| One 12-hour window | Leaks warned before the OOM kill | Of which accelerating | Median warning time | False alerts on the cluster |
|---|---|---|---|---|
| Ruptura, saturation forecasts only | **65 of 73** | 26 of 32 | 15.4 min | **0** |
| Ruptura with failure memory | **73 of 73** | 32 of 32 | 18.3 min | **2** |
| `predict_linear` quiet (30m/30m) | 38 of 73 | 0 of 32 | 7.0 min | 0 |
| `predict_linear` fast (10m/30m) | 73 of 73 | 32 of 32 | 21.5 min | 67 |

False alerts are counted over the 12 hours by the first judge, [`checkpoint.py`](benchmark/checkpoint.py). The runs before release 8.10 also use a [second judge](benchmark/results/release-8.10.md). A quiet `predict_linear` rule misses fast leaks; a fast one catches them but gives 67 false alerts. Startup faults (bad image, missing volume) were named in 18 to 35 seconds, against 16 to 18 minutes for the default rules.

Three of the seven parts failed, and the full results say why: [benchmark/RESULTS.md](benchmark/RESULTS.md). A newer forecaster in development is tracked at [getruptura.dev/results](https://getruptura.dev/results/), limits included.

## What Ruptura does

- **Warns before it breaks.** Forecasts when a container, a node or a volume runs out, with the time left and its range.
- **Stays quiet otherwise.** Compares each workload with its own history, not with a global threshold, so healthy sawtooth patterns do not page anyone.
- **Names the failure.** One structured result per failure: what, when, the evidence, what it can take down, and the next step. 72 Kubernetes and OpenShift failures are in the open [failure catalog](failures/): 10 tested, 56 implemented, 6 planned.
- **Fits your stack.** Reads Prometheus/Thanos, OTLP and the Kubernetes API; sends to Alertmanager, including the OpenShift cluster Alertmanager, and answers AI assistants through a read-only [MCP server](https://docs.getruptura.dev/mcp/).
- **Runs where your data is.** One operator, one custom resource, no external database, nothing leaves the cluster. Apache 2.0.

## One resource to describe it all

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
  alerting:
    channels:
      - name: cluster
        alertmanager:
          url: https://alertmanager-main.openshift-monitoring.svc:9094
          serviceAccountToken: true
```

The operator validates it, deploys the engine, and reports status on the resource. On OpenShift it also grants the engine access to cluster metrics and to the cluster Alertmanager, so failures follow the same routes, silences and receivers as platform alerts.

Each failure is one structured result, from `GET /api/v2/failures`:

```json
{
  "level": "workload",
  "target": "demo-shop/Deployment/shop-db",
  "failureMode": "saturation",
  "kind": "predicted",
  "state": "degraded",
  "etaSeconds": 626,
  "etaEarlySeconds": 540,
  "etaLateSeconds": 790,
  "recommendedAction": "Find the leak first (heap profile, recent release); a higher limit only buys time",
  "evidence": ["Memory at 75% of its limit", "Can hit its callers: shop-api, shop-load"],
  "affects": ["demo-shop/Deployment/shop-api", "demo-shop/Deployment/shop-load"]
}
```

Failures covered today: memory saturation, a replica that diverges from its siblings, a release that leaks, OOM kill, crash loop, pod stuck at startup, unavailable replicas, stuck rollout, CPU throttling, failures recurring on a regular rhythm, an autoscaler stuck at its maximum, a disruption budget that blocks node drains, a failed Job, a node filesystem or node memory running out, a node not ready or under pressure, and a namespace quota running out. The [failure catalog](failures/) lists 72 Kubernetes and OpenShift failures and where Ruptura stands on each.

AI assistants can ask the same questions through the read-only [MCP server](https://docs.getruptura.dev/mcp/): what fails soon, why, and which services it can take down.

## Getting started

### OpenShift and Kubernetes, with the operator

```bash
oc apply -f https://raw.githubusercontent.com/benfradjselim/ruptura/main/install/operator.yaml
oc -n ruptura-system rollout status deploy/ruptura-operator
```

On Kubernetes, follow [the step by step guide](https://docs.getruptura.dev/install/#kubernetes-step-by-step), from Prometheus to the first report. On OpenShift, create a `RupturaInstance` and watch it reach `Running`:

```bash
oc get rupturainstance -A
```

### Engine only, with Helm

```bash
helm install ruptura oci://ghcr.io/benfradjselim/charts/ruptura \
  --namespace ruptura-system --create-namespace \
  --set apiKey=$(openssl rand -hex 32) \
  --set ui.enabled=true \
  --set thanos.url=http://prometheus-server.monitoring.svc
```

Every failure mode except `crash_loop` reads Prometheus, so set `thanos.url` to your Prometheus or Thanos query endpoint. The address above is the one of the Prometheus installed in [the step by step guide](https://docs.getruptura.dev/install/#1-prometheus).

### Locally, no cluster needed

```bash
docker compose up --build
```

Then open <http://localhost:8081> and sign in with password `ruptura-local-dev`.

### Uninstall

[One section per install method](https://docs.getruptura.dev/install/#uninstall). They keep the volume and its history, and say how to delete both. `kubectl delete -f install/ruptura.yaml` alone deletes them.

## How it works

```
 Prometheus · OTLP · Kubernetes API
               │
         Metric catalog
               │
     Forecasts and anomalies
               │
       Signals and failures
               │
  Alerts · Dashboards · Your tools
```

## Roadmap

| Phase | Until | Scope |
|---|---|---|
| 0. Foundations | 20 Dec 2026 | `predictability` on every catalog card, public roadmap, RFC for log inputs |
| 1. Complete detection | 15 Jan 2027 | Detection of the high-value `detect_only` failures; real failure / false alarm buttons |
| 2. Log inputs | 28 Feb 2027 | `spec.input.logs`: LokiStack pull, then HTTP JSON push |
| 3. Proofs of prediction | 31 Mar 2027 | Five `predictable` failures tested against `predict_linear` |

Details in [ROADMAP.md](ROADMAP.md). What is open source and what is in Ruptura Autopilot: [Open source and Autopilot](site/docs/open-source-and-autopilot.md). Early adopters are welcome.

## Community

- [Discussions](https://github.com/benfradjselim/ruptura/discussions) for questions and ideas
- [Issues](https://github.com/benfradjselim/ruptura/issues) for bugs and requests
- [Become an early adopter](https://github.com/benfradjselim/ruptura/issues/new?template=early-adopter.yml): try Ruptura on a test cluster and shape the roadmap · [Adopters](ADOPTERS.md)
- [Contributing guide](CONTRIBUTING.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Security policy](SECURITY.md) · [Governance](GOVERNANCE.md)

## License

Licensed under the [Apache License 2.0](LICENSE).
