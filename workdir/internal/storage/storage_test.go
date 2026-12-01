package storage

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/eventlog"
	"github.com/benfradjselim/ruptura/internal/journal"
	"github.com/benfradjselim/ruptura/internal/outcomes"
	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/internal/sources"
)

func TestStorage(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := Open(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Metric samples
	t.Run("Metrics", func(t *testing.T) {
		host, metric := "h1", "cpu"
		ts := time.Now().Truncate(time.Second)
		if err := store.PutMetric(host, metric, ts, 1.23); err != nil {
			t.Fatal(err)
		}
		val, err := store.GetMetric(host, metric, ts)
		if err != nil || val != 1.23 {
			t.Errorf("GetMetric failed: %v, %v", val, err)
		}
		samples, err := store.ListMetrics(host, metric, ts.Add(-time.Second), ts.Add(time.Second))
		if err != nil || len(samples) != 1 || samples[0].Value != 1.23 {
			t.Errorf("ListMetrics failed: %v, %v", samples, err)
		}
	})

	// Rupture events
	t.Run("Rupture", func(t *testing.T) {
		id, payload := "r1", []byte(`{"status":"rupture"}`)
		if err := store.PutRupture(id, payload); err != nil {
			t.Fatal(err)
		}
		got, err := store.GetRupture(id)
		if err != nil || !bytes.Equal(got, payload) {
			t.Errorf("GetRupture failed: %s, %v", got, err)
		}
	})

	// KPI values
	t.Run("KPI", func(t *testing.T) {
		name, host := "stress", "h1"
		ts := time.Now().Truncate(time.Second)
		if err := store.PutKPI(name, host, ts, 0.5); err != nil {
			t.Fatal(err)
		}
		samples, err := store.ListKPI(name, host, ts.Add(-time.Second), ts.Add(time.Second))
		if err != nil || len(samples) != 1 || samples[0].Value != 0.5 {
			t.Errorf("ListKPI failed: %v, %v", samples, err)
		}
	})

	// Context entries
	t.Run("Context", func(t *testing.T) {
		id, payload := "c1", []byte(`{"type":"load_test"}`)
		if err := store.PutContext(id, payload); err != nil {
			t.Fatal(err)
		}
		got, err := store.GetContext(id)
		if err != nil || !bytes.Equal(got, payload) {
			t.Errorf("GetContext failed: %s, %v", got, err)
		}
		list, err := store.ListContexts()
		if err != nil || len(list) != 1 {
			t.Errorf("ListContexts failed: %v, %v", list, err)
		}
		if err := store.DeleteContext(id); err != nil {
			t.Fatal(err)
		}
		list, _ = store.ListContexts()
		if len(list) != 0 {
			t.Error("ListContexts not empty after delete")
		}
	})

	// Suppressions
	t.Run("Suppression", func(t *testing.T) {
		id, payload := "s1", []byte(`{"window":"60s"}`)
		if err := store.PutSuppression(id, payload); err != nil {
			t.Fatal(err)
		}
		list, err := store.ListSuppressions()
		if err != nil || len(list) != 1 {
			t.Errorf("ListSuppressions failed: %v, %v", list, err)
		}
		if err := store.DeleteSuppression(id); err != nil {
			t.Fatal(err)
		}
		list, _ = store.ListSuppressions()
		if len(list) != 0 {
			t.Error("ListSuppressions not empty after delete")
		}
	})

	t.Run("Logs", func(t *testing.T) {
		service, ts := "svc1", time.Now()
		entry := map[string]string{"msg": "hello"}
		if err := store.SaveLog(service, entry, ts); err != nil {
			t.Fatal(err)
		}
		logs, err := store.QueryLogs(service, ts.Add(-time.Second), ts.Add(time.Second), 1)
		if err != nil || len(logs) != 1 {
			t.Errorf("QueryLogs failed: %v, %v", logs, err)
		}
	})

	t.Run("Spans", func(t *testing.T) {
		span := map[string]string{"name": "op1"}
		tid, sid := "t1", "s1"
		if err := store.SaveSpan(span, tid, sid); err != nil {
			t.Fatal(err)
		}
		spans, err := store.QuerySpansByTrace(tid)
		if err != nil || len(spans) != 1 {
			t.Errorf("QuerySpansByTrace failed: %v, %v", spans, err)
		}
	})
}

func TestFailures_RoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	for _, at := range []time.Time{second, first} {
		if err := s.PutFailure("n/Deployment/w", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutFailure("n/Deployment/x", first); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListFailures()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got["n/Deployment/w"]) != 2 || !got["n/Deployment/w"][0].Equal(first) {
		t.Errorf("failures = %v", got)
	}
}

func TestOutcomes_RoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	if err := s.PutOutcome(at, 20*time.Minute); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListOutcomes()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].At.Equal(at) || got[0].Lead != 20*time.Minute {
		t.Errorf("outcomes = %+v", got)
	}
}

func TestJournalRoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	old := journal.Entry{ID: "a", Type: journal.TypeOOMKilled, Level: "pod", Target: "shop/api/api", Source: "restarts", Start: start.Add(-time.Hour)}
	ep := journal.Entry{ID: "b", Type: journal.TypeEvicted, Level: "pod", Target: "shop/api-2", Source: "condition", Start: start}
	for _, e := range []journal.Entry{old, ep} {
		if err := s.PutJournal(e); err != nil {
			t.Fatal(err)
		}
	}
	end := start.Add(5 * time.Minute)
	ep.End = &end
	if err := s.PutJournal(ep); err != nil { // the episode ended: replaces its record
		t.Fatal(err)
	}
	got, err := s.ListJournal(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "b" || got[0].End == nil || !got[0].End.Equal(end) {
		t.Fatalf("journal since start = %+v, want the closed eviction only", got)
	}
	all, _ := s.ListJournal(time.Time{})
	if len(all) != 2 || all[0].ID != "a" {
		t.Fatalf("journal = %+v, want both, oldest first", all)
	}
}

func TestAlertRoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seen := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	a := outcomes.Alert{ID: "x", Target: "shop/Deployment/api", Mode: "saturation", Kind: outcomes.KindPredicted, FirstSeen: seen, Outcome: outcomes.OutcomeOpen}
	if err := s.PutAlert(a); err != nil {
		t.Fatal(err)
	}
	a.Outcome = outcomes.OutcomeTruePositive
	if err := s.PutAlert(a); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListAlerts(seen.Add(-time.Minute))
	if err != nil || len(got) != 1 || got[0].Outcome != outcomes.OutcomeTruePositive {
		t.Fatalf("alerts = %+v %v, want the resolved alert once", got, err)
	}
}

func testSnapshot(id string, at time.Time, withNode bool) snapshot.Snapshot {
	q := snapshot.Query{Name: "memory.usage", Of: "object", Windows: []snapshot.Window{{Step: 30 * time.Second, Span: time.Hour,
		Series: []sources.RangeSeries{{Labels: map[string]string{"pod": "api-1"}, Points: []sources.Point{{T: 1, V: 2}}}}}}}
	queries := []snapshot.Query{q}
	snap := snapshot.Snapshot{ID: id, Schema: 1, Families: map[string]snapshot.Family{}}
	if withNode {
		// Build sorts queries by (of, node, name): "node" comes before "object".
		n := snapshot.Query{Name: "node-filesystem-filling.usage", Of: "node", Node: "worker-1", Windows: q.Windows}
		queries = []snapshot.Query{n, q}
		snap.NodeRefs = []snapshot.NodeRef{{Node: "worker-1", Slot: at.Truncate(10 * time.Minute), At: at}}
	}
	snap.Families[snapshot.FamilyMetrics] = snapshot.Family{Status: snapshot.StatusPresent, Data: queries}
	return snap
}

// A snapshot stored without its node metrics and read back is identical to
// the snapshot taken whole.
func TestSnapshotRoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	full := testSnapshot("s1", at, true)
	part := snapshot.NodePart{Node: "worker-1", Slot: at.Truncate(10 * time.Minute), At: at,
		Queries: []snapshot.Query{full.Families[snapshot.FamilyMetrics].Data.([]snapshot.Query)[0]}}
	if err := s.PutNodePart(part); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSnapshot(SnapshotMeta{ID: "s1", Trigger: "alert", Category: snapshot.CategoryScored, Target: "shop/Deployment/api", At: at}, full); err != nil {
		t.Fatal(err)
	}
	metas, err := s.ListSnapshots(at.Add(-time.Minute))
	if err != nil || len(metas) != 1 || metas[0].CompressedBytes == 0 || len(metas[0].NodeRefs) != 1 {
		t.Fatalf("metas = %+v %v", metas, err)
	}
	got, ok, err := s.GetSnapshot("s1")
	want, _ := json.Marshal(full)
	if err != nil || !ok || string(got) != string(want) {
		t.Fatalf("read back differs from the snapshot taken whole:\n%s\n%s", got, want)
	}
	if _, ok, _ := s.GetSnapshot("none"); ok {
		t.Fatal("found a snapshot that was never stored")
	}
}

func TestSnapshotTTLByCategory(t *testing.T) {
	for cat, want := range map[string]time.Duration{snapshot.CategoryScored: 400 * 24 * time.Hour,
		snapshot.CategoryDetectOnly: 90 * 24 * time.Hour, snapshot.CategoryUnscorable: 7 * 24 * time.Hour} {
		if got := SnapshotTTL(cat); got != want {
			t.Errorf("TTL(%s) = %v, want %v", cat, got, want)
		}
	}
}

// The cap deletes the lowest value first, oldest first, never a snapshot with
// feedback, and then the node parts no snapshot refers to.
func TestEnforceSnapshotCap(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	put := func(id, cat string, minutes int, node bool) {
		snap := testSnapshot(id, at.Add(time.Duration(minutes)*time.Minute), node)
		if err := s.PutSnapshot(SnapshotMeta{ID: id, TriggerID: "t-" + id, Category: cat, At: at.Add(time.Duration(minutes) * time.Minute)}, snap); err != nil {
			t.Fatal(err)
		}
	}
	put("old-scored", snapshot.CategoryScored, 0, false)
	put("new-unscorable", snapshot.CategoryUnscorable, 30, false)
	put("old-detect", snapshot.CategoryDetectOnly, 1, true)
	put("feedback-unscorable", snapshot.CategoryUnscorable, 2, false)
	_ = s.PutNodePart(snapshot.NodePart{Node: "worker-1", Slot: at.Add(time.Minute).Truncate(10 * time.Minute), At: at})
	if n, err := s.MarkSnapshotFeedback("t-feedback-unscorable"); err != nil || n != 1 {
		t.Fatalf("feedback marked %d %v", n, err)
	}
	metas, _ := s.ListSnapshots(time.Time{})
	one := metas[0].CompressedBytes
	res, err := s.EnforceSnapshotCap(one*2 + one/2) // room for two snapshots
	if err != nil {
		t.Fatal(err)
	}
	left := map[string]bool{}
	after, _ := s.ListSnapshots(time.Time{})
	for _, m := range after {
		left[m.ID] = true
	}
	if !left["feedback-unscorable"] || !left["old-scored"] || left["new-unscorable"] || left["old-detect"] || res.Deleted != 2 {
		t.Fatalf("left %v, result %+v: want the feedback one and the scored one", left, res)
	}
	if res.OrphanParts != 1 {
		t.Fatalf("orphan parts removed = %d, want the part of the deleted detect-only snapshot", res.OrphanParts)
	}
	// Only feedback left over the cap: nothing more is deleted, and it is said.
	res, _ = s.EnforceSnapshotCap(1)
	after, _ = s.ListSnapshots(time.Time{})
	if len(after) != 1 || after[0].ID != "feedback-unscorable" || !res.ProtectedOverCap {
		t.Fatalf("after a tiny cap: %+v %+v", after, res)
	}
}

func TestEventLogRoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	if _, ok, err := s.EventMark(); ok || err != nil {
		t.Fatalf("mark before any: %v %v", ok, err)
	}
	g := eventlog.Group{ID: "g", Kind: "Pod", Namespace: "shop", Name: "api-1", Reason: "BackOff", Count: 3, First: at, Last: at.Add(time.Minute)}
	if err := s.PutEventGroup(g); err != nil {
		t.Fatal(err)
	}
	g.Count, g.Last = 5, at.Add(2*time.Minute)
	_ = s.PutEventGroup(g) // same group, updated
	_ = s.PutEventLoss(eventlog.Loss{Namespace: "noisy", Minute: at, Dropped: 7})
	_ = s.PutEventMark(at.Add(2 * time.Minute))
	groups, err := s.ListEventGroups(at.Add(90*time.Second), at.Add(time.Hour))
	if err != nil || len(groups) != 1 || groups[0].Count != 5 {
		t.Fatalf("groups = %+v %v", groups, err)
	}
	if none, _ := s.ListEventGroups(at.Add(time.Hour), at.Add(2*time.Hour)); len(none) != 0 {
		t.Fatalf("groups after their last occurrence: %+v", none)
	}
	if losses, _ := s.ListEventLosses(at); len(losses) != 1 || losses[0].Dropped != 7 {
		t.Fatalf("losses = %+v", losses)
	}
	if mark, ok, _ := s.EventMark(); !ok || !mark.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("mark = %v %v", mark, ok)
	}
	if n, b, _ := s.PrefixSize("ev:"); n != 1 || b == 0 {
		t.Fatalf("ev: size = %d records %d bytes", n, b)
	}
}

// Feedback survives a restart, and the latest verdict on an alert replaces the
// earlier one.
func TestFeedbackPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, f := range []outcomes.Feedback{
		{AlertID: "a1", Verdict: outcomes.VerdictReject, Source: "api", At: at},
		{AlertID: "a1", Verdict: outcomes.VerdictConfirm, Reason: "real leak", Source: "api", At: at.Add(time.Minute)},
		{AlertID: "a2", Verdict: outcomes.VerdictReject, Source: "api", At: at},
	} {
		if err := s.PutFeedback(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.ListFeedback()
	if err != nil || len(got) != 2 {
		t.Fatalf("feedback = %+v, %v", got, err)
	}
	byID := map[string]outcomes.Feedback{got[0].AlertID: got[0], got[1].AlertID: got[1]}
	if f := byID["a1"]; f.Verdict != outcomes.VerdictConfirm || f.Reason != "real leak" {
		t.Fatalf("a1 = %+v, want the latest verdict", f)
	}
	if f, ok, err := s.GetFeedback("a2"); err != nil || !ok || f.Verdict != outcomes.VerdictReject {
		t.Fatalf("get a2 = %+v %v %v", f, ok, err)
	}
	if _, ok, err := s.GetFeedback("missing"); err != nil || ok {
		t.Fatalf("get missing = %v %v", ok, err)
	}
}

// A snapshot written after feedback on its alert is kept forever, with its node
// parts.
func TestSnapshotAfterFeedbackIsKept(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := s.PutFeedback(outcomes.Feedback{AlertID: "t-late", Verdict: outcomes.VerdictConfirm, Source: "api", At: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSnapshot(SnapshotMeta{ID: "late", TriggerID: "t-late", Category: snapshot.CategoryUnscorable, At: at}, testSnapshot("late", at, false)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSnapshot(SnapshotMeta{ID: "other", TriggerID: "t-other", Category: snapshot.CategoryUnscorable, At: at}, testSnapshot("other", at, false)); err != nil {
		t.Fatal(err)
	}
	metas, err := s.ListSnapshots(time.Time{})
	if err != nil || len(metas) != 2 {
		t.Fatalf("snapshots = %+v, %v", metas, err)
	}
	for _, m := range metas {
		if m.Feedback != (m.ID == "late") {
			t.Errorf("%s feedback = %v", m.ID, m.Feedback)
		}
	}
}
