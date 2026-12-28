package api

import (
	"fmt"
	"math"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// Notice is an unusual behavior that no known failure follows. It is
// information: it changes no state, risk or count and has no deadline.
type Notice struct {
	Mode       string   `json:"mode"`
	Pod        string   `json:"pod,omitempty"`
	Evidence   []string `json:"evidence"`
	Suggestion string   `json:"suggestion"`
}

// UnusualSource reports memory growth past a usual level on pods with no limit.
type UnusualSource interface {
	Unusual(workload string, now time.Time) (failuremodes.Estimate, bool)
}

// workloadNotice returns the notice of a workload, or nil when its memory stays
// further than riskHorizon from its usual level.
func (h *Handlers) workloadNotice(workload string, now time.Time) *Notice {
	source, ok := h.failureModes.(UnusualSource)
	if !ok {
		return nil
	}
	est, ok := source.Unusual(workload, now)
	if !ok || est.ETF > riskHorizon {
		return nil
	}
	return &Notice{
		Mode: string(est.Mode),
		Pod:  est.Pod,
		Evidence: []string{
			"No memory limit set",
			fmt.Sprintf("Memory at %d%% of its usual level of %d MiB (%s)", int(math.Round(est.Usage*100)), mebibytes(est.Ceiling), est.CeilingSource),
		},
		Suggestion: "Set a memory limit, or find why memory grows past its usual level",
	}
}

// mebibytes rounds bytes to whole MiB.
func mebibytes(bytes float64) int {
	return int(math.Round(bytes / 1024 / 1024))
}
