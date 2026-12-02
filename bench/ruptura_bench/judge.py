"""Judge of the replay bench (learning-engine.md section 13).

A prediction is a pair (lead, window): at instant p a detector says whether a
failure of a type starts on an object in [p + lead, p + lead + window]. Each
object's timeline is cut into consecutive windows of length `window`; window
[a, a + window) is judged at p = a - lead. The detector predicts positive when
it emitted a warning of that type for that object in (p - step, p].
Accuracy is never computed.
"""
from dataclasses import dataclass

MIN_FAILURES_PER_TYPE = 20


@dataclass(frozen=True)
class Counts:
    tp: int = 0
    fp: int = 0
    tn: int = 0
    fn: int = 0
    removed: int = 0  # failures too close to their injection for this lead

    def _ratio(self, a, b):
        return a / (a + b) if a + b else None

    @property
    def recall(self):
        return self._ratio(self.tp, self.fn)

    @property
    def precision(self):
        return self._ratio(self.tp, self.fp)

    @property
    def specificity(self):
        return self._ratio(self.tn, self.fp)

    @property
    def npv(self):
        return self._ratio(self.tn, self.fn)

    def measures(self):
        r, p, s, n = self.recall, self.precision, self.specificity, self.npv
        informedness = r + s - 1 if None not in (r, s) else None
        markedness = p + n - 1 if None not in (p, n) else None
        f1 = 2 * p * r / (p + r) if None not in (p, r) and p + r else None
        return {
            "recall": r, "precision": p, "specificity": s, "npv": n,
            "informedness_x_recall": informedness * r if informedness is not None else None,
            "f_measure": f1,
            "markedness_x_precision": markedness * p if markedness is not None else None,
        }


# Ranking measure and tie-break per card severity (section 13.2).
SEVERITY_MEASURE = {
    "critical": ("informedness_x_recall", "recall"),
    "warning": ("f_measure", "precision"),
    "info": ("markedness_x_precision", "precision"),
}


def score(experiment, warnings, failure_type, lead, window, step):
    """Counts for one experiment, failure type and pair. Times in seconds."""
    series_t = sorted({r[0] for r in experiment.series})
    if not series_t:
        return Counts()
    start, end = series_t[0], series_t[-1]
    objects = sorted({r[1] for r in experiment.series})
    injections = {}
    for i in experiment.labels.get("injections", []):
        injections.setdefault(i["object"], []).append(i["start"])
    failures, excluded, removed = {}, {}, 0
    for f in experiment.labels.get("failures", []):
        if f["type"] != failure_type:
            continue
        # An injection targets an object or its workload (a fault Deployment
        # injects into each of its pods).
        target = injections.get(f["object"], []) + injections.get(f.get("workload"), [])
        before = [i for i in target if i <= f["start"]]
        if before and f["start"] - max(before) < lead:
            # Rule 13.7.2: not predictable at this lead; its window is not scored.
            removed += 1
            excluded.setdefault(f["object"], []).append(f["start"])
            continue
        failures.setdefault(f["object"], []).append(f["start"])
    warned = {}
    for w in warnings:
        if w.failure_type == failure_type:
            warned.setdefault(w.object, []).append(w.t)
    tp = fp = tn = fn = 0
    for obj in objects:
        starts, times = failures.get(obj, []), warned.get(obj, [])
        skip = excluded.get(obj, [])
        a = start + lead  # the first window judged at an instant with data
        while a + window <= end:
            p = a - lead
            if any(a <= s < a + window for s in skip):
                a += window
                continue
            actual = any(a <= s < a + window for s in starts)
            predicted = any(p - step < t <= p for t in times)
            if actual and predicted:
                tp += 1
            elif predicted:
                fp += 1
            elif actual:
                fn += 1
            else:
                tn += 1
            a += window
    return Counts(tp, fp, tn, fn, removed)


def add(counts):
    """Sums counts over experiments."""
    total = Counts()
    for c in counts:
        total = Counts(total.tp + c.tp, total.fp + c.fp, total.tn + c.tn, total.fn + c.fn, total.removed + c.removed)
    return total


def enough(failure_count):
    """A type is ranked only with at least MIN_FAILURES_PER_TYPE failures."""
    return failure_count >= MIN_FAILURES_PER_TYPE
