"""Wiring tests of the bench itself (REPLAY-BENCH design, section 6): 1 known
answer, 3 causality, 4 determinism. Test 2 (cross-check with the P test) needs
its raw files and runs with the converter."""
import random

import pytest

from ruptura_bench import judge, replay
from ruptura_bench.experiment import read_experiment, write_experiment

STEP, LEAD, WINDOW = 30.0, 300.0, 600.0
T0 = 1_796_000_000.0
LIMIT = 128.0


def synthetic(path, objects=60, hours=24, seed=7):
    """Objects leaking to their limit at known times, with injections 20 min before."""
    rng = random.Random(seed)
    series, limits, failures, injections = [], [], [], []
    end = T0 + hours * 3600
    for i in range(objects):
        obj = f"lab/Deployment/w{i}"
        limits.append((T0, obj, "memory.usage", LIMIT))
        kills = sorted(rng.uniform(T0 + 3600, end - 3600) for _ in range(3))
        kills = [k - k % STEP for k in kills]
        for k in kills:
            failures.append({"type": "oom_killed", "object": obj, "start": k})
            injections.append({"fault": "leak", "object": obj, "start": k - 1200, "seed": seed})
        t = T0
        while t <= end:
            nxt = min([k for k in kills if k >= t], default=end + 1)
            value = LIMIT * max(0.2, 1 - (nxt - t) / 1200) if nxt - t <= 1200 else 0.2 * LIMIT
            series.append((t, obj, "memory.usage", value))
            t += STEP
    manifest = {"id": "synthetic", "source": "lab", "licence": "Apache-2.0", "object": {"kind": "Deployment"},
                "clusterProfile": {"distribution": "synthetic"}, "converter": "test", "depth": "standard",
                "injection": {"tool": "script", "seed": seed}, "windows": [{"resolution": "30s", "families": ["metrics"]}]}
    labels = {"failures": failures, "injections": injections, "controls": []}
    write_experiment(path, manifest, labels, series, limits)
    return read_experiment(path)


class Oracle:
    """Knows the labels: warns at p exactly when a failure starts in [p+lead, p+lead+window)."""

    def __init__(self, experiment):
        self.failures = experiment.labels["failures"]

    def reset(self, seed):
        pass

    def step(self, t, values, limits, events):
        objs = {o for o, _ in values}
        return [replay.Warning(t, f["object"], "oom_killed") for f in self.failures
                if f["object"] in objs and t + LEAD <= f["start"] < t + LEAD + WINDOW]


class Coin:
    def __init__(self, experiment=None):
        self.rng = random.Random(0)

    def reset(self, seed):
        self.rng = random.Random(seed)

    def step(self, t, values, limits, events):
        return [replay.Warning(t, o, "oom_killed") for o, _ in sorted(values) if self.rng.random() < 0.5]


class Threshold:
    """Causal: warns when usage is over 80 % of the limit."""

    def __init__(self, experiment=None):
        pass

    def reset(self, seed):
        pass

    def step(self, t, values, limits, events):
        return [replay.Warning(t, o, "oom_killed") for (o, r), v in sorted(values.items()) if v > 0.8 * limits[(o, r)]]


@pytest.fixture(scope="module")
def exp(tmp_path_factory):
    return synthetic(tmp_path_factory.mktemp("exp"))


def counts(exp, detector, seed=0):
    return judge.score(exp, replay.run(detector, exp, seed), "oom_killed", LEAD, WINDOW, STEP)


def test_known_answer(exp):
    m = counts(exp, Oracle(exp)).measures()
    assert m["recall"] == 1 and m["precision"] == 1, m
    c = counts(exp, Coin())
    informedness = c.recall + c.specificity - 1
    assert abs(informedness) < 0.1, (c, informedness)


def test_no_accuracy(exp):
    assert "accuracy" not in counts(exp, Oracle(exp)).measures()


def test_immediate_failures_removed(exp):
    # Injections are 20 min before each failure: at a 30 min lead all are removed.
    c = judge.score(exp, [], "oom_killed", 1800, WINDOW, STEP)
    assert c.removed == len(exp.labels["failures"]) and c.tp + c.fn == 0


def test_causality(exp):
    ok, _ = replay.leak_check(Threshold, exp)
    assert ok, "a causal detector failed the leak check"
    # Cut just before a failure, inside the oracle's lead: it warned on knowledge
    # of what follows the cutoff.
    cut = sorted(f["start"] for f in exp.labels["failures"])[len(exp.labels["failures"]) // 2] - LEAD - STEP
    ok, _ = replay.leak_check(Oracle, exp, cutoff=cut)
    assert not ok, "the leak check missed a detector that reads the labels"


def test_determinism(exp, tmp_path):
    assert replay.run(Coin(), exp, seed=3) == replay.run(Coin(), exp, seed=3)
    again = synthetic(tmp_path / "again")
    assert again.manifest["sha256"] == exp.manifest["sha256"]


def test_hash_mismatch_refused(exp, tmp_path):
    copy = synthetic(tmp_path / "copy")
    (copy.path / "series.parquet").write_bytes(b"corrupt")
    with pytest.raises(Exception):
        read_experiment(copy.path)


def test_sample_interval_measured(exp):
    assert exp.manifest["windows"][0]["sampleInterval"] == {"median": STEP, "max": STEP}
