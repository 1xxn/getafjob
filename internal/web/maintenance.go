package web

import (
	"context"
	"net/http"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
	"github.com/1xxn/getafjob/internal/web/views"
)

// MaintenanceService reads and sets the maintenance mode (#518); turning it on also stops the running runs.
type MaintenanceService interface {
	State(ctx context.Context) (maintenance.State, error)
	Set(ctx context.Context, on bool, message string) error
	// Hold keeps all applications from starting while the site stays open, until Release.
	Hold(ctx context.Context) error
	Release(ctx context.Context) error
}

// maintenanceRetry is the Retry-After of the maintenance page, in seconds.
const maintenanceRetry = "300"

// maintenanceOpen are the routes everyone reaches during maintenance: signing in and out, so admins get in, the
// legal texts, and what the law gives a customer at any time: to cancel and to withdraw. The payment provider reaches
// its own route as well, a payment does not wait for us.
var maintenanceOpen = map[string]bool{
	"GET /login": true, "POST /login": true, "GET /login/link/{token}": true, "POST /login/link/{token}": true,
	"POST /login/passkey/options": true, "POST /login/passkey": true, "POST /logout": true, "GET /privacy": true,
	"GET /imprint": true, "GET /terms": true, "GET /withdrawal": true, "GET /accessibility": true,
	"GET /cancel": true, "POST /cancel": true, "GET /withdraw": true, "POST /withdraw": true,
}

// maintenanceState returns the maintenance state; without a service, or when it cannot be read and was never
// read before, the instance counts as not in maintenance.
func (s *Server) maintenanceState(ctx context.Context) maintenance.State {
	if s.Maintenance == nil {
		return maintenance.State{}
	}
	st, err := s.Maintenance.State(ctx)
	if err != nil && !isCanceled(err) {
		s.Logger.WarnContext(ctx, "maintenance state", "err", err)
	}
	return st
}

// blockedForMaintenance answers with the maintenance page while the instance is in maintenance, except for admins
// and the open routes, and reports whether it answered.
func (s *Server) blockedForMaintenance(w http.ResponseWriter, r *http.Request, u *identity.User, st maintenance.State) bool {
	if !st.On || maintenanceOpen[r.Pattern] || (u != nil && u.Role == identity.RoleOwner) {
		return false
	}
	w.Header().Set("Retry-After", maintenanceRetry)
	w.Header().Set("X-Robots-Tag", "noindex")
	s.render(w, r, http.StatusServiceUnavailable, views.Maintenance(s.publicData(r, u), st.Message))
	return true
}
