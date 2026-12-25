package portals

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
)

// SiteAccount is a user's account with an employer's site, created on their behalf because a form wanted one.
type SiteAccount struct {
	Host            string // the site: its host, with the tenant where one host serves many companies
	Login, Password string
	CreatedAt       time.Time
	WorksAt         *time.Time // when the site first took it; nil: it may not exist there yet
}

// SealedAccount is a site account as the store keeps it.
type SealedAccount struct {
	Site      string
	Sealed    []byte // login and password
	CreatedAt time.Time
	WorksAt   *time.Time
}

// ErrNoSiteAccount reports a site the user has no account with.
var ErrNoSiteAccount = errors.New("no account with this site")

// SiteStore persists the accounts with employers' sites (row-level security).
type SiteStore interface {
	SiteAccount(ctx context.Context, userID uuid.UUID, site string) (SealedAccount, error)
	SiteAccounts(ctx context.Context, userID uuid.UUID) ([]SealedAccount, error)
	// AddSiteAccount stores an account; false when the site has one already.
	AddSiteAccount(ctx context.Context, userID uuid.UUID, a SealedAccount) (bool, error)
	SiteAccountWorks(ctx context.Context, userID uuid.UUID, site string, at time.Time) error
	DeleteSiteAccount(ctx context.Context, userID uuid.UUID, site string) error
}

// SiteCipher seals the login of an account with the user's key.
type SiteCipher interface {
	SealLogin(ctx context.Context, userID uuid.UUID, site, login, password string) ([]byte, error)
	OpenLogin(ctx context.Context, userID uuid.UUID, site string, sealed []byte) (login, password string, err error)
}

// Sites keeps the accounts with employers' sites.
type Sites struct {
	store  SiteStore
	cipher SiteCipher
	now    func() time.Time
}

// NewSites returns the service for accounts with employers' sites.
func NewSites(store SiteStore, cipher SiteCipher) *Sites {
	return &Sites{store: store, cipher: cipher, now: time.Now}
}

func siteName(site string) (string, error) {
	site = strings.ToLower(strings.TrimSpace(site))
	if site == "" || len(site) > 300 {
		return "", ErrNoSiteAccount
	}
	return site, nil
}

// Account returns the user's account with a site. If there is none it stores a new one with login and a generated
// password before anyone uses it, so that it is never lost.
func (s *Sites) Account(ctx context.Context, userID uuid.UUID, site, login string) (SiteAccount, error) {
	site, err := siteName(site)
	if err != nil {
		return SiteAccount{}, err
	}
	a, err := s.store.SiteAccount(ctx, userID, site)
	if errors.Is(err, ErrNoSiteAccount) {
		if login = strings.TrimSpace(login); login == "" || len(login) > 320 {
			return SiteAccount{}, ErrNoSiteAccount
		}
		password, perr := newPassword()
		if perr != nil {
			return SiteAccount{}, perr
		}
		sealed, serr := s.cipher.SealLogin(ctx, userID, site, login, password)
		if serr != nil {
			return SiteAccount{}, fmt.Errorf("seal the account: %w", serr)
		}
		if _, err := s.store.AddSiteAccount(ctx, userID, SealedAccount{Site: site, Sealed: sealed, CreatedAt: s.now()}); err != nil {
			return SiteAccount{}, err
		}
		a, err = s.store.SiteAccount(ctx, userID, site) // another run may have been first
	}
	if err != nil {
		return SiteAccount{}, err
	}
	return s.open(ctx, userID, a)
}

func (s *Sites) open(ctx context.Context, userID uuid.UUID, a SealedAccount) (SiteAccount, error) {
	login, password, err := s.cipher.OpenLogin(ctx, userID, a.Site, a.Sealed)
	if err != nil {
		return SiteAccount{}, fmt.Errorf("open the account: %w", err)
	}
	return SiteAccount{Host: a.Site, Login: login, Password: password, CreatedAt: a.CreatedAt, WorksAt: a.WorksAt}, nil
}

// Works records that the site took the account.
func (s *Sites) Works(ctx context.Context, userID uuid.UUID, site string) error {
	site, err := siteName(site)
	if err != nil {
		return err
	}
	return s.store.SiteAccountWorks(ctx, userID, site, s.now())
}

// List returns the user's accounts with their passwords, for the user themselves.
func (s *Sites) List(ctx context.Context, userID uuid.UUID) ([]SiteAccount, error) {
	sealed, err := s.store.SiteAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]SiteAccount, 0, len(sealed))
	for _, a := range sealed {
		o, err := s.open(ctx, userID, a)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// Forget deletes what is stored of an account; the account at the site stays.
func (s *Sites) Forget(ctx context.Context, userID uuid.UUID, site string) error {
	site, err := siteName(site)
	if err != nil {
		return err
	}
	return s.store.DeleteSiteAccount(ctx, userID, site)
}

// The characters of a password: every class sites ask for, without look-alikes and without signs some sites refuse.
const (
	pwLower   = "abcdefghijkmnpqrstuvwxyz"
	pwUpper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	pwDigits  = "23456789"
	pwSigns   = "!-_#"
	pwLength  = 16 // SuccessFactors takes 18 at most
	pwLetters = pwLower + pwUpper + pwDigits
)

// newPassword makes a random password with a letter in front (some sites want one there) and at least one character of
// every class.
func newPassword() (string, error) {
	pick := func(set string) (byte, error) {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return 0, err
		}
		return set[n.Int64()], nil
	}
	sets := []string{pwUpper, pwLower, pwDigits, pwSigns}
	for len(sets) < pwLength {
		sets = append(sets, pwLetters)
	}
	out := make([]byte, len(sets))
	for i, set := range sets {
		c, err := pick(set)
		if err != nil {
			return "", err
		}
		out[i] = c
	}
	for i := len(out) - 1; i > 1; i-- { // the first letter stays
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i)))
		if err != nil {
			return "", err
		}
		j := int(n.Int64()) + 1
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}
