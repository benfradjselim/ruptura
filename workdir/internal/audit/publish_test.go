package audit

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testReports   = "/apis/ruptura.io/v1alpha1/namespaces/ruptura/rupturareports"
	firstReport   = "main-initial-20261216-1200"
	firstReportID = "initial-20261216-1200"
)

// recordLog keeps the messages of each level.
type recordLog struct{ info, warn []string }

func (l *recordLog) Info(msg string, _ ...any) { l.info = append(l.info, msg) }

func (l *recordLog) Warn(msg string, _ ...any) { l.warn = append(l.warn, msg) }

// publishBench runs engines of the instance main on one store and one API.
type publishBench struct {
	api   *fakeAPI
	kube  *Kube
	store *memStore
	log   *recordLog
	clock time.Time
}

func newPublishBench(t *testing.T) *publishBench {
	t.Helper()
	api := newFakeAPI()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return &publishBench{api: api, kube: NewKube(srv.URL, "", srv.Client()), store: newMemStore(), log: &recordLog{}, clock: now}
}

// start runs the first pass of a new engine.
func (b *publishBench) start() *Runner {
	r := &Runner{Kube: b.kube, Store: b.store, Log: b.log, Now: func() time.Time { return b.clock },
		Writer: &CRWriter{Kube: b.kube, Namespace: "ruptura", InstanceName: "main", InstanceUID: "uid-1"}}
	r.restore()
	r.Pass(context.Background())
	return r
}

func (b *publishBench) nextPass(r *Runner) {
	b.clock = b.clock.Add(PassInterval)
	r.Pass(context.Background())
}

func (b *publishBench) filled(name string) bool {
	status, _ := b.api.reports[name]["status"].(map[string]any)
	return status["generatedAt"] != nil
}

func hasReportGap(r *Runner) bool {
	latest, _ := r.Latest()
	return slices.ContainsFunc(latest.Coverage.NotSeen, func(g Gap) bool { return g.What == gapReport })
}

func TestFailedReportIsSaidAndRetriedAtTheNextPass(t *testing.T) {
	for _, refused := range []string{"POST " + testReports, "PUT " + testReports + "/" + firstReport + "/status"} {
		t.Run(refused, func(t *testing.T) {
			b := newPublishBench(t)
			b.api.forbidden[refused] = true

			r := b.start()

			if b.filled(firstReport) || !hasReportGap(r) {
				t.Fatalf("filled = %v, gap = %v, want a report said not written", b.filled(firstReport), hasReportGap(r))
			}
			if !slices.Contains(b.log.warn, logNotPublished) || slices.Contains(b.log.info, logPublished) {
				t.Fatalf("logs: %+v", b.log)
			}
			b.nextPass(r)
			if !hasReportGap(r) {
				t.Fatal("the failure is no longer said while it lasts")
			}

			delete(b.api.forbidden, refused)
			b.nextPass(r)

			if !b.filled(firstReport) || hasReportGap(r) || !slices.Contains(b.log.info, logPublished) {
				t.Fatalf("filled = %v, gap = %v, logs %+v", b.filled(firstReport), hasReportGap(r), b.log)
			}
			if len(b.store.reports) != 1 || len(b.api.reports) != 1 {
				t.Fatalf("%d stored, %d objects, want the same report", len(b.store.reports), len(b.api.reports))
			}
		})
	}
}

func TestRestartFillsAnEmptyReport(t *testing.T) {
	b := newPublishBench(t)
	b.start()
	delete(b.api.reports[firstReport], "status")
	b.clock = b.clock.Add(time.Hour)

	r := b.start()

	if !b.filled(firstReport) || hasReportGap(r) || len(b.store.reports) != 1 {
		t.Fatalf("filled = %v, gap = %v, %d stored", b.filled(firstReport), hasReportGap(r), len(b.store.reports))
	}
}

func TestRestartWritesTheLastReportThatHasNoObject(t *testing.T) {
	b := newPublishBench(t)
	b.start()
	b.clock = b.clock.Add(dailyEvery)
	b.api.lists["/apis/policy/v1/poddisruptionbudgets"] = `[]`
	b.api.forbidden["POST "+testReports] = true
	b.start()
	if len(b.store.reports) != 2 || len(b.api.reports) != 1 {
		t.Fatalf("%d stored, %d objects, want a daily report without object", len(b.store.reports), len(b.api.reports))
	}
	delete(b.api.forbidden, "POST "+testReports)
	b.clock = b.clock.Add(time.Hour)

	b.start()

	if !b.filled("main-daily-20261217-1200") || len(b.store.reports) != 2 {
		t.Fatalf("objects %v, %d stored", b.api.reports, len(b.store.reports))
	}
}

// The report of a lost volume cannot be filled: its empty object goes and a
// new report takes its place.
func TestRestartReplacesAnEmptyReportNobodyCanFill(t *testing.T) {
	b := newPublishBench(t)
	b.start()
	delete(b.api.reports[firstReport], "status")
	b.store = newMemStore()
	b.clock = b.clock.Add(time.Hour)

	b.start()

	if _, left := b.api.reports[firstReport]; left || !b.filled("main-initial-20261216-1300") {
		t.Fatalf("objects = %v", b.api.reports)
	}
}

func TestWriteLeavesTheReportOfAnotherInstance(t *testing.T) {
	b := newPublishBench(t)
	b.start()
	former := &CRWriter{Kube: b.kube, Namespace: "ruptura", InstanceName: "main", InstanceUID: "uid-2"}

	err := former.Write(context.Background(), Report{ID: firstReportID, Type: TypeInitial})

	if err == nil || !strings.Contains(err.Error(), "another instance") {
		t.Fatalf("err = %v", err)
	}
}

// Old reports that cannot be deleted do not make the new one unwritten.
func TestFailedPruneIsNotAnUnwrittenReport(t *testing.T) {
	b := newPublishBench(t)
	r := b.start()
	r.Writer = pruneFails{r.Writer}
	b.clock = b.clock.Add(weeklyEvery)

	r.Pass(context.Background())

	if !b.filled("main-weekly-20261223-1200") || hasReportGap(r) || len(b.log.warn) == 0 {
		t.Fatalf("gap = %v, warnings = %v, objects = %v", hasReportGap(r), b.log.warn, len(b.api.reports))
	}
}

type pruneFails struct{ Writer }

func (pruneFails) Prune(context.Context) error { return ErrForbidden }

func TestReportGapIsTranslated(t *testing.T) {
	gap := reportGap(ErrForbidden, 2)
	if translate(LangFrench, gap.What) == gap.What || translate(LangFrench, gap.Reason) == gap.Reason {
		t.Fatalf("no French for %+v", gap)
	}
}
