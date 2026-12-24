# Roadmap

| Phase | Until | Scope |
|---|---|---|
| 0. Foundations | 20 December 2026 | `predictability` on every catalog card, this roadmap, the [open source and Autopilot](../open-source-and-autopilot.md) page, an RFC for log inputs |
| 1. Complete detection | 15 January 2027 | Detection of the high-value `detect_only` failures, in batches of five; feedback buttons (real failure / false alarm) in the web console and the OpenShift console plugin |
| 2. Log inputs | 28 February 2027 | `spec.input.logs` in `RupturaInstance`, pull from LokiStack then push over HTTP JSON, a first card reading metrics and logs |
| 3. Proofs of prediction | 31 March 2027 | Five `predictable` failures tested one at a time against `predict_linear`, rules published before each run |
| 4. Learning loop (Autopilot) | 30 April 2027 | A first card learned on a pilot cluster, checked by a person before it is switched on |

Every failure is either `predictable` or `detect_only`. Ruptura does not promise to predict everything: a failure becomes predictable when a test shows the lead time. What early adopters run into comes first, so dates can move.

## Next release: 8.11

Two options of the 8.10 schema change nothing: `analysis.sensitivity` and `logging.level`. In 8.11 each is either connected to the engine or removed from the schema. `input.profile: deep` will be refused (write `node`) and `full` leaves the schema. [Status of the options](../configure/options-status.md) says what each value does today.

Two messages get corrected too. A volume claim that cannot be created will be named in the status, with the reason of the provisioner, instead of an engine pod that cannot be scheduled. Without an API key, the log will say that the engine refuses every call, not that it runs unauthenticated.

The full roadmap is in [ROADMAP.md](https://github.com/benfradjselim/ruptura/blob/main/ROADMAP.md). Ideas and feedback are welcome in [Discussions](https://github.com/benfradjselim/ruptura/discussions).
