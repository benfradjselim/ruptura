package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Event is one Kubernetes Event about an object, Normal or Warning.
type Event struct {
	Kind      string    `json:"kind"`
	Namespace string    `json:"namespace,omitempty"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Reason    string    `json:"reason"`
	Message   string    `json:"message"`
	Count     int       `json:"count,omitempty"`
	First     time.Time `json:"first,omitempty"`
	Last      time.Time `json:"last"`
}

type objectEventList struct {
	Items []struct {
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
	} `json:"items"`
}

func parseObjectEvents(body []byte) ([]Event, error) {
	var list objectEventList
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("decode events: %w", err)
	}
	out := make([]Event, 0, len(list.Items))
	for _, it := range list.Items {
		last := it.LastTimestamp
		if last.IsZero() {
			last = it.Series.LastObservedTime
		}
		if last.IsZero() {
			last = it.EventTime
		}
		count := it.Count
		if count == 0 {
			count = it.Series.Count
		}
		out = append(out, Event{Kind: it.InvolvedObject.Kind, Namespace: it.InvolvedObject.Namespace, Name: it.InvolvedObject.Name,
			Type: it.Type, Reason: it.Reason, Message: it.Message, Count: count, First: it.FirstTimestamp, Last: last})
	}
	return out, nil
}

// ListEvents returns the Events of a namespace, or of the whole cluster when
// namespace is empty, matching a field selector such as
// involvedObject.kind=Node,involvedObject.name=worker-1.
func (inf *Informer) ListEvents(ctx context.Context, namespace, fieldSelector string) ([]Event, error) {
	path := "/api/v1/events"
	if namespace != "" {
		path = "/api/v1/namespaces/" + url.PathEscape(namespace) + "/events"
	}
	u := inf.apiBase + path + "?limit=1000"
	if fieldSelector != "" {
		u += "&fieldSelector=" + url.QueryEscape(fieldSelector)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+inf.token)
	resp, err := inf.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxEventBody))
	if err != nil {
		return nil, fmt.Errorf("read events: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list events: status %d", resp.StatusCode)
	}
	return parseObjectEvents(body)
}
