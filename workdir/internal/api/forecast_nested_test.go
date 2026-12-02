package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/outcomes"
)

// nestedItems builds the golden items with the forecast nested, as the fleet does.
func nestedItems(tr *failuremodes.Tracker) []*FailureResult {
	items := goldenItems(tr)
	for _, item := range items {
		withForecast(item, tr.Forecasts(item.Workload, goldenNow), riskHorizon)
	}
	return items
}

// W2: a detected item carries the forecast the tracker holds; other items do
// not gain the field; the old fields stay those of the golden items.
func TestForecastNested(t *testing.T) {
	cases := goldenCases()
	both := nestedItems(cases["both"])
	if len(both) != 1 || both[0].Kind != failureKindDetected || both[0].FailureMode != failureModeCrashLoop {
		t.Fatalf("both: item = %+v", both)
	}
	if f := both[0].Forecast; f == nil || f.FailureMode != string(failuremodes.ModeSaturation) || f.ETASeconds <= 0 {
		t.Fatalf("both: forecast = %+v", both[0].Forecast)
	}
	for _, name := range []string{"none", "detection only", "forecast only"} {
		for _, item := range nestedItems(cases[name]) {
			if item.Forecast != nil {
				t.Fatalf("%s: unexpected forecast %+v", name, item.Forecast)
			}
			body, _ := json.Marshal(item)
			if strings.Contains(string(body), `"forecast"`) {
				t.Fatalf("%s: JSON has a forecast field: %s", name, body)
			}
		}
	}
	for name, tr := range cases {
		plain, nested := goldenItems(tr), nestedItems(tr)
		for i := range plain {
			stripped := *nested[i]
			stripped.Forecast = nil
			a, _ := json.Marshal(plain[i])
			b, _ := json.Marshal(stripped)
			if string(a) != string(b) {
				t.Fatalf("%s: old fields changed:\n%s\n%s", name, a, b)
			}
		}
	}
}

type alertSink struct{ alerts []outcomes.Alert }

func (s *alertSink) PutAlert(a outcomes.Alert) error {
	s.alerts = append(s.alerts, a)
	return nil
}

// W3: while a detection is shown, the nested forecast becomes a forecast alert,
// kept apart from the detection's alert.
func TestOutcomeViewsRecordNestedForecast(t *testing.T) {
	items := nestedItems(goldenCases()["both"])
	sink := &alertSink{}
	rec := outcomes.New(sink)
	rec.Observe(OutcomeViews(items), goldenNow)
	var detected, predicted int
	for _, a := range sink.alerts {
		switch a.Kind {
		case outcomes.KindDetected:
			detected++
		case outcomes.KindPredicted:
			predicted++
			if a.Mode != string(failuremodes.ModeSaturation) || a.Workload != "fab/Deployment/leak" {
				t.Fatalf("forecast alert = %+v", a)
			}
		}
	}
	if detected != 1 || predicted != 1 {
		t.Fatalf("alerts = %+v", sink.alerts)
	}
}
