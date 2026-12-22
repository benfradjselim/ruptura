package audit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

func increments(pod, reason string, value float64, times ...time.Time) sources.RangeSeries {
	labels := map[string]string{"namespace": "shop", "pod": pod, "container": "app"}
	if reason != "" {
		labels["reason"] = reason
	}
	s := sources.RangeSeries{Labels: labels}
	for _, at := range times {
		s.Points = append(s.Points, sources.Point{T: float64(at.Unix()), V: value})
	}
	return s
}

func every(n int, step time.Duration) []time.Time {
	out := make([]time.Time, n)
	for i := range out {
		out[i] = now.Add(-time.Duration(n-i) * step)
	}
	return out
}

func ownedPod(name, owner string) Pod {
	return Pod{Namespace: "shop", Name: name, Owner: owner, OwnerKind: "ReplicaSet", Containers: []Container{{Name: "app"}}}
}

// historyProm serves each series only in the range that holds its points.
type historyProm struct {
	fakeProm
	owners []sources.Series
	failAt time.Time
	ranges int
	// baseline answers the query of the counters at the start of the period.
	baseline    []sources.RangeSeries
	baselineErr error
}

func (p *historyProm) QueryVector(ctx context.Context, q string) ([]sources.Series, error) {
	if strings.Contains(q, "kube_pod_owner") {
		return p.owners, nil
	}
	return p.fakeProm.QueryVector(ctx, q)
}

func (p *historyProm) QueryRange(_ context.Context, q string, start, end time.Time, _ time.Duration) ([]sources.RangeSeries, error) {
	if strings.HasPrefix(q, "min(timestamp(") {
		return nil, nil
	}
	if strings.HasPrefix(q, queryRestartsAtStart) {
		return p.baseline, p.baselineErr
	}
	p.ranges++
	if !p.failAt.IsZero() && end.After(p.failAt) {
		return nil, errors.New("query timed out")
	}
	var out []sources.RangeSeries
	for name, series := range p.series {
		if !strings.Contains(q, name) {
			continue
		}
		for _, s := range series {
			kept := sources.RangeSeries{Labels: s.Labels}
			for _, pt := range s.Points {
				if at := time.Unix(int64(pt.T), 0); !at.Before(start) && !at.After(end) {
					kept.Points = append(kept.Points, pt)
				}
			}
			if len(kept.Points) > 0 {
				out = append(out, kept)
			}
		}
	}
	return out, nil
}

func restartsProm(depth time.Duration, series ...sources.RangeSeries) *historyProm {
	return &historyProm{fakeProm: fakeProm{depth: depth.Seconds(), series: map[string][]sources.RangeSeries{seriesRestarts: series}}}
}

func TestRepeatedKillsAreOneIncident(t *testing.T) {
	prom := restartsProm(10*24*time.Hour,
		increments("accel-1", "OOMKilled", 1, every(40, time.Hour)...),
		increments("accel-2", "OOMKilled", 1, every(20, time.Hour)...))
	c := Cluster{Now: now, Pods: []Pod{ownedPod("accel-1", "accel-leak"), ownedPod("accel-2", "accel-leak")}}

	history, gaps := new(incidentLog).read(context.Background(), prom, true, c)
	got := newIncidents(history, []Ongoing{{Workload: "shop/accel-leak"}})

	if len(gaps) != 0 || len(got.Items) != 1 {
		t.Fatalf("gaps %v, incidents %+v", gaps, got.Items)
	}
	i := got.Items[0]
	if i.Workload != "shop/accel-leak" || i.Type != IncidentOOM || i.Count != 60 || !i.CauseProven || !i.StillFailing {
		t.Errorf("incident = %+v", i)
	}
	if !i.First.Equal(now.Add(-40*time.Hour)) || !i.Last.Equal(now.Add(-time.Hour)) {
		t.Errorf("first %s, last %s", i.First, i.Last)
	}
	if got.From == nil || !got.From.Equal(now.Add(-10*24*time.Hour)) || time.Duration(got.Covered) < 10*24*time.Hour-incidentStep {
		t.Errorf("period = %v, %s", got.From, time.Duration(got.Covered))
	}
}

func TestIncidentCauseIsProvenOnlyByItsReason(t *testing.T) {
	tests := []struct {
		reason, typ string
		value       float64
		proven      bool
		confirmed   int
	}{
		{"OOMKilled", IncidentOOM, 3, true, 1},
		{"Error", IncidentCrash, 1, false, 1},
		{"Completed", IncidentExit, 1, false, 1},
		{"", IncidentRestart, 2, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			c := Cluster{Now: now, Pods: []Pod{ownedPod("web-1", "web")}}
			prom := restartsProm(48*time.Hour, increments("web-1", tt.reason, tt.value, now.Add(-time.Hour)))

			history, _ := new(incidentLog).read(context.Background(), prom, true, c)
			got := newIncidents(history, nil).Items

			if len(got) != 1 || got[0].Type != tt.typ || got[0].CauseProven != tt.proven || got[0].Count != int(tt.value) || got[0].Confirmed != tt.confirmed {
				t.Fatalf("incidents = %+v", got)
			}
		})
	}
}

func TestIncidentOfADeletedPodKeepsItsWorkload(t *testing.T) {
	prom := restartsProm(48*time.Hour, increments("api-7d9f-x", "Error", 1, now.Add(-time.Hour)))
	prom.owners = []sources.Series{{Labels: map[string]string{"namespace": "shop", "pod": "api-7d9f-x", "owner_kind": "ReplicaSet", "owner_name": "api-7d9f"}}}
	c := Cluster{Now: now}

	history, _ := new(incidentLog).read(context.Background(), prom, true, c)

	if got := newIncidents(history, nil).Items; len(got) != 1 || got[0].Workload != "shop/api" {
		t.Fatalf("incidents = %+v", got)
	}
}

func TestIncidentLogReadsOnlyWhatIsNew(t *testing.T) {
	prom := restartsProm(48*time.Hour, increments("web-1", "Error", 1, now.Add(-time.Hour), now.Add(10*time.Minute)))
	c := Cluster{Now: now, Pods: []Pod{ownedPod("web-1", "web")}}
	log := new(incidentLog)

	log.read(context.Background(), prom, true, c)
	first := prom.ranges
	c.Now = now.Add(PassInterval)
	history, _ := log.read(context.Background(), prom, true, c)

	if delta := prom.ranges - first; delta != len(incidentQueries) {
		t.Errorf("second pass ran %d range queries", delta)
	}
	if got := newIncidents(history, nil).Items; len(got) != 1 || got[0].Count != 2 {
		t.Fatalf("incidents = %+v", got)
	}
}

func TestUnreadHistoryIsSaid(t *testing.T) {
	c := Cluster{Now: now, Pods: []Pod{ownedPod("web-1", "web")}}
	c.Pods[0].Containers[0].LastReason, c.Pods[0].Containers[0].LastEndedAt = "OOMKilled", now.Add(-time.Hour)

	t.Run("no history at all", func(t *testing.T) {
		history, gaps := new(incidentLog).read(context.Background(), nil, false, c)
		got := newIncidents(history, nil)
		if len(gaps) != 1 || gaps[0].What != gapIncidents || got.From != nil {
			t.Errorf("gaps %v, from %v", gaps, got.From)
		}
		if len(got.Items) != 1 || got.Items[0].Type != IncidentOOM || got.Items[0].Count != 1 {
			t.Errorf("incidents = %+v", got.Items)
		}
	})
	t.Run("depth unknown, then known", func(t *testing.T) {
		prom := restartsProm(0, increments("web-1", "Error", 1, now.Add(-time.Hour)))
		log := new(incidentLog)
		history, gaps := log.read(context.Background(), prom, true, c)
		if len(gaps) != 1 || !history.from.IsZero() {
			t.Fatalf("gaps %v, from %s", gaps, history.from)
		}
		prom.depth = (48 * time.Hour).Seconds()
		history, gaps = log.read(context.Background(), prom, true, c)
		if len(gaps) != 0 || len(history.items) != 1 {
			t.Errorf("gaps %v, history %+v", gaps, history)
		}
	})
	t.Run("history cut", func(t *testing.T) {
		prom := restartsProm(9*24*time.Hour, increments("web-1", "Error", 1, now.Add(-8*24*time.Hour)))
		prom.failAt = now.Add(-5 * 24 * time.Hour)
		history, gaps := new(incidentLog).read(context.Background(), prom, true, c)
		if len(gaps) != 1 || !strings.Contains(gaps[0].Reason, "query timed out") || !history.to.Before(prom.failAt) {
			t.Errorf("gaps %v, read until %s", gaps, history.to)
		}
	})
}

func TestIncidentsInTheReport(t *testing.T) {
	in := Input{ID: "1", Now: now, SelfNamespace: "obs", Incidents: Incidents{From: at(-48 * time.Hour), Covered: Duration(48 * time.Hour), Items: []Incident{
		{Workload: "shop/web", Level: LevelWorkload, Type: IncidentOOM, Count: 4, Confirmed: 2, First: now.Add(-time.Hour), Last: now, Cause: "killed", CauseProven: true},
		{Workload: "obs/ruptura", Level: LevelWorkload, Type: IncidentCrash, Count: 1, First: now, Last: now},
	}}}

	report, _ := Build(in, NewLedger())

	if len(report.Incidents.Items) != 1 || len(report.Ruptura.Incidents) != 1 {
		t.Fatalf("incidents = %+v, own %+v", report.Incidents.Items, report.Ruptura.Incidents)
	}
	text := Markdown(report)
	for _, want := range []string{"## Incidents", "2 days", "`shop/web` out of memory kill, 4 times", "cause proven", "cause unknown", "reason read for 2 of 4"} {
		if !strings.Contains(text, want) {
			t.Errorf("markdown lacks %q:\n%s", want, text)
		}
	}
}

func TestOwnerOfAPod(t *testing.T) {
	tests := []struct{ kind, name, workload, workloadKind string }{
		{"ReplicaSet", "web-7d9f", "web", "ReplicaSet"},
		{"Job", "backup-29381760", "backup", "CronJob"},
		{"Job", "migrate-2", "migrate-2", "Job"},
		{"Node", "n1", "", ""},
		{"StatefulSet", "db", "db", "StatefulSet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if workload, kind := ownerOf(tt.kind, tt.name); workload != tt.workload || kind != tt.workloadKind {
				t.Fatalf("ownerOf = %q %q, want %q %q", workload, kind, tt.workload, tt.workloadKind)
			}
		})
	}
}

func TestIncidentsAreGroupedByWorkloadAndCause(t *testing.T) {
	h := history{from: now.Add(-24 * time.Hour), to: now, items: []occurrence{
		{workload: "shop/web", level: LevelWorkload, reason: "ImagePullBackOff", at: now.Add(-2 * time.Hour), count: 2},
		{workload: "shop/web", level: LevelWorkload, reason: "InvalidImageName", at: now.Add(-time.Hour), count: 1},
		{workload: "shop/web", level: LevelWorkload, reason: "ImagePullBackOff", at: now.Add(-time.Minute), count: 3},
	}}

	got := newIncidents(h, nil).Items

	if len(got) != 2 || got[0].Count != 5 || got[1].Count != 1 || got[0].Cause == got[1].Cause {
		t.Fatalf("incidents = %+v", got)
	}
}

// A workload that is only slowed down, or expected to fail, is not failing.
func TestIncidentStillFailingNeedsAnOutage(t *testing.T) {
	h := history{from: now.Add(-24 * time.Hour), to: now, items: []occurrence{{workload: "shop/web", level: LevelWorkload, reason: "Error", at: now, count: 1}}}
	for _, tt := range []struct {
		card, kind string
		want       bool
	}{{"crash_loop", "detected", true}, {"cpu_throttling", "detected", false}, {"crash_loop", "predicted", false}} {
		got := newIncidents(h, []Ongoing{{Workload: "shop/web", Card: tt.card, Kind: tt.kind}}).Items

		if got[0].StillFailing != tt.want {
			t.Errorf("%s %s: still failing = %v", tt.kind, tt.card, got[0].StillFailing)
		}
	}
}
