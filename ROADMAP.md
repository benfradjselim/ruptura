# Roadmap

Ruptura tells you which Kubernetes and OpenShift failures are coming and which are happening now. Every failure in the [catalog](failures/) is either `predictable` (a trend toward a known limit gives lead time) or `detect_only` (Ruptura detects it fast). We do not promise to predict everything. A failure becomes predictable when a test shows the lead time.

We work one phase at a time. What early adopters run into comes first, so dates can move.

## Phase 0: foundations (to 20 December 2026)

- `predictability` on every catalog card, with a one-line reason
- This roadmap, and a page on what is open source and what is in Ruptura Autopilot
- An RFC for log inputs in `RupturaInstance` (`spec.input.logs`), open for comments in Discussions
- GitHub milestones for each phase

## Phase 1: full coverage of one cluster (to 31 January 2027)

The goal is simple: every failure in the catalog detected on one cluster, at the workload (pods included), node, namespace and cluster levels.

- One catalog shared by the docs and the engine ([#78](https://github.com/benfradjselim/ruptura/issues/78)), done first
- `node` and `cluster` levels selectable in `RupturaInstance`, with read-only access limited to each level ([#86](https://github.com/benfradjselim/ruptura/issues/86))
- Detection batches of up to five cards each, for workload, node, namespace and cluster failures ([#70](https://github.com/benfradjselim/ruptura/issues/70) to [#74](https://github.com/benfradjselim/ruptura/issues/74), [#82](https://github.com/benfradjselim/ruptura/issues/82) to [#85](https://github.com/benfradjselim/ruptura/issues/85)). Batches can move in parallel.
- A card counts as `implemented` only once it has caught a failure we caused on the lab, with the script committed and the detection time written down
- Feedback buttons (real failure / false alarm) in the web console and the OpenShift console plugin

## Phase 2: log inputs (to 28 February 2027)

- `spec.input.logs` in `RupturaInstance`, with the ServiceAccount for each source created by the operator, read-only and limited to what the source needs
- Pull from LokiStack first (the OpenShift Logging default), then push over HTTP JSON
- ViaQ and OpenTelemetry field mappings
- A first card that reads both metrics and logs: a JVM running out of heap

## Phase 3: proofs of prediction (to 31 March 2027)

- `predictable` failures tested one at a time against `predict_linear`, with the rules and the scoring published before each run. The first five cover node disk, volumes, namespace quotas, process limits and ephemeral storage; the other node and cluster failures follow. Results are published whether they win or lose, as in the [November 2026 benchmark](benchmark/RESULTS.md).

## Phase 4 (Ruptura Autopilot, to 30 April 2027)

A first failure card learned on a pilot cluster, checked by a person and switched on only after it beats its baseline.

## Phase 5: multicluster (Ruptura Autopilot, May to June 2027)

One view over many clusters, after single-cluster coverage is done:

- Standard Kubernetes, reading a federated Prometheus or Thanos
- OpenShift, through an ACM hub and its multicluster observability

Ideas and feedback are welcome in [Discussions](https://github.com/benfradjselim/ruptura/discussions).
