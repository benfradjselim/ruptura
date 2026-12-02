"""Prometheus predict_linear as a bench detector.

Mirrors `predict_linear(x[window:step], horizon) > limit`: at each step, an
ordinary least squares line through the samples of the last `window` seconds,
extrapolated `horizon` seconds past the current time, compared with the limit.
Prometheus evaluates the regression relative to the evaluation time, which
this does too, and its window is left-open, (t - window, t], since Prometheus 3.
"""
from collections import deque

from ruptura_bench.replay import Warning


class PredictLinear:
    def __init__(self, experiment=None, window=600.0, horizon=1800.0, role="memory.usage", failure_type="oom_killed"):
        self.window, self.horizon, self.role, self.failure_type = window, horizon, role, failure_type
        self.points = {}

    def reset(self, seed):
        self.points = {}

    def step(self, t, values, limits, events):
        out = []
        for (obj, role), v in sorted(values.items()):
            if role != self.role:
                continue
            q = self.points.setdefault(obj, deque())
            q.append((t, v))
            # Prometheus 3 range selectors are left-open: (t - window, t].
            while q and q[0][0] <= t - self.window:
                q.popleft()
            limit = limits.get((obj, role))
            if limit is None or len(q) < 2:
                continue
            n = len(q)
            xs = [p[0] - t for p in q]
            ys = [p[1] for p in q]
            mx, my = sum(xs) / n, sum(ys) / n
            sxx = sum((x - mx) ** 2 for x in xs)
            if sxx == 0:
                continue
            slope = sum((x - mx) * (y - my) for x, y in zip(xs, ys)) / sxx
            intercept = my - slope * mx
            if intercept + slope * self.horizon > limit:
                out.append(Warning(t, obj, self.failure_type))
        return out
