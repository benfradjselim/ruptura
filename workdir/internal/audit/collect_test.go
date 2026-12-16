package audit

import (
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

func TestMergeKeepsOlderOwnSamples(t *testing.T) {
	own := []failuremodes.Sample{{At: now.Add(-5 * time.Hour), Ratio: 1}, {At: now.Add(-30 * time.Minute), Ratio: 2}}
	prom := []failuremodes.Sample{{At: now.Add(-time.Hour), Ratio: 3}, {At: now, Ratio: 4}}

	got := merge(own, prom)

	if len(got) != 3 || got[0].Ratio != 1 || got[2].Ratio != 4 {
		t.Fatalf("merge = %+v", got)
	}
	if len(merge(own, nil)) != 2 {
		t.Fatal("own only")
	}
}
