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


def live_firings(path):
    out, workload = set(), None
    for line in open(path):
        m = re.search(r'pod="([^"]+)"', line)
        if m:
            workload = p05.workload_of_pod(m.group(1))
        for _, t in re.findall(r"([0-9.e+-]+) @\[([0-9.]+)\]", line):
            if workload:
                out.add((round(float(t)), workload))
    return out


def test_replay_matches_live_predict_linear(tmp_path):
    ids = p05.convert(RAW, tmp_path)
    assert ids, "the converter wrote no experiment"
    replayed = set()
    for i in ids:
        exp = read_experiment(tmp_path / i)
        replayed |= {(round(w.t), p05.workload_of_pod(w.object.split("/", 1)[1])) for w in replay.run(PredictLinear(), exp)}
    # Live firings are per series too; both sides are compared per workload and instant.
    live = live_firings(os.path.join(RAW, "pl.txt"))
    union = live | replayed
    agreement = len(live & replayed) / len(union) if union else 1.0
    assert agreement >= MIN_AGREEMENT, f"agreement {agreement:.3f}: live {len(live)}, replayed {len(replayed)}, both {len(live & replayed)}"
