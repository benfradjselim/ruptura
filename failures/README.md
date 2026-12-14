# Failure catalog

An open catalog of the failures that hit Kubernetes and OpenShift clusters, one card per failure. Each card says what the failure looks like, how to detect it, whether it can be seen coming, what it hits next, what to do, and where Ruptura stands on it.

The catalog is plain YAML, one file per group of areas. Anyone can add a card or correct one.

## Card

```yaml
- id: memory-leak-to-oom            # unique, kebab-case
  title: Memory leak ends in an OOM kill
  level: container                  # pod, workload, namespace, node, cluster; container and application for now, see below
  area: container                   # container, pod, workload, namespace, node, network, storage, control-plane, cluster, application
  symptom: Container memory grows until the kernel kills it at its limit
  impact: The container restarts, in-flight requests fail
  detect:
    inputs: [container_memory_working_set_bytes, kube_pod_container_resource_limits]
    rule: Last termination reason OOMKilled
  predict:
    possible: yes                   # yes, partial, no
    precursor: Steady or accelerating growth toward the limit
  predictability: predictable       # predictable, detect_only
  predictability_reason: Memory grows toward a known limit, so the time left can be forecast
  propagates_to: [callers of the workload]
  action: Raise the memory limit or fix the leak
  sources:                          # alert rules, Kubernetes reasons, documentation
    - kubernetes-mixin KubePodCrashLooping
  ruptura:
    status: tested                  # tested, implemented, coded, planned, not-covered
    mode: saturation                # the engine failure mode, when there is one
```

`level` is the level a `RupturaInstance` covers and the engine reports the failure on. A card the engine runs takes the level of its engine card. `area` is the finer grouping used to browse the catalog. Cards that no engine card runs yet (Go detectors, `planned` cards) keep `container` or `application` as their level until they move to engine cards.

`status` reads:

- `tested`: implemented and measured by a pre-registered test on the lab. Results are published with each benchmark.
- `implemented`: the engine caught a real failure caused on the lab, with the injection script committed and the detection time written down.
- `coded`: the engine runs it, but it has not yet caught a failure caused on the lab. Phase 1 batches check these cards one by one.
- `planned`: on the roadmap.
- `not-covered`: known, not handled.

`predictability` is what Ruptura promises for the failure:

- `predictable`: a measurable trend toward a known limit gives lead time. Only a card with `predict.possible: yes` can be predictable.
- `detect_only`: no usable precursor, or one not proven yet. Ruptura aims to detect it fast, not to forecast it.

Ruptura does not promise to predict every failure. A card moves from `detect_only` to `predictable` only when a test shows a lead time. `predictability_reason` says why, in one line.
