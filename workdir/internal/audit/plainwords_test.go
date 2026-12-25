package audit

import (
	"strings"
	"testing"
	"time"
)

func TestW2_NoDateForAContainerAlreadyKilledInALoop(t *testing.T) {
	tests := []struct {
		name      string
		container Container
		want      int
	}{
		{"never killed", Container{}, 1},
		{"killed once long ago", Container{Restarts: 1, LastReason: "OOMKilled", LastEndedAt: now.Add(-20 * 24 * time.Hour)}, 1},
		{"killed again minutes ago", Container{Restarts: 299, LastReason: "OOMKilled", LastEndedAt: now.Add(-7 * time.Minute)}, 0},
		{"waiting after a kill", Container{Restarts: 9, LastReason: "OOMKilled", Waiting: "CrashLoopBackOff", LastEndedAt: now.Add(-time.Minute)}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := peakCluster(0.95, 48*time.Hour, tt.container)
			series := cluster.Series.ContainerMem["shop/api-1/app"]
			series[5].Ratio = 0.95 * gib // the 99th percentile needs two peaks
			risks, _, _ := Evaluate(cluster)
			got := 0
			for _, r := range risks {
				if r.ID == "W2" {
					got++
				}
			}
			if got != tt.want {
				t.Fatalf("got %d peak risks, want %d", got, tt.want)
			}
		})
	}
}

func TestHuman_CountsOneMinuteInTheSingular(t *testing.T) {
	tests := []struct {
		in         time.Duration
		want, inFr string
	}{
		{10 * time.Second, "1 minute", "1 minute"},
		{time.Minute, "1 minute", "1 minute"},
		{2 * time.Minute, "2 minutes", "2 minutes"},
		{3 * time.Hour, "3 hours", "3 heures"},
	}
	for _, tt := range tests {
		if got := Human(tt.in); got != tt.want || translate(LangFrench, got) != tt.inFr {
			t.Errorf("%s: got %q, in French %q", tt.in, got, translate(LangFrench, got))
		}
	}
}

func TestGaps_MissingSeriesSayWhatWasNotChecked(t *testing.T) {
	for _, s := range RequiredSeries {
		reason := missingSeries(s.Risks)
		french := translate(LangFrench, reason)
		if french == reason || strings.Contains(french, s.Risks) {
			t.Errorf("%s: not translated: %q", s.Name, french)
		}
		for _, id := range []string{"W1", "W2", "W3", "N1", "N2", "NS1"} {
			if strings.Contains(reason, id) {
				t.Errorf("%s: internal name %s in %q", s.Name, id, reason)
			}
		}
	}
}
