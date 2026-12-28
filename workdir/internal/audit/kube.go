package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	kubeTimeout  = 30 * time.Second
	kubePageSize = 500
	maxKubeBody  = 64 << 20
)

// ErrForbidden is returned when RBAC refuses a read.
var ErrForbidden = errors.New("forbidden by RBAC")

// ErrNotFound is returned when an API or object does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when the object exists already, or has changed since
// it was read.
var ErrConflict = errors.New("already exists or changed")

// Kube is a minimal Kubernetes API client: paginated list and get for reads,
// create, update and delete for the RupturaReport objects only.
type Kube struct {
	Base   string
	Token  string
	Client *http.Client
}

// NewKube returns a client with a request timeout on top of client.
func NewKube(base, token string, client *http.Client) *Kube {
	c := *client
	c.Timeout = kubeTimeout
	return &Kube{Base: strings.TrimRight(base, "/"), Token: token, Client: &c}
}

// Get reads one object or document into out.
func (k *Kube) Get(ctx context.Context, path string, out any) error {
	return k.do(ctx, http.MethodGet, path, nil, out)
}

// List reads every item of a list path, page by page, calling each with the
// raw items of a page.
func (k *Kube) List(ctx context.Context, path string, each func(items []json.RawMessage) error) error {
	next := ""
	for {
		q := url.Values{"limit": {fmt.Sprint(kubePageSize)}}
		if next != "" {
			q.Set("continue", next)
		}
		var page struct {
			Metadata struct {
				Continue string `json:"continue"`
			} `json:"metadata"`
			Items []json.RawMessage `json:"items"`
		}
		if err := k.Get(ctx, path+"?"+q.Encode(), &page); err != nil {
			return err
		}
		if err := each(page.Items); err != nil {
			return err
		}
		if page.Metadata.Continue == "" {
			return nil
		}
		next = page.Metadata.Continue
	}
}

// Create posts an object to a collection path.
func (k *Kube) Create(ctx context.Context, path string, obj, out any) error {
	return k.do(ctx, http.MethodPost, path, obj, out)
}

// Update puts an object at its path.
func (k *Kube) Update(ctx context.Context, path string, obj, out any) error {
	return k.do(ctx, http.MethodPut, path, obj, out)
}

// Delete removes the object at path; a missing object is not an error.
func (k *Kube) Delete(ctx context.Context, path string) error {
	err := k.do(ctx, http.MethodDelete, path, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (k *Kube) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("audit: encode %s: %w", path, err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.Base+path, body)
	if err != nil {
		return fmt.Errorf("audit: request %s: %w", path, err)
	}
	if k.Token != "" {
		req.Header.Set("Authorization", "Bearer "+k.Token)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := k.Client.Do(req)
	if err != nil {
		return fmt.Errorf("audit: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%s %s: %w", method, path, ErrForbidden)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s %s: %w", method, path, ErrNotFound)
	case resp.StatusCode == http.StatusConflict:
		return fmt.Errorf("%s %s: %w", method, path, ErrConflict)
	case resp.StatusCode >= 300:
		return fmt.Errorf("audit: %s %s: HTTP %d", method, path, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxKubeBody)).Decode(out); err != nil {
		return fmt.Errorf("audit: decode %s: %w", path, err)
	}
	return nil
}
