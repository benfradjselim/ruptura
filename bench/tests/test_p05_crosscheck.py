"""Wiring test 2: replaying the P test's series through the bench's
predict_linear fires at the instants Prometheus's own predict_linear fired
during the run (pl.txt). Needs the raw files: P05_DIR=<dir> python3 -m pytest.
"""
import os
import re

import pytest

from ruptura_bench import replay
from ruptura_bench.converters import p05
from ruptura_bench.detectors.predict_linear import PredictLinear
from ruptura_bench.experiment import read_experiment

RAW = os.environ.get("P05_DIR")
pytestmark = pytest.mark.skipif(not RAW, reason="P05_DIR not set: raw files of the P test are internal")
# Agreement required between the replay and the live query, on firing instants.
MIN_AGREEMENT = 0.95


WINDOW, LOOKBACK = 600, 300


def live_objects(path):
    """(instant, workload) -> the incarnation object that fired live."""
    out, obj = {}, None
    for line in open(path):
        m = re.search(r'pod="([^"]+)"', line)
        if m:
            cid = re.search(r"crio-([0-9a-f]{12})", line)
            obj = f"{p05.NS}/{m.group(1)}" + (f"#{cid.group(1)}" if cid else "")
        for _, t in re.findall(r"([0-9.e+-]+) @\[([0-9.]+)\]", line):
            if obj:
                out.setdefault((round(float(t)), p05.workload_of_pod(obj.split("/", 1)[1])), obj)
    return out


def explain(missed, samples, limits):
    """Why the replay missed live firings: the three causes checked first."""
    after_death = limit_lookback = small = absent = 0
    for (t, _), obj in missed:
        ts = sorted(samples.get(obj, []))
        if not ts:
            absent += 1
            continue
        window = [x for x in ts if t - WINDOW < x <= t]
        if t > ts[-1] and window:
            after_death += 1
        lt = [x for x in limits.get(obj, []) if x <= t]
        if lt and 0 < t - max(lt) <= LOOKBACK:
            limit_lookback += 1
        if len(window) <= 2:
            small += 1
    return (f"missed {len(missed)}: after the incarnation's last sample with points left in the window {after_death}; "
            f"no limit sample at that instant but one within the 5 min lookback {limit_lookback}; "
            f"window of 2 points or fewer {small}; incarnation absent from the replay {absent}")


def test_replay_matches_live_predict_linear(tmp_path):
    ids = p05.convert(RAW, tmp_path)
    assert ids, "the converter wrote no experiment"
    replayed, samples, limits = set(), {}, {}
    for i in ids:
        exp = read_experiment(tmp_path / i)
        for t, o, _, _ in exp.series:
            samples.setdefault(o, []).append(t)
        for t, o, _, _ in exp.limits:
            limits.setdefault(o, []).append(t)
        replayed |= {(round(w.t), p05.workload_of_pod(w.object.split("/", 1)[1])) for w in replay.run(PredictLinear(), exp)}
    live = live_objects(os.path.join(RAW, "pl.txt"))
    both = set(live) & replayed
    union = set(live) | replayed
    agreement = len(both) / len(union) if union else 1.0
    missed = [(k, o) for k, o in live.items() if k not in replayed]
    # Shown whether the test passes or fails (run-lab.sh prints passed output).
    print(f"W2 agreement {agreement:.4f}: live {len(live)}, replayed {len(replayed)}, both {len(both)}")
    assert agreement >= MIN_AGREEMENT, (f"agreement {agreement:.3f}: live {len(live)}, replayed {len(replayed)}, both {len(both)}; "
                                        + explain(missed, samples, limits))
