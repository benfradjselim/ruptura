package audit

import (
	"encoding/json"
	"testing"
	"time"
)

// The console reads the length of each list of a report: a report with nothing
// in it holds empty lists, never null.
func TestBuildEmptyReportHoldsLists(t *testing.T) {
	report, _ := Build(Input{ID: "r", Now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)}, Ledger{})
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ongoing", "risks", "findings"} {
		if string(fields[name]) != "[]" {
			t.Errorf("%s = %s, want []", name, fields[name])
		}
	}
}
