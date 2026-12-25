package portals

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type siteStore map[string]SealedAccount

func (s siteStore) SiteAccount(_ context.Context, _ uuid.UUID, site string) (SealedAccount, error) {
	a, ok := s[site]
	if !ok {
		return a, ErrNoSiteAccount
	}
	return a, nil
}
func (s siteStore) SiteAccounts(context.Context, uuid.UUID) (out []SealedAccount, _ error) {
	for _, a := range s {
		out = append(out, a)
	}
	return out, nil
}
func (s siteStore) AddSiteAccount(_ context.Context, _ uuid.UUID, a SealedAccount) (bool, error) {
	if _, ok := s[a.Site]; ok {
		return false, nil
	}
	s[a.Site] = a
	return true, nil
}
func (s siteStore) SiteAccountWorks(_ context.Context, _ uuid.UUID, site string, at time.Time) error {
	a := s[site]
	a.WorksAt = &at
	s[site] = a
	return nil
}
func (s siteStore) DeleteSiteAccount(_ context.Context, _ uuid.UUID, site string) error {
	delete(s, site)
	return nil
}

type plainCipher struct{}

func (plainCipher) SealLogin(_ context.Context, _ uuid.UUID, site, login, password string) ([]byte, error) {
	return []byte(site + "\n" + login + "\n" + password), nil
}
func (plainCipher) OpenLogin(_ context.Context, _ uuid.UUID, site string, sealed []byte) (string, string, error) {
	p := strings.Split(string(sealed), "\n")
	if len(p) != 3 || p[0] != site {
		return "", "", errors.New("sealed for another site")
	}
	return p[1], p[2], nil
}

func TestSiteAccounts(t *testing.T) {
	st, u, ctx := siteStore{}, uuid.New(), t.Context()
	s := NewSites(st, plainCipher{})
	if _, err := s.Account(ctx, u, "jobs.example.org", " "); !errors.Is(err, ErrNoSiteAccount) || len(st) != 0 {
		t.Fatalf("without an address: %v", err)
	}
	a, err := s.Account(ctx, u, "Jobs.Example.org", "max.mustermann@example.org")
	if err != nil || a.Host != "jobs.example.org" || a.Login != "max.mustermann@example.org" || a.WorksAt != nil {
		t.Fatalf("new account %+v, %v", a, err)
	}
	if err := s.Works(ctx, u, "jobs.example.org"); err != nil {
		t.Fatal(err)
	}
	again, err := s.Account(ctx, u, "jobs.example.org", "other@example.org")
	if err != nil || again.Password != a.Password || again.Login != a.Login || again.WorksAt == nil {
		t.Fatalf("the same account again: %+v, %v", again, err)
	}
	if list, err := s.List(ctx, u); err != nil || len(list) != 1 || list[0].Password != a.Password {
		t.Fatalf("list %+v, %v", list, err)
	}
	if err := s.Forget(ctx, u, "jobs.example.org"); err != nil || len(st) != 0 {
		t.Fatalf("forget: %v, %v", err, st)
	}
}

// Every password has what sites ask for and fits those that take 18 characters at most.
func TestNewPassword(t *testing.T) {
	seen := map[string]bool{}
	for range 500 {
		p, err := newPassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != pwLength || !strings.ContainsAny(p, pwLower) || !strings.ContainsAny(p, pwUpper) || !strings.ContainsAny(p, pwDigits) ||
			!strings.ContainsAny(p, pwSigns) || !strings.Contains(pwUpper, p[:1]) || seen[p] {
			t.Fatalf("password %q", p)
		}
		seen[p] = true
	}
}
