// Package alerts reads the open alerts of Prometheus from Alertmanager.
package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// Alert is a rule of deploy/observability/alerts.yaml that applies right now.
type Alert struct {
	Name    string // such as BackupOld
	Urgent  bool   // severity "page": somebody has to look now
	Since   time.Time
	Summary string // what is wrong, in English
	Help    string // where to look
}

// Client asks one Alertmanager.
type Client struct{ url *url.URL }

// New returns a client for the address of Alertmanager; nil without one.
func New(u *url.URL) *Client {
	if u == nil {
		return nil
	}
	return &Client{url: u}
}

// Firing returns the open alerts, urgent ones first, then the oldest first.
func (c *Client) Firing(ctx context.Context) ([]Alert, error) {
	if c == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	u := c.url.JoinPath("/api/v2/alerts")
	u.RawQuery = "active=true&silenced=false&inhibited=false"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.New("alertmanager does not answer")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("alertmanager answers %d", res.StatusCode)
	}
	var list []struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
		StartsAt    time.Time         `json:"startsAt"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("alertmanager: %w", err)
	}
	out := make([]Alert, 0, len(list))
	for _, a := range list {
		out = append(out, Alert{Name: a.Labels["alertname"], Urgent: a.Labels["severity"] == "page", Since: a.StartsAt,
			Summary: a.Annotations["summary"], Help: a.Annotations["description"]})
	}
	slices.SortFunc(out, func(a, b Alert) int {
		if a.Urgent != b.Urgent {
			if a.Urgent {
				return -1
			}
			return 1
		}
		return a.Since.Compare(b.Since)
	})
	return out, nil
}
