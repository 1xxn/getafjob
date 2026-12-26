package web

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views"
)

// overviewDays is how far the figures of the overview go back; the days before are what they are compared with.
const overviewDays = 30

// consoleOverview answers whether everything is fine: what needs the operator, how the last days went, what happened.
func (s *Server) consoleOverview(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, now := r.Context(), time.Now()
	owner := u.Role == identity.RoleOwner
	d := views.OverviewData{Name: u.DisplayName, Owner: owner, At: now, Billing: s.Billing.Enabled()}
	alerts, err := s.Operator.Alerts(ctx)
	if err != nil { // what was found is still worth showing
		s.Logger.WarnContext(ctx, "alerts", "err", err)
		d.Partly = true
	}
	d.Alerts = openAlerts(ctx, alerts)
	if d.Days, err = s.Operator.Days(ctx, now.AddDate(0, 0, 1-2*overviewDays), now); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if d.Quality, err = s.Operator.Quality(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if owner {
		if d.Log, _, err = s.Operator.Entries(ctx, operator.EntryFilter{Limit: 6}); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	d.New = len(d.Alerts) == 0 && !slices.ContainsFunc(d.Days, func(x operator.Day) bool {
		return x.Figures[operator.FigureSent] > 0 || x.Figures[operator.FigureSignUps] > 0
	})
	s.render(w, r, http.StatusOK, views.Overview(d))
}

// openAlerts are the alerts the reader can do something about: support does not see those that lead to closed pages.
func openAlerts(ctx context.Context, list []operator.Alert) []operator.Alert {
	c := views.ShellFrom(ctx).Console
	if c == nil || c.Owner {
		return list
	}
	return slices.DeleteFunc(slices.Clone(list), func(a operator.Alert) bool { return !c.MayOpen(a.Href) })
}
