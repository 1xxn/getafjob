package app

import (
	"github.com/1xxn/getafjob/internal/identity/adapters/oidc"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/web"
)

// newGoogle returns the sign-in with Google, nil when it is not configured.
func newGoogle(cfg config.Config) web.ExternalSignIn {
	if cfg.GoogleClientID == "" {
		return nil
	}
	return &oidc.Provider{Name: "google", Issuer: cfg.GoogleIssuer.String(), ClientID: cfg.GoogleClientID, Secret: cfg.GoogleClientSecret.Reveal(),
		Redirect: cfg.PublicURL.JoinPath("/login/google/callback").String(), HTTP: serviceClient(cfg, cfg.GoogleIssuer.Scheme)}
}
