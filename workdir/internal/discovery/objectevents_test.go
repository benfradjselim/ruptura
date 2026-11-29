package discovery

import (
	"testing"
	"time"
)

func TestParseObjectEvents(t *testing.T) {
	body := []byte(`{"items":[
	 {"type":"Warning","reason":"BackOff","message":"Back-off restarting","count":4,"firstTimestamp":"2026-11-28T10:00:00Z","lastTimestamp":"2026-11-28T10:05:00Z","involvedObject":{"kind":"Pod","namespace":"shop","name":"api-1"}},
	 {"type":"Normal","reason":"Scheduled","message":"assigned","eventTime":"2026-11-28T09:59:00.000000Z","series":{"count":2,"lastObservedTime":"2026-11-28T10:01:00Z"},"involvedObject":{"kind":"Pod","namespace":"shop","name":"api-1"}}]}`)
	got, err := parseObjectEvents(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Type != "Warning" || got[0].Count != 4 || !got[0].Last.Equal(time.Date(2026, 11, 28, 10, 5, 0, 0, time.UTC)) {
		t.Fatalf("first = %+v", got[0])
	}
	if got[1].Count != 2 || !got[1].Last.Equal(time.Date(2026, 11, 28, 10, 1, 0, 0, time.UTC)) || got[1].Kind != "Pod" {
		t.Fatalf("second (series) = %+v", got[1])
	}
}
