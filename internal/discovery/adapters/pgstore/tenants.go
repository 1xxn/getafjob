package pgstore

import (
	"context"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore/q"
)

var _ discovery.Tenants = (*Store)(nil)

// TenantCrawl names the Common Crawl index read last.
func (s *Store) TenantCrawl(ctx context.Context) (crawl string, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		crawl, err = qs.TenantCrawl(ctx)
		return err
	})
	return crawl, err
}

// SaveTenants adds the enumerated boards and replaces the tenant counts in one transaction.
func (s *Store) SaveTenants(ctx context.Context, crawl string, boards []discovery.Board, counts []discovery.TenantCount, at time.Time) (
	added int, err error,
) {
	p := q.InsertEnumeratedBoardsParams{}
	for _, b := range boards {
		cfg := string(b.Config)
		if cfg == "" {
			cfg = "{}"
		}
		p.Ats, p.Slugs, p.Configs = append(p.Ats, b.ATS), append(p.Slugs, b.Slug), append(p.Configs, cfg)
	}
	c := q.InsertTenantCountsParams{Crawl: crawl, CountedAt: at}
	for _, n := range counts {
		c.Systems, c.Supported, c.Tenants = append(c.Systems, n.System), append(c.Supported, n.Supported), append(c.Tenants, int64(n.Tenants))
	}
	err = s.system(ctx, func(qs *q.Queries) error {
		n, err := qs.InsertEnumeratedBoards(ctx, p)
		if err != nil {
			return err
		}
		added = int(n)
		if err := qs.ClearTenantCounts(ctx); err != nil {
			return err
		}
		return qs.InsertTenantCounts(ctx, c)
	})
	return added, err
}
