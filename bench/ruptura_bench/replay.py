"""Replays an experiment through a detector, one time step at a time, past only.

A detector is any object with:
    reset(seed: int) -> None
    step(t: float, values: dict[(object, role)] -> float,
         limits: dict[(object, role)] -> float, events: list) -> list[Warning]
"""
import random
from dataclasses import dataclass


@dataclass(frozen=True)
class Warning:
    t: float
    object: str
    failure_type: str
    eta: float = 0.0
    eta_early: float = 0.0
    eta_late: float = 0.0
    confidence: float = 0.0


def _seconds(resolution):
    units = {"s": 1, "m": 60, "h": 3600}
    return float(resolution[:-1]) * units[resolution[-1]]


def clock(experiment):
    """The instants a detector is evaluated at. With a period and a resolution in
    the manifest, a regular clock over the whole period, as Prometheus and the
    engine evaluate: a detector keeps running when no series has a new sample.
    Otherwise, the instants where a sample or an event exists."""
    period = experiment.manifest.get("period") if hasattr(experiment, "manifest") else None
    windows = experiment.manifest.get("windows", []) if hasattr(experiment, "manifest") else []
    if period and windows and windows[0].get("resolution"):
        step = _seconds(windows[0]["resolution"])
        n = int((period["end"] - period["start"]) // step)
        return [period["start"] + i * step for i in range(n + 1)]
    return sorted({r[0] for r in experiment.series} | {r[0] for r in experiment.events})


def steps(experiment):
    """Yields (t, values, limits, events) in time order. Limits carry forward."""
    times = clock(experiment)
    series = {}
    for t, obj, role, value in experiment.series:
        series.setdefault(t, {})[(obj, role)] = value
    limit_rows = sorted(experiment.limits)
    events = {}
    for row in experiment.events:
        events.setdefault(row[0], []).append(row)
    current_limits, li = {}, 0
    for t in times:
        while li < len(limit_rows) and limit_rows[li][0] <= t:
            _, obj, role, limit = limit_rows[li]
            current_limits[(obj, role)] = limit
            li += 1
        yield t, dict(series.get(t, {})), dict(current_limits), list(events.get(t, []))


def run(detector, experiment, seed=0):
    """Runs a detector over an experiment and returns its warnings, time ordered.
    Each step gets copies, so a detector cannot change what later steps see."""
    detector.reset(seed)
    out = []
    for t, values, limits, events in steps(experiment):
        for w in detector.step(t, values, limits, events) or []:
            if w.t != t:
                raise ValueError(f"detector returned a warning dated {w.t} at step {t}")
            out.append(w)
    return out


class _Scrambled:
    """The experiment with every value and label after cutoff replaced: series
    by noise, events dropped, failures after cutoff moved at random."""

    def __init__(self, experiment, cutoff, seed):
        rng = random.Random(seed)
        self.manifest = experiment.manifest
        self.series = [(t, o, r, v if t <= cutoff else rng.uniform(0, 2 * abs(v) + 1)) for t, o, r, v in experiment.series]
        self.limits = experiment.limits
        self.events = [e for e in experiment.events if e[0] <= cutoff]
        end = max(r[0] for r in experiment.series)
        failures = []
        for f in experiment.labels.get("failures", []):
            if f["start"] > cutoff:
                f = dict(f, start=rng.uniform(cutoff, end))
            failures.append(f)
        self.labels = dict(experiment.labels, failures=failures)


def leak_check(make_detector, experiment, seed=0, cutoff=None):
    """Causality check. make_detector(experiment) builds the detector; it is built
    once on the experiment and once on a copy where everything after cutoff,
    series and labels, is replaced. Warnings up to cutoff must be the same.
    Returns (ok, cutoff)."""
    times = sorted({r[0] for r in experiment.series})
    if cutoff is None:
        cutoff = times[len(times) // 2]
    scrambled = _Scrambled(experiment, cutoff, seed + 1)
    before = [w for w in run(make_detector(experiment), experiment, seed) if w.t <= cutoff]
    after = [w for w in run(make_detector(scrambled), scrambled, seed) if w.t <= cutoff]
    return before == after, cutoff
