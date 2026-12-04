// Command ruptura-replay replays memory readings through the engine's own
// failure-mode tracker, for the offline replay bench. It reads one JSON object
// per line on stdin, a reading of one workload at one poll:
//
//	{"t": <unix seconds>, "workload": "ns/Deployment/name", "pod": "ns/pod",
//	 "usage": <bytes>, "limit": <bytes>, "restarts": <n>, "oom": <bool>}
//
// and writes one JSON object per line on stdout, the engine's answer at that
// poll: whether a predicted result (saturation or recurrent failure) has an
// ETA within the horizon. It drives failuremodes.Tracker as the engine's poll
// loop does (Observe, ObserveOOM, Prune); the API layer is not replayed.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// podTTL matches the engine's failureModePodTTL.
const podTTL = 10 * time.Minute

type reading struct {
	T        float64 `json:"t"`
	Workload string  `json:"workload"`
	Pod      string  `json:"pod"`
	Usage    float64 `json:"usage"`
	Limit    float64 `json:"limit"`
	Restarts int     `json:"restarts"`
	OOM      bool    `json:"oom"`
}

type answer struct {
	T        float64 `json:"t"`
	Workload string  `json:"workload"`
	Firing   bool    `json:"firing"`
	Mode     string  `json:"mode,omitempty"`
	ETASec   float64 `json:"eta_s,omitempty"`
}

// predicted lists the modes the API reports as predicted, with an ETA.
var predicted = map[failuremodes.Mode]bool{
	failuremodes.ModeSaturation:       true,
	failuremodes.ModeRecurrentFailure: true,
}

func main() {
	horizon := flag.Duration("horizon", 30*time.Minute, "fire when a predicted ETA is within this horizon")
	flag.Parse()
	if err := replay(os.Stdin, os.Stdout, *horizon); err != nil {
		fmt.Fprintln(os.Stderr, "ruptura-replay:", err)
		os.Exit(1)
	}
}

func replay(in io.Reader, out io.Writer, horizon time.Duration) error {
	tracker := failuremodes.NewTracker()
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 1<<16), 1<<20)
	enc := json.NewEncoder(out)
	line := 0
	for scanner.Scan() {
		line++
		var r reading
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
		if r.Workload == "" || r.Pod == "" || math.IsNaN(r.T) {
			return fmt.Errorf("line %d: workload, pod and t are required", line)
		}
		now := time.Unix(0, int64(r.T*float64(time.Second)))
		tracker.Observe(r.Workload, r.Pod, now, r.Usage, r.Limit, r.Restarts)
		tracker.ObserveOOM(r.Workload, r.Pod, r.OOM, now)
		tracker.Prune(now.Add(-podTTL))
		a := answer{T: r.T, Workload: r.Workload}
		if est, ok := tracker.Worst(r.Workload, now); ok && predicted[est.Mode] && est.ETF > 0 && est.ETF <= horizon {
			a.Firing, a.Mode, a.ETASec = true, string(est.Mode), est.ETF.Seconds()
		}
		if err := enc.Encode(a); err != nil {
			return err
		}
	}
	return scanner.Err()
}
