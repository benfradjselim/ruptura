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
