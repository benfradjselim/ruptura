package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

const mib = 1024 * 1024

// replayed feeds one reading every 30 s from usage(minute) and returns the
// answers.
func replayed(t *testing.T, minutes int, usage func(m float64) float64) []answer {
	t.Helper()
	var in strings.Builder
	for i := 0; i <= minutes*2; i++ {
		m := float64(i) / 2
		fmt.Fprintf(&in, `{"t": %f, "workload": "n/Deployment/w", "pod": "n/w-1", "usage": %f, "limit": %d, "restarts": 0}`+"\n",
			1.7e9+m*60, usage(m), 256*mib)
	}
	var out bytes.Buffer
	if err := replay(strings.NewReader(in.String()), &out, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	var answers []answer
	dec := json.NewDecoder(&out)
	for dec.More() {
		var a answer
		if err := dec.Decode(&a); err != nil {
			t.Fatal(err)
		}
		answers = append(answers, a)
	}
	return answers
}

// Wiring: a steady leak toward the limit fires a saturation forecast before
// the limit; a flat workload never fires.
func TestReplayWiring(t *testing.T) {
	leak := replayed(t, 28, func(m float64) float64 { return (20 + 8*m) * mib })
	fired := false
	for _, a := range leak {
		if a.Firing {
			fired = true
			if a.Mode != "saturation" || a.ETASec <= 0 {
				t.Fatalf("firing answer %+v", a)
			}
		}
	}
	if !fired {
		t.Fatal("a leak reaching the limit in about 30 min never fired")
	}
	for _, a := range replayed(t, 40, func(float64) float64 { return 100 * mib }) {
		if a.Firing {
			t.Fatalf("flat workload fired: %+v", a)
		}
	}
}

func TestReplayRejectsBadInput(t *testing.T) {
	for _, in := range []string{"{", `{"t": 1, "pod": "p"}`} {
		if err := replay(strings.NewReader(in+"\n"), &bytes.Buffer{}, time.Minute); err == nil {
			t.Errorf("input %q accepted", in)
		}
	}
}
