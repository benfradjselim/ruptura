# Runs before release 8.10, December 2026

After the failed run of 19 December we changed the judge, the script that scores a run: the first one (`checkpoint.py`) stops reading restarts at the end of the window, the new one (`checkpoint-r2.py`) reads them for 35 more minutes.
The reason is that on 19 December a warning given at 11:52 for a failure at 12:11 counted as false, only because the window ended at 12:00.
The change was decided before R2: it is in commit `2d95b62121557fd95f4282ab6ed74883b321b745` of 19 December 2026, 19:58 UTC, in our private repository, which readers cannot check, and the window of R2 opened on 22 December at 00:00 UTC.

## Results by date

Five runs of part A of the benchmark (memory failures), on the lab: one node, OpenShift, injected faults from
`benchmark-faults.yaml`. Each run is a window of 12 hours, 00:00 to 12:00 UTC, scored once. Failed runs are published like the others.

| Run | Date | Commit | First judge | New judge | Result | Raw output |
|---|---|---|---|---|---|---|
| 19 December | 2026-12-19 | `285e301` | 22 of 32, 1 false | not run | **failed** | [first judge](checkpoint-20261219.txt) |
| A/B of 20 December, A | 2026-12-20 | `d7ff564` | 11 of 26, 10 false | not run | diagnostic, no verdict | [first judge](checkpoint-20261220-a.txt) |
| A/B of 20 December, B | 2026-12-20 | `285e301` | 7 of 26, 8 false | not run | diagnostic, no verdict | [first judge](checkpoint-20261220-b.txt) |
| R2 | 2026-12-22 | `a9c2aa5` | 30 of 31, 2 false | 30 of 31, 0 false | passed | [first judge](checkpoint-20261222.txt), [new judge](checkpoint-20261222-new-judge.txt) |
| R3 | 2026-12-25 | `5e5ad68` | 32 of 32, 3 false | 32 of 32, 0 false | passed | [first judge](checkpoint-20261225.txt), [new judge](checkpoint-20261225-new-judge.txt) |
| R4 | 2026-12-28 | `ab6ff6d` | 32 of 32, 1 false | 32 of 32, 0 false | passed | [first judge](checkpoint-20261228.txt), [new judge](checkpoint-20261228-new-judge.txt) |

Each judge column gives the accel-leak cycles warned, then the false episodes on the cluster in the 12 hours. From R2 on, the new judge decides;
the count of the first judge on the same data is beside it. The runs of 19 and 20 December were scored with the first judge only.

## Criteria

The same two for every release run, written before its data. A run passes with both:

1. accelerating leaks (`accel-leak`): at least 26 of 32 cycles warned (81.25 %), the score of 16 November 2026. The number of cycles can differ, so the share is compared;
2. no false episode on the whole cluster: a saturation forecast due within 30 minutes, with no restart of that workload in the 35 minutes after it starts.

A release run is void if the engine restarts in the window, if the terrain check does not pass before and after, if a script fails, or if a fault has
fewer than 5 cycles. From R3, it is also void when the 30-minute mean of the node load goes above 40, and has a reserve above 24.

The criteria did not change with the judge. One more thing changed at the same time, in the same commit: the API of the engine is read every 15 seconds
instead of 60, so a forecast shown for about a minute is no longer missed by the reading.

## 19 December: **failed**

**What we tested:** the code planned for 8.10.1, `main` after PR #101, against the score of 16 November.

**Result**, window 2026-12-19, 00:00 to 12:00 UTC, API read every 60 s:

- Commit: `285e30195aa998d9e1ad5c1a6eb21f9ab2e33643`
- First judge, `checkpoint.py`: accel-leak 22 of 32 (68.8 %), 1 false episode on the cluster in 12 hours: **failed**

Cycles warned, by `checkpoint.py`:

| Fault | predict_linear 30m/30m | predict_linear 10m/30m | Ruptura saturation | Ruptura + failure memory |
|---|---|---|---|---|
| leak-orders | 19 of 21 | 21 of 21 | 20 of 21 | 21 of 21 |
| step-leak | 20 of 20 | 20 of 20 | 18 of 20 | 20 of 20 |
| accel-leak | 0 of 32 | 32 of 32 | 22 of 32 | 32 of 32 |
| oom-spike | 0 of 68 | 0 of 68 | 0 of 68 | 4 of 68 |
| periodic-spike | 0 of 15 | 0 of 15 | 0 of 15 | 15 of 15 |
| Median lead, minutes | 6.5 | 21.5 | 17.9 | 17.6 |
| False episodes, cluster, 12 h | 3 | 71 | 1 | 8 |

- This run failed, so 8.10.1 was not released on this code. It was not rescored with the new judge.
- The false episode is on `demo-shop/leak-orders`: a forecast shown from 11:52 for a failure expected about 12:11. The kill came at 12:11, after the end of the window, where the first judge does not read restarts. It counts as false under the criteria of this run.
- On most of the lost accel-leak cycles the engine showed another forecast, `recurrent_failure`, in the only place the API has for a workload. With that forecast counted ("Ruptura + failure memory"), 32 of 32 were warned. The criterion does not count it.

**What we corrected next:**

- An A/B run on the next day, to know if PR #101 had caused the loss.
- PR #103 (`7721c34`, `a4954b6`, `933d1e3`): when a leak ends in repeated memory kills, the engine shows the leak and its date, not only the repeated failure.
- The new judge and the reading every 15 seconds, for the runs from R2 on.

## A/B of 20 December: diagnostic, no verdict

**What we tested:** one question, written on 19 December before the data: did PR #101 lower the accel-leak score? Version 8.10.0, without PR #101, and the code of 19 December, with it, ran side by side on the same faults. This run diagnoses; it never decided a release.

**Result**, window 2026-12-20, 00:00 to 12:00 UTC, API read every 60 s:

### A, version 8.10.0

- Commit: `d7ff5643875d0608b5936a41d54c8d69716812c9`
- First judge, `checkpoint.py`: accel-leak 11 of 26 (42.3 %), 10 false episodes on the cluster in 12 hours

Cycles warned, by `checkpoint.py`:

| Fault | predict_linear 30m/30m | predict_linear 10m/30m | Ruptura saturation | Ruptura + failure memory |
|---|---|---|---|---|
| leak-orders | 16 of 17 | 17 of 17 | 17 of 17 | 17 of 17 |
| step-leak | 14 of 14 | 14 of 14 | 14 of 14 | 14 of 14 |
| accel-leak | 4 of 26 | 26 of 26 | 11 of 26 | 26 of 26 |
| oom-spike | 0 of 45 | 1 of 45 | 0 of 45 | 14 of 45 |
| periodic-spike | 1 of 12 | 1 of 12 | 0 of 12 | 12 of 12 |
| Median lead, minutes | 9.0 | 23.5 | 19.1 | 19.1 |
| False episodes, cluster, 12 h | 12 | 88 | 10 | 34 |

### B, the code of 19 December

- Commit: `285e30195aa998d9e1ad5c1a6eb21f9ab2e33643`
- First judge, `checkpoint.py`: accel-leak 7 of 26 (26.9 %), 8 false episodes on the cluster in 12 hours

Cycles warned, by `checkpoint.py`:

| Fault | predict_linear 30m/30m | predict_linear 10m/30m | Ruptura saturation | Ruptura + failure memory |
|---|---|---|---|---|
| leak-orders | 16 of 17 | 17 of 17 | 16 of 17 | 17 of 17 |
| step-leak | 14 of 14 | 14 of 14 | 14 of 14 | 14 of 14 |
| accel-leak | 4 of 26 | 26 of 26 | 7 of 26 | 26 of 26 |
| oom-spike | 0 of 45 | 1 of 45 | 0 of 45 | 15 of 45 |
| periodic-spike | 1 of 12 | 1 of 12 | 0 of 12 | 12 of 12 |
| Median lead, minutes | 9.0 | 23.5 | 19.5 | 18.6 |
| False episodes, cluster, 12 h | 12 | 88 | 8 | 29 |

- Answer: the gap is 4 cycles, and the rule written before the data calls 4 or fewer noise. PR #101 is cleared, at the limit of the rule.
- Both engines are far below the 81.25 % asked of a release, and both have false episodes.
- Reserve: the terrain check made after the window did not pass (`oom-spike` had 9 restarts in 3 hours, 10 are needed), which would make a release run void. It is the same terrain for A and B.
- Reserve: A had about 9 hours of history at the start of the window, B about 44.
- 5 of the 18 false episodes (3 on A, 2 on B) started between 11:40 and 11:47 and were followed by a restart at 12:02, after the window. The new judge was not run on this data.
- On 22 December we read the kill times from Kubernetes. For the alerts we checked, all but one, the container was killed 6 to 21 minutes after the alert, then waited for its image. The judge dates a failure by the restart, which came later, so it counted them as false. We did not change the figures.
- The exception is a real defect of the engine: on `leak-orders`, from 10:44 to 11:29, both engines still showed the forecast of a container that was already dead.

**What we corrected next:**

- Nothing in PR #101. PR #103, already written, was merged after this run.
- `617e06f`: a forecast ends when the memory readings end. This is the defect of 10:44.

## R2: passed

**What we tested:** `main` after PR #103, the correction of the run of 19 December. First run with the new judge.

**Result**, window 2026-12-22, 00:00 to 12:00 UTC, API read every 15 s:

- Commit: `a9c2aa59eeacc66319c4348865e20a3544c6f0ca`
- First judge, `checkpoint.py`: accel-leak 30 of 31 (96.8 %), 2 false episodes on the cluster in 12 hours: **failed**
- New judge, `checkpoint-r2.py`: accel-leak 30 of 31 (96.8 %), 0 false episodes on the cluster in 12 hours: passed (this judge decides)

Cycles warned, by `checkpoint-r2.py`:

| Fault | predict_linear 30m/30m | predict_linear 10m/30m | Ruptura saturation | Ruptura + failure memory |
|---|---|---|---|---|
| leak-orders | 21 of 21 | 21 of 21 | 21 of 21 | 21 of 21 |
| step-leak | 20 of 20 | 20 of 20 | 20 of 20 | 20 of 20 |
| accel-leak | 0 of 31 | 31 of 31 | 30 of 31 | 31 of 31 |
| oom-spike | 0 of 67 | 0 of 67 | 0 of 67 | 10 of 67 |
| periodic-spike | 0 of 14 | 0 of 14 | 0 of 14 | 14 of 14 |
| Median lead, minutes | 7.0 | 22.5 | 17.2 | 17.7 |
| False episodes, cluster, 12 h | 8 | 75 | 0 | 23 |

- The 2 false episodes of the first judge start at 11:54 (`accel-leak`) and 11:55 (`step-leak`). The failures came at 12:04 and 12:12, after the window.
- Reserve on the load: the node (8 cores) had a mean load1 of 21.6 and a maximum of 53.1. No load criterion existed for this run.
- The missed accel-leak cycle is the failure of 05:20 UTC.
- Both judges only count saturation forecasts due within 30 minutes. Outside that criterion the engine showed 40 other false alerts, at any announced time: 38 `memory_beyond_usual` on OpenShift system workloads and 2 `recurrent_failure` on `shop-api`.
- The engine had 34 h 49 min of history at the start of the window.

**What we corrected next:**

- `e6ad28d`: after a restart, the memory of the killed container is ignored. This caused the missed cycle of 05:20.
- `d591926`: a CPU throttling symptom no longer hides the forecast of a leak that was killed recently.
- `e048bc1`: unusual memory is shown as information, not as a failure. These were the 38 `memory_beyond_usual`.

## R3: passed

**What we tested:** the head of PR #104: the corrections made after the A/B and R2, and the new audit report.

**Result**, window 2026-12-25, 00:00 to 12:00 UTC, API read every 15 s:

- Commit: `5e5ad6870db10be7108707a3534c2b6a9df9aad3`
- First judge, `checkpoint.py`: accel-leak 32 of 32 (100.0 %), 3 false episodes on the cluster in 12 hours: **failed**
- New judge, `checkpoint-r2.py`: accel-leak 32 of 32 (100.0 %), 0 false episodes on the cluster in 12 hours: passed (this judge decides)

Cycles warned, by `checkpoint-r2.py`:

| Fault | predict_linear 30m/30m | predict_linear 10m/30m | Ruptura saturation | Ruptura + failure memory |
|---|---|---|---|---|
| leak-orders | 18 of 21 | 21 of 21 | 21 of 21 | 21 of 21 |
| step-leak | 20 of 20 | 20 of 20 | 20 of 20 | 20 of 20 |
| accel-leak | 0 of 32 | 32 of 32 | 32 of 32 | 32 of 32 |
| oom-spike | 0 of 68 | 0 of 68 | 0 of 68 | 2 of 68 |
| periodic-spike | 0 of 14 | 0 of 14 | 0 of 14 | 14 of 14 |
| Median lead, minutes | 7.0 | 21.5 | 17.4 | 18.3 |
| False episodes, cluster, 12 h | 3 | 76 | 0 | 0 |

- Node load: normal. Highest 30-minute mean 7.7, mean of the window 4.1, maximum 16.3.
- The 3 false episodes of the first judge were followed by failures at 12:06, 12:12 and 12:16, after the window.
- Outside the criterion, at any announced time, the engine showed 1 other false alert: a `saturation` forecast on its own workload, `ruptura-h/ruptura`, from 01:50:39 to 01:51:24 UTC, announced 57 minutes ahead. Both judges count the forecasts due within 30 minutes.

**What we corrected next:**

- Nothing in the forecast of memory leaks.
- `3e42bd6` and `b1686aa`: a pod is attributed to its own Deployment, and names are compared whole (`worker-1` is not `worker-10`).
- `c55d735`: a deleted pod no longer counts as a failure.
- Corrections of the audit report, the install and the uninstall, in PR #105.

## R4: passed

**What we tested:** the head of PR #105, the commit planned for 8.10.2.

**Result**, window 2026-12-28, 00:00 to 12:00 UTC, API read every 15 s:

- Commit: `ab6ff6d037b0b4cdc1e60eeeefd02cbf43c75ac6`
- First judge, `checkpoint.py`: accel-leak 32 of 32 (100.0 %), 1 false episode on the cluster in 12 hours: **failed**
- New judge, `checkpoint-r2.py`: accel-leak 32 of 32 (100.0 %), 0 false episodes on the cluster in 12 hours: passed (this judge decides)

Cycles warned, by `checkpoint-r2.py`:

| Fault | predict_linear 30m/30m | predict_linear 10m/30m | Ruptura saturation | Ruptura + failure memory |
|---|---|---|---|---|
| leak-orders | 14 of 21 | 21 of 21 | 21 of 21 | 21 of 21 |
| step-leak | 20 of 20 | 20 of 20 | 20 of 20 | 20 of 20 |
| accel-leak | 0 of 32 | 32 of 32 | 32 of 32 | 32 of 32 |
| oom-spike | 0 of 68 | 0 of 68 | 0 of 68 | 10 of 68 |
| periodic-spike | 0 of 15 | 0 of 15 | 0 of 15 | 15 of 15 |
| Median lead, minutes | 7.0 | 21.5 | 17.8 | 17.9 |
| False episodes, cluster, 12 h | 5 | 73 | 0 | 0 |

- Node load: normal. Highest 30-minute mean 16.5, mean of the window 12.0, maximum 46.9.
- This run decided the release: the new judge was named as the deciding one in the criteria, before the data.
- The first judge counts one false episode, on `demo-shop/accel-leak`: a forecast shown from 11:59 for a failure expected about 10 minutes later. The failure came at 12:10, after the end of the window, where the first judge does not read.
- The engine had 53 hours of history at the start of the window, and did not restart during the run.
- The engine also showed 8 information notices on 6 workloads. A notice is not an alert, and no judge counts it.
- Known gap of the terrain: three console pods of Ruptura had no image, because the images of 8.10.2 were not published yet. The engine and the faults do not depend on them, and the criteria made no exemption for it.

**What we corrected next:**

- Nothing. Version 8.10.2 was released on this commit on 28 December 2026.
