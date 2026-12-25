package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/portals/adapters/pgstore/q"
)

var _ portals.SiteStore = (*Store)(nil)

// SiteAccount returns the user's account with a site.
func (s *Store) SiteAccount(ctx context.Context, userID uuid.UUID, site string) (out portals.SealedAccount, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.SiteAccount(ctx, q.SiteAccountParams{UserID: userID, Site: site})
		if errors.Is(err, pgx.ErrNoRows) {
			return portals.ErrNoSiteAccount
		}
		out = portals.SealedAccount{Site: r.Site, Sealed: r.Sealed, CreatedAt: r.CreatedAt, WorksAt: r.WorksAt}
		return err
	})
	return out, err
}

// SiteAccounts lists the user's accounts with employers' sites.
func (s *Store) SiteAccounts(ctx context.Context, userID uuid.UUID) (out []portals.SealedAccount, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.SiteAccounts(ctx, userID)
		for _, r := range rows {
			out = append(out, portals.SealedAccount{Site: r.Site, Sealed: r.Sealed, CreatedAt: r.CreatedAt, WorksAt: r.WorksAt})
		}
		return err
	})
	return out, err
}

// AddSiteAccount stores an account; false when the site has one already.
func (s *Store) AddSiteAccount(ctx context.Context, userID uuid.UUID, a portals.SealedAccount) (added bool, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		n, err := qs.AddSiteAccount(ctx, q.AddSiteAccountParams{UserID: userID, Site: a.Site, Sealed: a.Sealed, CreatedAt: a.CreatedAt})
		added = n > 0
		return err
	})
	return added, err
}

// SiteAccountWorks records when the site first took the account.
func (s *Store) SiteAccountWorks(ctx context.Context, userID uuid.UUID, site string, at time.Time) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.SiteAccountWorks(ctx, q.SiteAccountWorksParams{UserID: userID, Site: site, WorksAt: &at})
	})
}

// DeleteSiteAccount removes a stored account.
func (s *Store) DeleteSiteAccount(ctx context.Context, userID uuid.UUID, site string) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.DeleteSiteAccount(ctx, q.DeleteSiteAccountParams{UserID: userID, Site: site})
	})
}
