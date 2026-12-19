package api

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

const (
	degradedETF = 30 * time.Minute
	criticalETF = 10 * time.Minute
	riskHorizon = time.Hour
	// conditionRisk is the risk of a condition that is already happening.
	conditionRisk = 5.0
	maxRisk       = 10.0

	// restartWindow is the period in which restarts count as active instability.
	restartWindow = 30 * time.Minute

	// recentCrashLoopRestarts is the restart count in restartWindow that marks a
	// crash loop. Kubernetes backoff limits a looping pod to about one restart
	// every five minutes.
	recentCrashLoopRestarts = 3
)

// FailureEstimates answers the current time to failure of a workload.
type FailureEstimates interface {
	Worst(workload string, now time.Time) (failuremodes.Estimate, bool)
	RecentRestarts(workload string, now time.Time, window time.Duration) int
}

// SetHorizon sets how long before a failure a workload turns degraded.
func (h *Handlers) SetHorizon(horizon time.Duration) { h.horizon = horizon }

func (h *Handlers) warningHorizon() time.Duration {
	if h.horizon > 0 {
		return h.horizon
	}
	return degradedETF
}

// SetLevelScope sets the level failure results are reported at.
func (h *Handlers) SetLevelScope(scope string) { h.levelScope = scope }

// SetFailureModes wires the failure-mode estimates into the API.
func (h *Handlers) SetFailureModes(f FailureEstimates) { h.failureModes = f }

// noteForecast records a warning that names a future failure.
func (h *Handlers) noteForecast(workload string, est failuremodes.Estimate) {
	if est.ETF <= 0 || est.ETF > h.warningHorizon() {
		return
	}
	if recorder, ok := h.failureModes.(TrackRecorder); ok {
		recorder.NoteForecast(workload, time.Now())
	}
}

func (h *Handlers) workloadEstimate(workload string) (failuremodes.Estimate, bool) {
	if h.failureModes == nil {
		return failuremodes.Estimate{}, false
	}
	return h.failureModes.Worst(workload, time.Now())
}

// stateRestarts returns the restart count used for state classification. Recent
// restarts replace the lifetime count when tracking is active, so a workload
// that recovered does not stay critical forever.
func (h *Handlers) stateRestarts(workload string, lifetime int) int {
	if h.failureModes == nil {
		return lifetime
	}
	now := time.Now()
	if h.failureModes.RecentRestarts(workload, now, restartWindow) >= recentCrashLoopRestarts {
		return crashLoopRestartThreshold
	}
	if source, ok := h.failureModes.(CrashBackOffSource); ok && source.CrashBackOff(workload, now) {
		return crashLoopRestartThreshold
	}
	return 0
}

// CrashBackOffSource reports workloads Kubernetes holds in CrashLoopBackOff,
// which it signals before restarts pile up.
type CrashBackOffSource interface {
	CrashBackOff(workload string, now time.Time) bool
}

// crashLoopRisk is the risk reported for a workload in a detected crash loop.
const crashLoopRisk = 9.0

// applyCrashLoop raises the risk of a workload in a detected crash loop to
// crashLoopRisk so a critical state never reports a zero rupture index. It
// never lowers a higher risk.
func applyCrashLoop(state string, risk float64, restarts int) (string, float64) {
	if restarts < crashLoopRestartThreshold {
		return state, risk
	}
	return state, math.Max(risk, crashLoopRisk)
}

// applyEstimate raises a workload's state and risk from its time to failure.
// It never lowers a state or a risk that is already higher.
func applyEstimate(state string, risk float64, est failuremodes.Estimate, horizon time.Duration) (string, float64) {
	if est.Mode == failuremodes.ModeMemoryBeyondUsual {
		// Growth past a usual level is a warning at most: no limit kills the pod.
		if est.ETF > riskHorizon && est.ETF > horizon {
			return state, risk
		}
		if state != "critical" {
			state = "degraded"
		}
		return state, math.Max(risk, conditionRisk)
	}
	if est.Mode == failuremodes.ModeStartupStuck || est.Mode == failuremodes.ModeOOMKilled {
		return "critical", math.Max(risk, crashLoopRisk)
	}
	if est.Mode == failuremodes.ModeReplicasUnavailable || est.Mode == failuremodes.ModeCPUThrottling || est.Mode == failuremodes.ModeRolloutStuck {
		if state != "critical" {
			state = "degraded"
		}
		return state, math.Max(risk, conditionRisk)
	}
	if (est.Mode == failuremodes.ModeReleaseRegression || est.Mode == failuremodes.ModeReplicaDivergence) && est.ETF > criticalETF {
		if state != "critical" {
			state = "degraded"
		}
		return state, math.Max(risk, conditionRisk)
	}
	if est.ETF > riskHorizon && est.ETF > horizon && est.Mode != failuremodes.ModeReleaseRegression && est.Mode != failuremodes.ModeReplicaDivergence {
		return state, risk
	}
	risk = math.Max(risk, maxRisk*(1-est.ETF.Seconds()/riskHorizon.Seconds()))
	switch {
	case est.ETF <= criticalETF:
		return "critical", risk
	case est.ETF <= horizon && state != "critical":
		return "degraded", risk
	}
	return state, risk
}

// reportedEstimate returns the estimate to list as a failure, or nil when it is a
// saturation forecast beyond the cut applyEstimate uses, so a failure days away
// is never listed or sent to Alertmanager.
func reportedEstimate(est failuremodes.Estimate, horizon time.Duration) *failuremodes.Estimate {
	if (est.Mode == failuremodes.ModeSaturation || est.Mode == failuremodes.ModeMemoryBeyondUsual) && est.ETF > riskHorizon && est.ETF > horizon {
		return nil
	}
	return &est
}

func estimateAction(est failuremodes.Estimate) string {
	if est.LeakLoop() {
		return "Find the leak (heap profile, recent release) or raise the memory limit before the next OOM kill"
	}
	if est.Mode == failuremodes.ModeMemoryBeyondUsual {
		return "Set a memory limit, or find why memory grows past its usual level"
	}
	if est.Mode == failuremodes.ModeReplicaDivergence {
		return "Restart or delete pod " + podName(est.Pod) + ", the only replica growing, and check its node and its state"
	}
	if est.Mode == failuremodes.ModeReleaseRegression {
		return "Roll back to " + est.PreviousVersion + " or fix the memory growth of " + est.Version
	}
	if est.Mode == failuremodes.ModeRecurrentFailure && est.Reason == failuremodes.OOMReason {
		return "Raise the memory limit or find the memory spike before the next OOM kill"
	}
	if est.Mode == failuremodes.ModeRecurrentFailure {
		return "Find what restarts this workload before the next failure"
	}
	if est.Mode == failuremodes.ModeRolloutStuck {
		return "Inspect the new revision or roll back"
	}
	if est.Mode == failuremodes.ModeOOMKilled {
		return "Raise the memory limit or find the memory spike"
	}
	if est.Mode == failuremodes.ModeReplicasUnavailable && est.Reason == "FailedScheduling" {
		return "Free node capacity or relax the scheduling constraints of pod " + podName(est.Pod)
	}
	if est.Mode == failuremodes.ModeReplicasUnavailable {
		return "Check why the missing pods are not ready"
	}
	if est.Mode == failuremodes.ModeStartupStuck {
		return "Read the pod events and fix the " + est.Reason + " cause"
	}
	if est.Mode == failuremodes.ModeCPUThrottling {
		return "Raise the CPU limit or reduce the workload's CPU demand"
	}
	return "Review the memory limit or restart the pod before it is killed"
}

// mebibytes rounds bytes to whole MiB.
func mebibytes(bytes float64) int {
	return int(math.Round(bytes / 1024 / 1024))
}

// podName drops the namespace of a namespace/pod key.
func podName(pod string) string {
	if i := strings.LastIndex(pod, "/"); i >= 0 {
		return pod[i+1:]
	}
	return pod
}

// estimateHeadline is the one-line description of a failure.
func estimateHeadline(name string, est failuremodes.Estimate) string {
	if est.LeakLoop() && est.ByRhythm {
		return fmt.Sprintf("%s: next OOM in ~%d min, because it leaks memory.", name, int(math.Round(est.ETF.Minutes())))
	}
	if est.LeakLoop() {
		return fmt.Sprintf("%s keeps crashing because it leaks memory: memory limit in %d min.", name, int(math.Round(est.ETF.Minutes())))
	}
	if est.Mode == failuremodes.ModeMemoryBeyondUsual {
		return fmt.Sprintf("%s has no memory limit and is projected to pass its usual level of %d MiB in %d minutes.", name, mebibytes(est.Ceiling), int(math.Round(est.ETF.Minutes())))
	}
	if est.Mode == failuremodes.ModeReplicaDivergence {
		return fmt.Sprintf("%s pod %s is projected to reach its memory limit in %d minutes, unlike its replicas.", name, podName(est.Pod), int(math.Round(est.ETF.Minutes())))
	}
	if est.Mode == failuremodes.ModeReleaseRegression {
		return fmt.Sprintf("%s release %s is projected to reach its memory limit in %d minutes.", name, est.Version, int(math.Round(est.ETF.Minutes())))
	}
	if est.Mode == failuremodes.ModeRecurrentFailure {
		return fmt.Sprintf("%s fails about every %d minutes.", name, int(math.Round(est.Interval.Minutes())))
	}
	if est.Mode == failuremodes.ModeRolloutStuck {
		return fmt.Sprintf("%s rollout has stopped progressing.", name)
	}
	if est.Mode == failuremodes.ModeOOMKilled {
		return fmt.Sprintf("%s was killed for exceeding its memory limit.", name)
	}
	if est.Mode == failuremodes.ModeReplicasUnavailable {
		return fmt.Sprintf("%s is missing %s.", name, replicaCount(int(est.Usage)))
	}
	if est.Mode == failuremodes.ModeStartupStuck {
		return fmt.Sprintf("%s cannot start: %s.", name, est.Reason)
	}
	if est.Mode == failuremodes.ModeCPUThrottling {
		return fmt.Sprintf("%s is CPU throttled %d percent of the time.", name, int(math.Round(est.Usage*100)))
	}
	return fmt.Sprintf("%s is projected to reach its memory limit in %d minutes.", name, int(math.Round(est.ETF.Minutes())))
}
