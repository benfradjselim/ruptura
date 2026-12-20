package failuremodes

import "math"

// leakLoop joins the memory saturation forecast of a workload and the rhythm of
// its OOM kills into one forecast: the pod is killed again and again because it
// leaks. The leak is the cause, so saturation stays the mode and the rhythm
// becomes its evidence; the next kill comes at the earlier of the two dates,
// and ByRhythm says which one.
// It returns a new estimate and changes neither argument.
func leakLoop(saturation, rhythm Estimate) Estimate {
	out := saturation
	out.Reason, out.Interval, out.Failures = OOMReason, rhythm.Interval, rhythm.Failures
	out.Confidence = math.Max(saturation.Confidence, rhythm.Confidence)
	if rhythm.ETF < out.ETF {
		out.ETF, out.ByRhythm = rhythm.ETF, true
	}
	// Bounds stay around the date shown; zero still means unknown.
	if out.ETFEarly > out.ETF {
		out.ETFEarly = out.ETF
	}
	if out.ETFLate != 0 && out.ETFLate < out.ETF {
		out.ETFLate = out.ETF
	}
	return out
}

// LeakLoop reports whether an estimate is a saturation forecast joined with
// the rhythm of the OOM kills it causes.
func (e Estimate) LeakLoop() bool {
	return e.Mode == ModeSaturation && e.Reason == OOMReason && e.Failures > 0
}
