package sources

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
)

// Patient sends through the slow client; every other request keeps the normal one.
func TestPatient(t *testing.T) {
	normal := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("timeout awaiting response headers")
	})}
	slow := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r,
			Body: io.NopCloser(strings.NewReader("<rss><item><title>x</title></item></rss>"))}, nil
	})}
	c := NewClient(normal).WithoutWaiting().Once().WithSlowClient(slow)
	read := func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err }
	ctx := context.Background()
	const feed = "https://www.example.de/feed.xml"
	if _, err := c.GetBytes(ctx, "test", feed, nil, "text/xml"); err == nil {
		t.Fatal("normal client: want an error")
	}
	if _, _, err := c.Patient().StreamConditional(ctx, "test", feed, "text/xml", discovery.Validators{}, read); err != nil {
		t.Fatalf("patient client: %v", err)
	}
	if _, err := c.GetBytes(ctx, "test", feed, nil, "text/xml"); err == nil {
		t.Fatal("Patient changed the normal client")
	}
}
