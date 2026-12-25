// Package fakeoidc is a small stand-in for Google's sign-in: discovery, a page to choose an account, codes with PKCE
// and signed ID tokens, all in memory. Tests and the development stack use it.
package fakeoidc

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Account is someone who can sign in.
type Account struct {
	Subject, Email, Name string
	Unverified           bool
	Domain               string // of a company account
}

type grant struct {
	account                    Account
	redirect, nonce, challenge string
}

// Server is the stand-in. Issuer is its address as the application reaches it, Public as a browser does.
type Server struct {
	Issuer, Public   string
	ClientID, Secret string
	// Redirect is the registered address of the application; the page for a browser leads nowhere else.
	Redirect string
	Now      func() time.Time
	// Change alters the claims of the next tokens (tests).
	Change func(claims map[string]any)

	key   *rsa.PrivateKey
	mu    sync.Mutex
	codes map[string]grant
}

// New returns a provider with a fresh key.
func New(address, clientID, secret string) (*Server, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	address = strings.TrimRight(address, "/")
	return &Server{Issuer: address, Public: address, ClientID: clientID, Secret: secret, Now: time.Now, key: key, codes: map[string]grant{}}, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Choose signs an account in for the authorization request at rawURL and returns where the browser goes next.
func (s *Server) Choose(rawURL string, a Account) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	return s.choose(u.Query(), u.Query().Get("redirect_uri"), a)
}

func (s *Server) choose(q url.Values, redirect string, a Account) (string, error) {
	back, err := url.Parse(redirect)
	if err != nil || q.Get("redirect_uri") != redirect || q.Get("client_id") != s.ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" {
		return "", fmt.Errorf("fakeoidc: bad request %v", q)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	code := hex.EncodeToString(b)
	s.mu.Lock()
	s.codes[code] = grant{account: a, redirect: redirect, nonce: q.Get("nonce"), challenge: q.Get("code_challenge")}
	s.mu.Unlock()
	back.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	return back.String(), nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		answer(w, map[string]string{"issuer": s.Issuer, "authorization_endpoint": s.Public + "/auth", "token_endpoint": s.Issuer + "/token", "jwks_uri": s.Issuer + "/keys"})
	case "/keys":
		answer(w, map[string]any{"keys": []any{map[string]string{"kid": "k1", "kty": "RSA", "alg": "RS256", "use": "sig",
			"n": b64(s.key.N.Bytes()), "e": b64(big.NewInt(int64(s.key.E)).Bytes())}}})
	case "/token":
		s.token(w, r)
	case "/auth":
		if email := r.FormValue("email"); r.Method == http.MethodPost && email != "" {
			sum := sha256.Sum256([]byte(email))
			_, domain, _ := strings.Cut(email, "@")
			next, err := s.choose(r.URL.Query(), s.Redirect, Account{Subject: hex.EncodeToString(sum[:8]), Email: email, Name: r.FormValue("name"), Domain: domain})
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><meta name="viewport" content="width=device-width"><title>Choose an account</title>
<body style="font-family:system-ui;max-width:32rem;margin:4rem auto;padding:0 1rem"><h1>Choose an account</h1><p>A stand-in for Google.</p>
<form method="post" action="/auth?%s"><p><input name="email" value="max.mustermann@example.org"> <input name="name" value="Max Mustermann"></p><button>Continue</button></form>`,
			html.EscapeString(r.URL.RawQuery))
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	g, ok := s.codes[r.PostFormValue("code")]
	delete(s.codes, r.PostFormValue("code"))
	s.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if !ok || r.PostFormValue("client_id") != s.ClientID || r.PostFormValue("client_secret") != s.Secret ||
		r.PostFormValue("redirect_uri") != g.redirect || b64(sum[:]) != g.challenge {
		w.WriteHeader(http.StatusBadRequest)
		answer(w, map[string]string{"error": "invalid_grant"})
		return
	}
	now := s.Now()
	c := map[string]any{"iss": s.Issuer, "aud": s.ClientID, "sub": g.account.Subject, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"nonce": g.nonce, "email": g.account.Email, "email_verified": !g.account.Unverified, "name": g.account.Name}
	if g.account.Domain != "" {
		c["hd"] = g.account.Domain
	}
	if s.Change != nil {
		s.Change(c)
	}
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1"})
	body, _ := json.Marshal(c)
	text := b64(head) + "." + b64(body)
	digest := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	if err != nil {
		http.Error(w, "no signature", http.StatusInternalServerError)
		return
	}
	answer(w, map[string]string{"id_token": text + "." + b64(sig), "access_token": "unused", "token_type": "Bearer"})
}

// TakeKey signs with the key of another server from now on, as someone would who does not have the listed one.
func (s *Server) TakeKey(from *Server) { s.key = from.key }
