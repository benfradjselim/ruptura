package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

const (
	gapReport = "RupturaReport objects"

	logPublished    = "audit: RupturaReport written"
	logNotPublished = "audit: RupturaReport not written, next try at the next pass"
)

// publication is what the runner knows of the reports shown in the cluster.
type publication struct {
	// checked is set once the objects of a former run are known.
	checked bool
	// unshown is set when this instance shows no report although some are
	// stored: they are those of a deleted instance.
	unshown bool
	// waiting holds the reports whose object is missing or empty.
	waiting []Report
	// problem is why the last try failed, nil once every report is written.
	problem error
}

// catchUp finds, once per start, what a former run left missing or empty, then
// writes every waiting report.
func (r *Runner) catchUp(ctx context.Context) {
	if r.Writer == nil {
		return
	}
	if !r.publication.checked {
		if err := r.findUnwritten(ctx); err != nil {
			r.Log.Warn("audit: read RupturaReports", "err", err)
			r.setProblem(err)
			return
		}
	}
	r.publish(ctx)
}

func (r *Runner) findUnwritten(ctx context.Context) error {
	objects, err := r.Writer.Reports(ctx)
	if err != nil {
		return err
	}
	last := newest(r.written[TypeInitial], r.written[TypeDaily], r.written[TypeWeekly])
	var waiting []Report
	left, hasLast := 0, false
	for _, o := range objects {
		hasLast = hasLast || (last != nil && o.ID == last.ID)
		if !o.Empty {
			left++
			continue
		}
		stored, ok, err := r.storedReport(o.ID)
		if err != nil {
			return err
		}
		if !ok {
			r.Log.Warn("audit: empty RupturaReport deleted, its report is no longer stored", "id", o.ID)
			if err := r.Writer.Delete(ctx, o.ID); err != nil {
				return err
			}
			continue
		}
		left++
		waiting = append(waiting, stored)
	}
	if left > 0 && last != nil && !hasLast {
		waiting = append(waiting, *last)
	}
	for _, w := range waiting {
		r.enqueue(w)
	}
	r.publication.checked, r.publication.unshown = true, left == 0
	return nil
}

func (r *Runner) storedReport(id string) (Report, bool, error) {
	data, ok, err := r.Store.AuditReport(id)
	if err != nil || !ok {
		return Report{}, false, err
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		r.Log.Warn("audit: stored report not readable", "id", id, "err", err)
		return Report{}, false, nil
	}
	return report, true, nil
}

// enqueue adds a report to the waiting ones, the newest KeepReports at most:
// older ones would be deleted at once.
func (r *Runner) enqueue(report Report) {
	waiting := r.publication.waiting
	if slices.ContainsFunc(waiting, func(w Report) bool { return w.ID == report.ID }) {
		return
	}
	waiting = append(slices.Clone(waiting), report)
	r.publication.waiting = waiting[max(0, len(waiting)-KeepReports):]
}

// publish writes the waiting reports. One that fails waits for the next pass.
func (r *Runner) publish(ctx context.Context) {
	var failed []Report
	var problem error
	for _, report := range r.publication.waiting {
		if err := r.Writer.Write(ctx, report); err != nil {
			r.Log.Warn(logNotPublished, "id", report.ID, "err", err)
			failed, problem = append(failed, report), err
			continue
		}
		r.publication.unshown = false
		r.Log.Info(logPublished, "id", report.ID)
	}
	isWritten := len(failed) < len(r.publication.waiting)
	r.publication.waiting = failed
	r.setProblem(problem)
	if !isWritten {
		return
	}
	if err := r.Writer.Prune(ctx); err != nil {
		r.Log.Warn("audit: delete old RupturaReports", "err", err)
	}
}

func (r *Runner) setProblem(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.publication.problem = err
}

// withReportGap says in a report that the cluster does not show every report.
// It is not stored with the report: it ends as soon as a try succeeds.
func (p publication) withReportGap(report Report) Report {
	if p.problem == nil {
		return report
	}
	report.Coverage.NotSeen = append(slices.Clone(report.Coverage.NotSeen), reportGap(p.problem, len(p.waiting)))
	return report
}

func reportGap(problem error, waiting int) Gap {
	return Gap{What: gapReport, Reason: fmt.Sprintf("%d not written, next try at the next pass: %s", waiting, problem)}
}
