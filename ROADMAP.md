# Roadmap

Ruptura tells you which Kubernetes and OpenShift failures are coming and which are happening now. Every failure in the [catalog](failures/) is either `predictable` (a trend toward a known limit gives lead time) or `detect_only` (Ruptura detects it fast). We do not promise to predict everything. A failure becomes predictable when a test shows the lead time.

We work one phase at a time. What early adopters run into comes first, so dates can move.

## Next release: 8.11

Options that the 8.10 schema accepts but that change nothing, or not enough. Each is either connected to the engine or removed from the schema:

- `analysis.sensitivity`: the engine does not read it
- `logging.level`: the engine writes the same messages at every level
- `input.profile: deep` is refused: write `node`
- `input.profile: full` leaves the schema

Two messages to correct:

- A volume claim that cannot be created shows as an engine pod that cannot be scheduled. The status will name the claim and the reason the provisioner gives.
- Without an API key, the engine log says it runs unauthenticated. It refuses every call: the log will say so.

The [status of the options](https://docs.getruptura.dev/configure/options-status/) says what each value does in 8.10.

## Phase 0: foundations (to 20 December 2026)

- `predictability` on every catalog card, with a one-line reason
- This roadmap, and a page on what is open source and what is in Ruptura Autopilot
- An RFC for log inputs in `RupturaInstance` (`spec.input.logs`), open for comments in Discussions
- GitHub milestones for each phase

## Phase 1: complete detection (to 15 January 2027)

- Detection for the high-value `detect_only` failures of the catalog, in batches of five cards, each with tests
- Feedback buttons (real failure / false alarm) in the web console and the OpenShift console plugin

## Phase 2: log inputs (to 28 February 2027)

- `spec.input.logs` in `RupturaInstance`, with the ServiceAccount for each source created by the operator, read-only and limited to what the source needs
- Pull from LokiStack first (the OpenShift Logging default), then push over HTTP JSON
- ViaQ and OpenTelemetry field mappings
- A first card that reads both metrics and logs: a JVM running out of heap

## Phase 3: proofs of prediction (to 31 March 2027)

- Five `predictable` failures tested one at a time against `predict_linear`, with the rules and the scoring published before each run. Results are published whether they win or lose, as in the [November 2026 benchmark](benchmark/RESULTS.md).

## Phase 4 (Ruptura Autopilot, to 30 April 2027)

A first failure card learned on a pilot cluster, checked by a person and switched on only after it beats its baseline.

Ideas and feedback are welcome in [Discussions](https://github.com/benfradjselim/ruptura/discussions).
