package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// WatchedEvent is one Kubernetes Event as listed or watched, with the fields
// that let a recorder count its repeats.
type WatchedEvent struct {
	Event
	UID string `json:"uid"`
}

type rawEvent struct {
	Metadata struct {
		UID             string `json:"uid"`
		ResourceVersion string `json:"resourceVersion"`
	} `json:"metadata"`
	Type           string    `json:"type"`
	Reason         string    `json:"reason"`
	Message        string    `json:"message"`
	Count          int       `json:"count"`
	FirstTimestamp time.Time `json:"firstTimestamp"`
	LastTimestamp  time.Time `json:"lastTimestamp"`
	EventTime      time.Time `json:"eventTime"`
	Series         struct {
		Count            int       `json:"count"`
		LastObservedTime time.Time `json:"lastObservedTime"`
	} `json:"series"`
	InvolvedObject struct {
		Kind      string `json:"kind"`
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
	} `json:"involvedObject"`
}

func (r rawEvent) toWatched() WatchedEvent {
	last := r.LastTimestamp
	if last.IsZero() {
		last = r.Series.LastObservedTime
	}
	if last.IsZero() {
		last = r.EventTime
	}
	first := r.FirstTimestamp
	if first.IsZero() {
		first = r.EventTime
	}
	count := r.Count
	if count == 0 {
		count = r.Series.Count
	}
	if count == 0 {
		count = 1
	}
	return WatchedEvent{UID: r.Metadata.UID, Event: Event{Kind: r.InvolvedObject.Kind, Namespace: r.InvolvedObject.Namespace,
		Name: r.InvolvedObject.Name, Type: r.Type, Reason: r.Reason, Message: r.Message, Count: count, First: first, Last: last}}
}

// RunEventWatch lists then watches every Event of the cluster, Normal and
// Warning, and hands each one to sink, until ctx ends. It lists again after
// the watch version expires or fails, with a backoff.
func (inf *Informer) RunEventWatch(ctx context.Context, sink func(WatchedEvent)) {
	backoff := time.Second
	const maxBackoff = 30 * time.Second
	for ctx.Err() == nil {
		rv, err := inf.listAllEvents(ctx, sink)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			inf.apiLog().Failed("list events", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = minDuration(backoff*2, maxBackoff)
			continue
		}
		backoff = time.Second
		inf.resumeWatch(ctx, "event watch", rv, func(rv string) (string, error) {
			resp, err := inf.openWatch(ctx, "api/v1/events", rv)
			if err != nil {
				return rv, err
			}
			defer resp.Body.Close()
			return streamWatch(resp.Body, rv, func(eventType string, object json.RawMessage) string {
				var e rawEvent
				if json.Unmarshal(object, &e) != nil {
					return ""
				}
				if eventType == "ADDED" || eventType == "MODIFIED" {
					sink(e.toWatched())
				}
				return e.Metadata.ResourceVersion
			})
		})
	}
}

func (inf *Informer) listAllEvents(ctx context.Context, sink func(WatchedEvent)) (string, error) {
	url := inf.apiBase + "/api/v1/events?limit=500"
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+inf.token)
		resp, err := inf.httpClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("list events: %w", err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxEventBody))
		resp.Body.Close()
		if err != nil {
			return "", fmt.Errorf("read events: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("list events: status %d", resp.StatusCode)
		}
		var list struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
				Continue        string `json:"continue"`
			} `json:"metadata"`
			Items []rawEvent `json:"items"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return "", fmt.Errorf("decode events: %w", err)
		}
		for _, e := range list.Items {
			sink(e.toWatched())
		}
		if list.Metadata.Continue == "" {
			return list.Metadata.ResourceVersion, nil
		}
		url = inf.apiBase + "/api/v1/events?limit=500&continue=" + list.Metadata.Continue
	}
}
