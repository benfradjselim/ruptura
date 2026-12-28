package storage

import (
	"testing"
	"time"
)

func TestAuditSamplesRoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	for i := 0; i < 3; i++ {
		if err := s.AppendAuditSample("du|n1:/var", base.Add(time.Duration(i)*time.Hour), float64(i)/10); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AppendAuditSample("du|n1:/var2", base, 9); err != nil {
		t.Fatal(err)
	}

	got, err := s.AuditSamples("du|n1:/var", base.Add(30*time.Minute))

	if err != nil || len(got) != 2 || got[0].Ratio != 0.1 || !got[1].At.Equal(base.Add(2*time.Hour)) {
		t.Fatalf("samples = %+v, %v", got, err)
	}
}

func TestAuditReportsAndLedger(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	if _, ok, _ := s.LatestAuditReport(""); ok {
		t.Fatal("empty store has a report")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.PutAuditReport(now.Add(-2*time.Hour), "r1", []byte(`{"id":"r1","type":"initial"}`)))
	must(s.PutAuditReport(now.Add(-time.Hour), "r2", []byte(`{"id":"r2","type":"daily"}`)))

	latest, ok, err := s.LatestAuditReport("")
	if err != nil || !ok || string(latest) != `{"id":"r2","type":"daily"}` {
		t.Fatalf("latest = %s %v %v", latest, ok, err)
	}
	initial, ok, _ := s.LatestAuditReport("initial")
	if !ok || string(initial) != `{"id":"r1","type":"initial"}` {
		t.Fatalf("latest initial = %s", initial)
	}
	one, ok, _ := s.AuditReport("r1")
	if !ok || string(one) != `{"id":"r1","type":"initial"}` {
		t.Fatalf("r1 = %s", one)
	}

	if _, ok, _ := s.AuditLedger(); ok {
		t.Fatal("empty store has a ledger")
	}
	must(s.PutAuditLedger([]byte(`{"predictions":{}}`)))
	if got, ok, _ := s.AuditLedger(); !ok || string(got) != `{"predictions":{}}` {
		t.Fatalf("ledger = %s", got)
	}
}
