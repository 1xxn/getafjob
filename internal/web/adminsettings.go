package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) settingRoutes() []operatorRoute {
	return []operatorRoute{
		{pattern: "GET /admin/settings", handle: s.consoleSettings},
		{pattern: "POST /admin/settings/{part}", code: operator.CodeSettings, own: true, handle: s.settingsSave},
	}
}

func (s *Server) consoleSettings(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.settingsShow(w, r, u, http.StatusOK, nil, nil)
}

// settingsShow shows the settings with where each comes from. typed are the values of a form that was not taken.
func (s *Server) settingsShow(w http.ResponseWriter, r *http.Request, u *identity.User, status int, typed *operator.Settings, problems map[string]string) {
	c, err := s.Operator.Current(r.Context())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.SettingsConsoleData{Name: u.DisplayName, Current: c, Values: c.Settings, Errors: problems, Billing: s.Billing.Enabled()}
	if typed != nil {
		d.Values = *typed
	}
	if r.Method != http.MethodGet {
		w.Header().Set("HX-Replace-Url", "/admin/settings")
	}
	s.render(w, r, status, views.SettingsConsole(d))
}

// settingsSave changes one part of the settings, or gives one setting back to its default.
func (s *Server) settingsSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	part := r.PathValue("part")
	var typed operator.Settings
	var bad *operator.InvalidError
	var err error
	number := func(key string) int { // what is no number is refused by the service
		v := strings.TrimSpace(r.PostFormValue(key))
		n, nerr := strconv.Atoi(v)
		if nerr != nil && v != "" {
			return -1
		}
		return n
	}
	text := func(key string) string { return strings.TrimSpace(r.PostFormValue("operator." + key)) }
	change := map[string]func(*operator.Settings){
		"sign-up": func(x *operator.Settings) {
			x.SignUp, x.MaxAccounts, x.SignUpsPerDay = r.PostFormValue("sign_up"), number("max_accounts"), number("sign_ups_per_day")
		},
		"free": func(x *operator.Settings) {
			x.FreePerMonth, x.FirstMonth = number("free_per_month"), number("first_month")
		},
		"contracts": func(x *operator.Settings) { x.ContractYears = number("contract_years") },
		"features": func(x *operator.Settings) {
			for _, n := range operator.Features {
				x.Features[n] = r.PostFormValue("feature."+n) == "on"
			}
		},
		"devices": func(x *operator.Settings) {
			for _, n := range operator.Systems {
				x.Devices[n] = r.PostFormValue("device." + n)
			}
		},
		"portals": func(x *operator.Settings) {
			for _, n := range operator.Sources {
				x.Sources[n] = r.PostFormValue("source."+n) == "on"
			}
		},
		"operator": func(x *operator.Settings) {
			x.Operator = operator.Texts{Name: text("name"), Address: oneLine(text("address")), Email: text("email"), Phone: text("phone"), Details: oneLine(text("details")), Processors: oneLine(text("processors"))}
		},
	}
	switch do, ok := change[part]; {
	case ok:
		err = s.Operator.Change(r.Context(), u.ID, func(x *operator.Settings) error {
			do(x)
			typed = *x
			return nil
		})
	case part == "reset":
		err = s.Operator.Reset(r.Context(), u.ID, r.PostFormValue("key"))
	default:
		s.notFound(w, r, u)
		return
	}
	switch {
	case errors.As(err, &bad) && part == "reset":
		s.flashed(w, r, "flash.console.reset_failed", "/admin/settings")
	case errors.As(err, &bad):
		s.settingsShow(w, r, u, http.StatusUnprocessableEntity, &typed, map[string]string{bad.Field: views.T(r.Context(), "admin.invalid."+bad.Reason)})
	case err != nil:
		s.failed(w, r, u, err)
	case part == "reset":
		s.flashed(w, r, "flash.console.saved", "/admin/settings")
	default:
		s.flashed(w, r, "flash.console.saved", "/admin/settings#"+part)
	}
}

// oneLine joins the lines of a field the way the settings keep them, with semicolons.
func oneLine(t string) string {
	lines := strings.FieldsFunc(t, func(c rune) bool { return c == '\n' || c == '\r' || c == ';' })
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool { return l == "" }), "; ")
}
