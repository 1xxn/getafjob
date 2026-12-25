// Package oidc signs people in with an account at an OpenID Connect provider (Google): the authorization code flow
// with PKCE. The ID token is checked in full: signature, issuer, audience, times and nonce.
package oidc

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

const (
	maxAnswer = 1 << 20
	skew      = time.Minute
	keysFor   = time.Hour
)

// ErrRefused reports an answer that does not belong to the sign-in this browser began, or that cannot be trusted.
var ErrRefused = errors.New("oidc: refused")

// Provider is an OpenID Connect provider.
type Provider struct {
	Name             string // as stored: google
	Issuer           string
	ClientID, Secret string
	Redirect         string // our address the provider sends people back to
	HTTP             *http.Client
	Now              func() time.Time

	mu     sync.Mutex
	meta   metadata
	keys   map[string]*rsa.PublicKey
	readAt time.Time
}

type metadata struct {
	Issuer string `json:"issuer"`
	Auth   string `json:"authorization_endpoint"`
	Token  string `json:"token_endpoint"`
	Keys   string `json:"jwks_uri"`
}

func (p *Provider) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (p *Provider) get(ctx context.Context, addr string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return err
	}
	return p.do(req, out)
}

func (p *Provider) do(req *http.Request, out any) error {
	res, err := p.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("oidc: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("oidc: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("oidc: status %d", res.StatusCode)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("oidc: unreadable answer")
	}
	return nil
}

// discover reads the provider's addresses once.
func (p *Provider) discover(ctx context.Context) (metadata, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.meta.Issuer != "" {
		return p.meta, nil
	}
	var m metadata
	if err := p.get(ctx, strings.TrimRight(p.Issuer, "/")+"/.well-known/openid-configuration", &m); err != nil {
		return m, err
	}
	if m.Issuer != strings.TrimRight(p.Issuer, "/") || m.Auth == "" || m.Token == "" || m.Keys == "" {
		return m, errors.New("oidc: the provider does not describe itself")
	}
	p.meta = m
	return m, nil
}

// Start begins a sign-in: where to send the browser, and what it has to keep until it is back.
func (p *Provider) Start(ctx context.Context) (addr, keep string, err error) {
	m, err := p.discover(ctx)
	if err != nil {
		return "", "", err
	}
	u, err := url.Parse(m.Auth)
	if err != nil {
		return "", "", err
	}
	state, nonce, verifier := random(), random(), random()
	challenge := sha256.Sum256([]byte(verifier))
	q := u.Query()
	for k, v := range map[string]string{"client_id": p.ClientID, "redirect_uri": p.Redirect, "response_type": "code", "scope": "openid email profile",
		"state": state, "nonce": nonce, "code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
		"prompt": "select_account"} {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String(), state + "." + nonce + "." + verifier, nil
}

// Finish trades the code the browser came back with for the account. keep is what Start gave the browser.
func (p *Provider) Finish(ctx context.Context, keep, state, code string) (identity.External, error) {
	parts := strings.Split(keep, ".")
	if len(parts) != 3 || code == "" || len(parts[0]) != 43 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(state)) != 1 {
		return identity.External{}, ErrRefused
	}
	m, err := p.discover(ctx)
	if err != nil {
		return identity.External{}, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {p.Redirect}, "client_id": {p.ClientID},
		"client_secret": {p.Secret}, "code_verifier": {parts[2]}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return identity.External{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		IDToken string `json:"id_token"`
	}
	if err := p.do(req, &out); err != nil {
		return identity.External{}, err
	}
	return p.verify(ctx, m, out.IDToken, parts[1])
}

type claims struct {
	Issuer   string          `json:"iss"`
	Audience json.RawMessage `json:"aud"`
	Subject  string          `json:"sub"`
	Expires  int64           `json:"exp"`
	Issued   int64           `json:"iat"`
	Nonce    string          `json:"nonce"`
	Email    string          `json:"email"`
	Verified bool            `json:"email_verified"`
	Name     string          `json:"name"`
	Locale   string          `json:"locale"`
	Domain   string          `json:"hd"` // the company account's domain
}

func (p *Provider) verify(ctx context.Context, m metadata, token, nonce string) (identity.External, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return identity.External{}, ErrRefused
	}
	var head struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var c claims
	if decode(parts[0], &head) != nil || decode(parts[1], &c) != nil || head.Alg != "RS256" {
		return identity.External{}, ErrRefused
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return identity.External{}, ErrRefused
	}
	key, err := p.key(ctx, m, head.Kid)
	if err != nil {
		return identity.External{}, err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return identity.External{}, ErrRefused
	}
	now := p.now()
	// Google writes its issuer with and without the scheme.
	if (c.Issuer != m.Issuer && "https://"+c.Issuer != m.Issuer) || !p.meant(c.Audience) || c.Subject == "" || c.Nonce != nonce ||
		now.After(time.Unix(c.Expires, 0).Add(skew)) || now.Before(time.Unix(c.Issued, 0).Add(-skew)) {
		return identity.External{}, ErrRefused
	}
	_, domain, _ := strings.Cut(strings.ToLower(c.Email), "@")
	return identity.External{Provider: p.Name, Subject: c.Subject, Email: c.Email, Name: c.Name, Verified: c.Verified,
		Owner:  c.Verified && domain != "" && (domain == "gmail.com" || domain == "googlemail.com" || domain == strings.ToLower(c.Domain)),
		Locale: i18n.Parse(c.Locale)}, nil
}

// meant reports whether the token was made for us and nobody else.
func (p *Provider) meant(raw json.RawMessage) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == p.ClientID
	}
	var list []string
	return json.Unmarshal(raw, &list) == nil && len(list) == 1 && list[0] == p.ClientID
}

func decode(part string, out any) error {
	b, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// key returns a signing key; an unknown one makes it read the provider's list again, at most once a minute.
func (p *Provider) key(ctx context.Context, m metadata, kid string) (*rsa.PublicKey, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if k := p.keys[kid]; k != nil && now.Sub(p.readAt) < keysFor {
		return k, nil
	}
	if p.keys == nil || now.Sub(p.readAt) >= time.Minute {
		var set struct {
			Keys []struct {
				Kid string `json:"kid"`
				Kty string `json:"kty"`
				N   string `json:"n"`
				E   string `json:"e"`
			} `json:"keys"`
		}
		if err := p.get(ctx, m.Keys, &set); err != nil {
			return nil, err
		}
		p.keys, p.readAt = map[string]*rsa.PublicKey{}, now
		for _, k := range set.Keys {
			n, nerr := base64.RawURLEncoding.DecodeString(k.N)
			e, eerr := base64.RawURLEncoding.DecodeString(k.E)
			if k.Kty != "RSA" || nerr != nil || eerr != nil || len(n) < 256 || len(e) == 0 || len(e) > 4 {
				continue
			}
			p.keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		}
	}
	if k := p.keys[kid]; k != nil {
		return k, nil
	}
	return nil, ErrRefused
}
