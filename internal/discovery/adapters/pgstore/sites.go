package pgstore

import (
	"context"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore/q"
)

var _ discovery.CareerSites = (*Store)(nil)

// SiteListRelease implements discovery.CareerSites.
func (s *Store) SiteListRelease(ctx context.Context, list string) (release string, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		release, err = qs.SiteListRelease(ctx, list)
		return err
	})
	return release, err
}

// SaveSiteList implements discovery.CareerSites: the sites and the release in one transaction.
func (s *Store) SaveSiteList(ctx context.Context, list, release string, sites []discovery.Site, at time.Time) (added int, err error) {
	p := q.InsertCareerSitesParams{List: list, AddedAt: at}
	for _, site := range sites {
		p.Domains, p.Companies = append(p.Domains, site.Domain), append(p.Companies, site.Company)
	}
	err = s.system(ctx, func(qs *q.Queries) error {
		n, err := qs.InsertCareerSites(ctx, p)
		if err != nil {
			return err
		}
		added = int(n)
		return qs.SaveSiteListRelease(ctx, q.SaveSiteListReleaseParams{List: list, Release: release, ReadAt: at})
	})
	return added, err
}

// DueSites implements discovery.CareerSites.
func (s *Store) DueSites(ctx context.Context, now time.Time, limit int) ([]discovery.Site, error) {
	var out []discovery.Site
	err := s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.DueCareerSites(ctx, q.DueCareerSitesParams{Now: now, MaxSites: int32(min(max(limit, 0), 100_000))})
		for _, r := range rows {
			out = append(out, discovery.Site{Domain: r.Domain, Company: r.Company})
		}
		return err
	})
	return out, err
}

// RecordSiteChecks implements discovery.CareerSites.
func (s *Store) RecordSiteChecks(ctx context.Context, checks []discovery.SiteCheck, at time.Time) (added int, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		added = 0
		for _, c := range checks {
			for _, b := range c.Boards {
				_, isNew, err := discoveredBoard(ctx, qs, b)
				if err != nil {
					return err
				}
				if isNew {
					added++
				}
			}
			if err := qs.RecordSiteCheck(ctx, q.RecordSiteCheckParams{Domain: c.Domain, Result: string(c.Result),
				CheckedAt: at, NextCheckAt: at.Add(c.Result.RecheckAfter())}); err != nil {
				return err
			}
		}
		return nil
	})
	return added, err
}
