package failuremodes

import (
	"testing"
	"time"
)

func ramp(start time.Time, n int, step time.Duration, from, rise float64) []Sample {
	out := make([]Sample, n)
	for i := range out {
		out[i] = Sample{At: start.Add(time.Duration(i) * step), Ratio: from + rise*float64(i)}
	}
	return out
}

func TestForecastToLimitSteadyRise(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// 0.5 to 0.7 over 20 hours: 0.01 per hour, 30 hours left.
	samples := ramp(start, 21, time.Hour, 0.5, 0.01)

	got, ok := ForecastToLimit(samples, 0.8)

	if !ok {
		t.Fatal("expected a forecast on a steady rise")
	}
	if got.ETF < 29*time.Hour || got.ETF > 31*time.Hour {
		t.Fatalf("ETF = %v, want about 30h", got.ETF)
	}
	if got.Ratio < 0.69 || got.Ratio > 0.71 {
		t.Fatalf("Ratio = %v, want 0.7", got.Ratio)
	}
}

func TestForecastToLimitRejects(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		samples []Sample
	}{
		{"flat", ramp(start, 30, time.Hour, 0.5, 0)},
		{"falling", ramp(start, 30, time.Hour, 0.8, -0.01)},
		{"too few", ramp(start, 3, time.Hour, 0.5, 0.05)},
		{"single step", append(ramp(start, 15, time.Hour, 0.4, 0), ramp(start.Add(15*time.Hour), 15, time.Hour, 0.7, 0)...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := ForecastToLimit(tt.samples, 0.8); ok {
				t.Fatal("expected no forecast")
			}
		})
	}
}

// steps holds from, then adds rise every gap, n times, sampled every minute
// until total has passed.
func steps(start time.Time, from, rise float64, gap time.Duration, n int, total time.Duration) []Sample {
	var out []Sample
	for at := time.Duration(0); at <= total; at += time.Minute {
		done := int(at / gap)
		if done > n {
			done = n
		}
		out = append(out, Sample{At: start.Add(at), Ratio: from + rise*float64(done)})
	}
	return out
}

// warmSawtooth climbs from 11 to 25 MiB over warm, as a pod warming up, then
// rises from 25 to 39 MiB and drops back every period, against a 50 MiB
// limit: the kindnet series of runs A2R and B2. offset shifts the phase.
func warmSawtooth(start time.Time, warm, period, offset, total time.Duration) []Sample {
	var out []Sample
	for at := time.Duration(0); at <= total; at += time.Minute {
		mib := 11 + 14*at.Minutes()/warm.Minutes()
		if at > warm {
			phase := (at - warm + offset) % period
			mib = 25 + 14*phase.Minutes()/period.Minutes()
		}
		out = append(out, Sample{At: start.Add(at), Ratio: mib / 50})
	}
	return out
}

// quotaSteps is the NS1 plant of run B2 as the audit reads it at now: one pod
// every 40 minutes from 10 to 19 on a quota of 20, own samples every 15
// minutes before Prometheus, then Prometheus points over its 294 minutes.
func quotaSteps(t0 time.Time, now time.Duration) []Sample {
	pods := func(at time.Duration) float64 {
		n := 10 + int(at/(40*time.Minute))
		if n > 19 {
			n = 19
		}
		return float64(n) / 20
	}
	const depth = 294 * time.Minute
	var out []Sample
	for at := time.Duration(0); at < now-depth; at += 15 * time.Minute {
		out = append(out, Sample{At: t0.Add(at), Ratio: pods(at)})
	}
	for at := now - depth; at <= now; at += depth / 120 {
		out = append(out, Sample{At: t0.Add(at), Ratio: pods(at)})
	}
	return out
}

func TestForecastToLimitStepsStillRising(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// One pod every 40 minutes on a quota of 20, 16 minutes after the 9th step.
	samples := steps(start, 0.5, 0.05, 40*time.Minute, 9, 6*time.Hour+16*time.Minute)

	if _, ok := ForecastToLimit(samples, 0.6); !ok {
		t.Fatal("expected a forecast while the steps go on")
	}
}

func TestForecastToLimitLeakUnderGCSawtooth(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// The troughs rise from 0.3 to 0.6 over 6 hours; the collector adds a 0.08
	// sawtooth every 20 minutes on top.
	var samples []Sample
	for at := time.Duration(0); at <= 6*time.Hour; at += time.Minute {
		phase := (at % (20 * time.Minute)).Minutes() / 20
		samples = append(samples, Sample{At: start.Add(at), Ratio: 0.3 + 0.3*at.Hours()/6 + 0.08*phase})
	}

	if _, ok := ForecastToLimit(samples, 0.6); !ok {
		t.Fatal("expected a forecast on a leak under a collector sawtooth")
	}
}

func TestForecastToLimitRejectsStoppedSteps(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		samples []Sample
	}{
		{"12 steps then flat 70 min", steps(start, 0.3, 0.05, 40*time.Minute, 12, 8*time.Hour+70*time.Minute)},
		{"12 steps then flat 90 min", steps(start, 0.3, 0.05, 40*time.Minute, 12, 8*time.Hour+90*time.Minute)},
		// Run B2 NS1: flat at 19 of 20 since t0 + 6 h.
		{"run B2 NS1 at t0 + 7 h 05", quotaSteps(start, 7*time.Hour+5*time.Minute)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := ForecastToLimit(tt.samples, 0.6); ok {
				t.Fatalf("expected no forecast, got ETF %v", got.ETF)
			}
		})
	}
}

// The audit reads W3 only from FloorContainerTrend (2 h) on: shorter, a ramp of
// a slow sawtooth cannot be told from a leak.
func TestForecastToLimitRejectsSawtooth(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, warm := range []time.Duration{10, 20, 30} {
		for _, period := range []time.Duration{20, 30, 40, 60} {
			for offset := time.Duration(0); offset < period; offset += 5 {
				for _, total := range []time.Duration{120, 150, 180, 240} {
					samples := warmSawtooth(start, warm*time.Minute, period*time.Minute, offset*time.Minute, total*time.Minute)
					if got, ok := ForecastToLimit(samples, 0.6); ok {
						t.Errorf("warm %dm period %dm offset %dm over %dm: got ETF %v, want none", warm, period, offset, total, got.ETF)
					}
				}
			}
		}
	}
}

func TestDownsampleKeepsEnds(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	samples := ramp(start, 1000, time.Minute, 0, 0.001)
	// Reverse to check sorting.
	for i, j := 0, len(samples)-1; i < j; i, j = i+1, j-1 {
		samples[i], samples[j] = samples[j], samples[i]
	}

	got := downsample(samples, 120)

	if len(got) != 120 {
		t.Fatalf("len = %d, want 120", len(got))
	}
	if !got[0].at.Equal(start) || !got[119].at.Equal(start.Add(999*time.Minute)) {
		t.Fatalf("ends not kept: %v .. %v", got[0].at, got[119].at)
	}
}
