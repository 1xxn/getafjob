package discovery

import (
	"context"
	"time"
)

// TenantCount is how many tenants of a job system a public URL index lists (ADR 0038, #677).
type TenantCount struct {
	System    string
	Supported bool // getafjob reads the boards of the system
	Tenants   int
}

// Tenants stores what a URL index lists: boards of the supported systems join the registry (origin "enumerated"),
// the counts of all systems replace those of the index read before.
type Tenants interface {
	// TenantCrawl names the index read last ("" before the first).
	TenantCrawl(ctx context.Context) (string, error)
	// SaveTenants adds the boards (one known under any spelling of its slug stays as it is) and replaces the
	// counts. It returns the number of boards added.
	SaveTenants(ctx context.Context, crawl string, boards []Board, counts []TenantCount, at time.Time) (added int, err error)
}
