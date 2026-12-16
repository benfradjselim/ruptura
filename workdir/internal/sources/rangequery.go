package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Point is one sample of a range query: Unix seconds and value.
type Point struct {
	T float64 `json:"t"`
	V float64 `json:"v"`
}

// RangeSeries is one series of a range query with all its labels.
type RangeSeries struct {
	Labels map[string]string `json:"labels"`
	Points []Point           `json:"points"`
}

type promRangeResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Values [][2]interface{}  `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// QueryRange runs a range query from start to end at step.
func (t *Thanos) QueryRange(ctx context.Context, q string, start, end time.Time, step time.Duration) ([]RangeSeries, error) {
	params := url.Values{}
	params.Set("query", q)
	params.Set("start", strconv.FormatInt(start.Unix(), 10))
	params.Set("end", strconv.FormatInt(end.Unix(), 10))
	params.Set("step", strconv.FormatInt(int64(step.Seconds()), 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.baseURL+"/api/v1/query_range?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("sources: build request: %w", err)
	}
	if err := t.authorize(req); err != nil {
		return nil, err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sources: range query failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sources: unexpected HTTP status %d", resp.StatusCode)
	}
	var pr promRangeResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&pr); err != nil {
		return nil, fmt.Errorf("sources: decode response: %w", err)
	}
	if pr.Status != "success" {
		return nil, fmt.Errorf("sources: prometheus error: %s", pr.Error)
	}
	out := make([]RangeSeries, 0, len(pr.Data.Result))
	for _, r := range pr.Data.Result {
		series := RangeSeries{Labels: r.Metric, Points: make([]Point, 0, len(r.Values))}
		for _, v := range r.Values {
			ts, ok1 := v[0].(float64)
			s, ok2 := v[1].(string)
			if !ok1 || !ok2 {
				return nil, errors.New("sources: malformed sample")
			}
			value, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, fmt.Errorf("sources: parse value: %w", err)
			}
			series.Points = append(series.Points, Point{T: ts, V: value})
		}
		out = append(out, series)
	}
	return out, nil
}

// MetricNames returns every metric name Prometheus holds.
func (t *Thanos) MetricNames(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.baseURL+"/api/v1/label/__name__/values", nil)
	if err != nil {
		return nil, fmt.Errorf("sources: build request: %w", err)
	}
	if err := t.authorize(req); err != nil {
		return nil, err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sources: metric names: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sources: unexpected HTTP status %d", resp.StatusCode)
	}
	var out struct {
		Status string   `json:"status"`
		Data   []string `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return nil, fmt.Errorf("sources: decode metric names: %w", err)
	}
	if out.Status != "success" {
		return nil, errors.New("sources: metric names: prometheus error")
	}
	return out.Data, nil
}

// GetJSON reads a Prometheus API document, such as /api/v1/status/flags, and
// decodes its data field into out.
func (t *Thanos) GetJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("sources: build request: %w", err)
	}
	if err := t.authorize(req); err != nil {
		return err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("sources: %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sources: %s: unexpected HTTP status %d", path, resp.StatusCode)
	}
	var doc struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
		Error  string          `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&doc); err != nil {
		return fmt.Errorf("sources: decode %s: %w", path, err)
	}
	if doc.Status != "success" {
		return fmt.Errorf("sources: prometheus error on %s: %s", path, doc.Error)
	}
	if err := json.Unmarshal(doc.Data, out); err != nil {
		return fmt.Errorf("sources: decode %s data: %w", path, err)
	}
	return nil
}
