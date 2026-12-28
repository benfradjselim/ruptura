# Card format

Step 1 of issue #78. Today a failure is described in up to three places:

- `failures/*.yaml`: the public catalog, 72 cards (what the failure is, how to spot it, whether it can be forecast, what to do).
- `workdir/internal/sources/catalog.yaml`, `cards:`: the 50 cards the engine runs as PromQL.
- `workdir/internal/failuremodes/`: Go detectors for memory, restarts, replicas, rollouts and startup events, fed by the `signals:`, `roles:` and `journal:` sections of the same file.

This page writes down one card format that holds what both files already say, and maps every public card to what runs it today. It changes no code. Steps 2 to 6 of #78 build on it.

## One card

A card is one failure. It keeps every field of the public catalog and takes the engine fields under `engine:`. Nothing below is new information: each field exists today in one of the two files.

```yaml
- id: node-filesystem-filling            # public id, kebab-case, unique
  title: Node filesystem filling up
  level: node                            # level the engine reports on
  area: node                             # finer grouping of the public catalog
  symptom: Free space on a node filesystem falls
  impact: DiskPressure, evictions, then a node that cannot run pods
  detect:
    inputs: [node_filesystem_avail_bytes, node_filesystem_size_bytes]
    rule: Free space below a threshold
  predict:
    possible: yes                        # yes, partial, no
    precursor: Steady fall of free space, hours or days ahead
  predictability: predictable            # predictable, detect_only
  predictability_reason: Free space falls toward zero over hours or days.
  propagates_to: [every pod of the node]
  action: Find what writes, clean it, or grow the filesystem
  sources: [node-exporter NodeFilesystemSpaceFillingUp, node-exporter NodeFilesystemAlmostOutOfSpace]
  ruptura: {status: implemented, mode: node_filesystem_filling}
  engine:                                # absent when the engine does not run the card
    - id: node-filesystem-filling        # engine rule id, kept so alert names stay stable
      kind: predicted                    # detected, predicted, deadline
      target: [instance, device]
      usage: 'max by (instance,device) (node_filesystem_size_bytes - node_filesystem_avail_bytes)'  # fstype filter left out
      capacity: 'max by (instance,device) (node_filesystem_size_bytes)'
      unit: bytes
      horizon: 6h                        # predicted and deadline: how far ahead to warn
      sampled: 'max by (instance,device) (timestamp(node_filesystem_avail_bytes))'
      severity: critical
      profile: standard                  # minimal, standard, node
```

`engine` is a list because one failure can need several rules: `certificate-expiry` runs as three kubelet rules, `network-policy-blocks-traffic` as one rule per network plugin.

### Signals

A card names its signals in two ways, as today:

- `detect.inputs`: the metrics, events or objects a person would look at. Documentation only.
- `engine[]`: what the engine evaluates.
  - `detected`: `value` (PromQL, non-zero means the failure is there), `raiseAfter`, `clearAfter`, `evidence`. A detected rule may set `above`, a ratio against the usual rate.
  - `predicted`: `usage`, `capacity`, `unit`, `horizon`. The engine forecasts when `usage` reaches `capacity`.
  - `deadline`: `value` is a time left (a certificate TTL), `horizon` is when to warn.
  - Any rule on a source other than Prometheus names it with `source` (`logs`, `agent-node-pids`, ...).
  - One rule can carry several modes: `modeLabel` names the label that picks the mode, `modes` maps its values to modes (`node-condition` serves four cards this way).

Log patterns: no card has one today. `log-exception-burst` reads OTLP logs but counts error lines, it matches no pattern. Pattern fields come with the log inputs (RFC in Discussion #76) and will sit next to the metric fields in `engine[]`.

### Limit

The limit is what the failure is measured against:

- `predicted` rules: `capacity` (a container limit, a quota, a filesystem size, the conntrack table size).
- `deadline` rules: zero time left.
- `detected` rules: the threshold inside `value`, explained in `evidence`.

The Go memory detectors take their limit from the `memory.limit` role (`kube_pod_container_resource_limits`). Step 4 of #78 moves that into the cards.

### Level

`level` is where the engine reports the failure: `pod`, `workload`, `namespace`, `node` or `cluster`, the levels a `RupturaInstance` covers. A card the engine runs takes the level of its engine card. When its rules sit on several levels, the card takes the one where the failure is felt: `pid-exhaustion` is `pod` (its rules run on pods and nodes), `network-policy-blocks-traffic` is `namespace` (rules on nodes, namespaces and the cluster). `area` keeps the finer grouping of the public catalog (`container`, `network`, `storage`, `control-plane`, `application`, ...). Cards that no engine card runs yet (Go detectors, `planned` cards) keep `container` or `application` as their level until they move to engine cards (step 4 for the Go detectors). The catalog test checks that a card's level is one of the levels of the engine cards running its mode.

### Predictability

Unchanged from `failures/README.md`: `predictable` only with `predict.possible: yes`; a `partial` card stays `detect_only` until a test shows a lead time and moves it to `yes`. `predictability` is what Ruptura promises for the failure; `engine[].kind` is what the engine runs today. A `predictable` card can still have only `detected` rules while its forecast waits for a proof.

### Adversary

Every claim is measured against what a team would run without Ruptura. A card has no `adversary` field: the adversary is derived from the card with one rule.

- `predictable` cards: `predict_linear` on the same `usage` and `capacity` (for a `deadline` rule, the same time left against the same warning window).
- `detect_only` cards: the alert rule listed first in `sources` (kubernetes-mixin, node-mixin, OpenShift defaults).
- A card with no alert rule in `sources` has no adversary yet, and cannot be moved to `tested` until one is named.

A field is added only for a card whose adversary cannot follow this rule.

### Audit

An optional `audit` block makes a card a risk of the reliability audit report. It names the configuration or state that makes the failure a risk and how its deadline is computed; the computation itself is Go code in the engine, one tested function per `deadline` value, so no formula lives in YAML.

```yaml
  audit:
    id: N1                  # stable risk id in reports: W (workload), N (node), NS (namespace), C (cluster)
    kind: deadline          # deadline (a date computed on data) or finding (configuration, no date)
    condition: Node filesystem free space falls steadily
    deadline: trend_to_limit   # trend_to_limit or peak_vs_limit; none for a finding
    minHistory: 6h          # history a target needs before a deadline is shown
```

Below `minHistory`, or when the deadline would be more than three times the observed history away, the risk is reported as calibrating: what is observed now, no date, and when a date will be available. A finding never has a date and is never worded as a prediction.

### Action

One `action` per card. Both files have one and the texts differ; the engine text is the one users see in alerts.

## Mapping: public cards, engine cards, Go detectors

Engine cards are named with their `kind`. A Go detector is listed only when no engine card runs the failure. `young_detect.go` is the early estimate of `saturation` for pods younger than 10 minutes, off by default (`RUPTURA_YOUNG_OOM`). 46 public cards have engine cards (the 50 engine cards all map to a public card), 20 run only through Go detectors, 6 are `planned` and run nowhere.

| Public card | Level | Area | Predictability | Status | Engine card(s) | Go detector |
|---|---|---|---|---|---|---|
| `memory-leak-to-oom` | container | container | `predictable` | tested | — | `saturation.go`, `young_detect.go` |
| `accelerating-memory-growth` | container | container | `predictable` | tested | — | `saturation.go`, `young_detect.go` |
| `sudden-memory-spike` | container | container | `detect_only` | implemented | — | `rollout_oom.go` |
| `oom-crash-loop` | container | container | `predictable` | implemented | — | `recurrence.go` |
| `crash-loop` | container | container | `detect_only` | tested | — | `api/handlers_failures.go` |
| `recurrent-failure` | container | container | `predictable` | tested | — | `recurrence.go` |
| `cpu-throttling` | container | container | `detect_only` | implemented | — | `condition.go` |
| `liveness-probe-restarts` | pod | container | `detect_only` | implemented | `liveness-probe-restarts` (detected) | — |
| `readiness-probe-failing` | pod | container | `detect_only` | implemented | `readiness-probe-failing` (detected) | — |
| `config-error-at-start` | pod | container | `detect_only` | implemented | `config-error-at-start` (detected) | — |
| `init-container-failing` | pod | container | `detect_only` | implemented | `init-container-failing` (detected) | — |
| `pid-exhaustion` | pod | container | `predictable` | implemented | `pid-exhaustion-node` (predicted), `pid-exhaustion-pod` (predicted) | — |
| `image-pull-failure` | pod | pod | `detect_only` | tested | — | `events.go` |
| `invalid-image-name` | pod | pod | `detect_only` | implemented | — | `events.go` |
| `volume-mount-failure` | pod | pod | `detect_only` | tested | — | `events.go` |
| `volume-attach-failure` | pod | pod | `detect_only` | implemented | — | `events.go` |
| `unschedulable-pod` | pod | pod | `detect_only` | implemented | — | `events.go` |
| `sandbox-creation-failure` | pod | pod | `detect_only` | implemented | — | `events.go` |
| `replica-divergence` | pod | pod | `predictable` | tested | — | `divergence.go` |
| `eviction-node-memory-pressure` | pod | pod | `predictable` | implemented | `eviction-node-memory-pressure` (detected) | — |
| `ephemeral-storage-eviction` | pod | pod | `predictable` | implemented | `ephemeral-storage-eviction` (predicted) | — |
| `pod-stuck-terminating` | pod | pod | `detect_only` | implemented | `pod-stuck-terminating` (detected) | — |
| `replicas-unavailable` | workload | workload | `detect_only` | implemented | — | `replicas.go` |
| `statefulset-replicas-unavailable` | workload | workload | `detect_only` | implemented | — | `replicas.go` |
| `daemonset-pods-missing` | workload | workload | `detect_only` | implemented | — | `replicas.go` |
| `rollout-stuck` | workload | workload | `detect_only` | tested | — | `rollout_oom.go` |
| `release-memory-regression` | workload | workload | `predictable` | implemented | — | `release.go` |
| `hpa-maxed-out` | workload | workload | `predictable` | tested | `hpa-maxed-out` (detected) | — |
| `job-failed` | workload | workload | `detect_only` | tested | `job-failed` (detected) | — |
| `cronjob-not-running` | workload | workload | `detect_only` | implemented | `cronjob-not-running` (detected) | — |
| `pdb-blocks-drain` | workload | workload | `detect_only` | implemented | `pdb-blocks-drain` (detected) | — |
| `node-not-ready` | node | node | `detect_only` | implemented | `node-condition` (detected) | — |
| `node-readiness-flapping` | node | node | `detect_only` | implemented | `node-readiness-flapping` (detected) | — |
| `node-memory-pressure` | node | node | `predictable` | implemented | `node-condition` (detected) | — |
| `node-memory-exhaustion` | node | node | `predictable` | implemented | `node-memory-exhaustion` (predicted) | — |
| `node-disk-pressure` | node | node | `predictable` | implemented | `node-condition` (detected) | — |
| `node-pid-pressure` | node | node | `predictable` | implemented | `node-condition` (detected) | — |
| `node-filesystem-filling` | node | node | `predictable` | implemented | `node-filesystem-filling` (predicted) | — |
| `inode-exhaustion` | node | node | `predictable` | implemented | `inode-exhaustion` (predicted) | — |
| `too-many-pods` | node | node | `predictable` | implemented | `too-many-pods` (predicted) | — |
| `clock-not-synchronised` | node | node | `detect_only` | implemented | `clock-not-synchronised` (detected) | — |
| `conntrack-table-full` | node | node | `predictable` | implemented | `conntrack-table-full` (predicted) | — |
| `node-capacity-exhausted` | node | node | `predictable` | implemented | `node-capacity-cpu` (predicted), `node-capacity-memory` (predicted) | — |
| `service-without-endpoints` | workload | network | `detect_only` | implemented | `service-without-endpoints` (detected) | — |
| `dependency-call-failures` | workload | network | `detect_only` | implemented | `dependency-call-failures` (detected) | — |
| `dns-resolution-failures` | cluster | network | `detect_only` | implemented | `dns-resolution-failures` (detected) | — |
| `tcp-retransmits` | node | network | `detect_only` | implemented | `tcp-retransmits` (detected) | — |
| `network-policy-blocks-traffic` | namespace | network | `detect_only` | implemented | `network-policy-drops-cilium` (detected), `network-policy-drops-calico` (detected), `network-policy-drops-ovn` (detected) | — |
| `route-without-backend` | workload | network | `detect_only` | implemented | `route-without-backend` (detected) | — |
| `pvc-pending` | workload | storage | `detect_only` | implemented | `pvc-pending` (detected) | — |
| `persistent-volume-filling` | workload | storage | `predictable` | implemented | `persistent-volume-filling` (predicted) | — |
| `persistent-volume-errors` | cluster | storage | `detect_only` | implemented | `persistent-volume-errors` (detected) | — |
| `resource-quota-exhausted` | namespace | namespace | `predictable` | implemented | `resource-quota-exhausted` (predicted) | — |
| `admission-refused` | namespace | namespace | `detect_only` | implemented | — | `events.go` |
| `webhook-failing` | cluster | control-plane | `detect_only` | implemented | `webhook-failing` (detected) | — |
| `apiserver-errors-latency` | cluster | control-plane | `detect_only` | implemented | `apiserver-errors-latency` (detected) | — |
| `etcd-database-quota` | cluster | control-plane | `predictable` | implemented | `etcd-database-quota` (predicted) | — |
| `etcd-slow-disk` | cluster | control-plane | `detect_only` | implemented | `etcd-slow-disk` (detected) | — |
| `etcd-member-down` | cluster | control-plane | `detect_only` | implemented | `etcd-member-down` (detected) | — |
| `certificate-expiry` | node | cluster | `predictable` | implemented | `kubelet-client-certificate` (deadline), `kubelet-server-certificate` (deadline), `kubelet-certificate-renewal-errors` (detected) | — |
| `cluster-certificate-expiry` | cluster | cluster | `predictable` | planned | — | — |
| `cluster-operator-degraded` | cluster | cluster | `detect_only` | implemented | `cluster-operator-degraded` (detected), `cluster-operator-down` (detected) | — |
| `machine-config-pool-degraded` | cluster | cluster | `detect_only` | implemented | `machine-config-pool-degraded` (detected) | — |
| `operator-install-failed` | cluster | cluster | `detect_only` | implemented | `operator-install-failed` (detected) | — |
| `monitoring-target-down` | cluster | cluster | `detect_only` | implemented | `monitoring-target-down` (detected) | — |
| `dependency-failure-cascade` | application | application | `detect_only` | planned | — | — |
| `error-budget-burn` | workload | application | `detect_only` | implemented | `error-budget-burn` (detected) | — |
| `log-exception-burst` | workload | application | `detect_only` | implemented | `log-exception-burst` (detected) | — |
| `namespace-without-limitrange` | namespace | namespace | `detect_only` | planned | — | — |
| `cluster-n-minus-1-capacity` | cluster | cluster | `detect_only` | planned | — | — |
| `memory-limit-below-peak` | workload | container | `detect_only` | planned | — | — |
| `pod-without-memory-limit` | workload | pod | `detect_only` | planned | — | — |

Go code that runs outside any card:

- `beyond.go`, mode `memory_beyond_usual`: pods with no memory limit growing past the usual level of their workload. Information only (`notice` in `/api/v2/fleet`), because no failure follows. No public card.
- `journal:` (restarts, evictions, CrashLoopBackOff, full PVCs) and `roles:` feed the detectors above; `signals:` holds the memory saturation and CPU throttling queries.

## Decisions (13 December 2026)

1. **Level.** `level` takes the engine value; the finer public value moved to `area`. 22 cards changed level.
2. **Predictable cards the engine only detects.** `hpa-maxed-out`, `eviction-node-memory-pressure`, `node-memory-pressure`, `node-disk-pressure`, `node-pid-pressure` stay `predictable`; `engine[].kind` (`detected`) says what the engine runs today.
3. **`dependency-failure-cascade`** is `planned` until the code that runs it is named.
4. **`memory_beyond_usual`** gets a public card for pods without a memory limit in step 4.
5. **`certificate-expiry`** now covers the kubelet certificates the engine watches; Secret certificates and API server client certificates are the new `planned` card `cluster-certificate-expiry`.
6. **Adversary** stays derived from the card, see "Adversary".
