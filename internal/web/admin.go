package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// errDeleteAdmin refuses to delete an admin: take the role away first, so the last admin can never go.
var errDeleteAdmin = errors.New("web: delete an admin only after taking the role away")

// SystemFacts describe the running installation for the admin system page.
type SystemFacts struct {
	Postgres        string
	Migration       int64
	EgressProxy     bool
	EgressReachable *bool // nil: not checked (no proxy configured)
	Mail            bool
	PublicURL       string
	LastBackup      time.Time // zero: no backup recorded
	LastBackupBytes int64
}

// backupMaxAge is how old the last backup may be before the system page warns.
const backupMaxAge = 24 * time.Hour

// SystemService reports SystemFacts.
type SystemService interface {
	Facts(ctx context.Context) (SystemFacts, error)
}

// consoleRoutes are the addresses of the console.
func (s *Server) consoleRoutes() []operatorRoute {
	list := []operatorRoute{
		{pattern: "GET /admin", handle: func(w http.ResponseWriter, r *http.Request, _ *identity.User) {
			http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
		}},
		{pattern: "GET /admin/users", handle: s.adminUsers},
		{pattern: "POST /admin/invites", code: "admin.invitation_created", fresh: true, limited: true, handle: s.adminInvite},
		{pattern: "POST /admin/invites/{id}/revoke", code: "admin.invitation_revoked", handle: s.adminRevoke},
		{pattern: "POST /admin/users/{id}/role", code: "admin.role_changed", fresh: true, handle: s.adminRole},
		{pattern: "POST /admin/users/{id}/sign-out", code: "admin.signed_out", handle: s.adminSignOut},
		{pattern: "POST /admin/users/{id}/disable", code: "admin.user_disabled", fresh: true, handle: s.adminDisable(true)},
		{pattern: "POST /admin/users/{id}/enable", code: "admin.user_enabled", handle: s.adminDisable(false)},
		{pattern: "POST /admin/users/{id}/delete", code: "admin.user_deleted", fresh: true, handle: s.adminDelete},
		{pattern: "GET /admin/business", handle: s.adminBusiness},
		{pattern: "GET /admin/system", handle: s.adminSystem},
		{pattern: "POST /admin/maintenance", code: "admin.maintenance_changed", fresh: true, handle: s.adminMaintenance},
		{pattern: "GET /admin/runners", handle: s.adminRunners},
		{pattern: "GET /admin/sources", handle: s.adminSources},
		{pattern: "GET /admin/sources/live", handle: s.adminCrawlLive},
		{pattern: "POST /admin/sources", code: "admin.source_added", limited: true, handle: s.adminAddBoard},
		{pattern: "POST /admin/sources/crawl", code: "admin.crawl_started", limited: true, handle: s.adminCrawl},
		{pattern: "POST /admin/sources/{id}/enable", code: "admin.source_enabled", handle: s.adminSourceSwitch(true)},
		{pattern: "POST /admin/sources/{id}/disable", code: "admin.source_disabled", handle: s.adminSourceSwitch(false)},
		{pattern: "GET /admin/queue", handle: s.adminQueue},
		{pattern: "POST /admin/queue/{id}/retry", code: "admin.job_retried", handle: s.adminRetry},
	}
	if s.Billing.Enabled() {
		list = append(list, operatorRoute{pattern: "POST /admin/business/declarations/{id}", code: "admin.declaration_carried_out", fresh: true, handle: s.adminDeclaration})
	}
	return list
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.renderAdminUsers(w, r, u, http.StatusOK, views.AdminUsersData{Notice: adminNotice(r)})
}

func adminNotice(r *http.Request) string {
	if k := r.URL.Query().Get("done"); k != "" && strings.Trim(k, "abcdefghijklmnopqrstuvwxyz_") == "" {
		return views.T(r.Context(), "admin.done."+k)
	}
	return ""
}

func (s *Server) renderAdminUsers(w http.ResponseWriter, r *http.Request, u *identity.User, status int, d views.AdminUsersData) {
	ctx := r.Context()
	d.Mail = s.Identity.MailEnabled()
	users, err := s.Identity.Users(ctx)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	invites, err := s.Identity.PendingInvites(ctx)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	audit, _, err := s.Operator.Entries(ctx, operator.EntryFilter{Limit: 20})
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Name = u.DisplayName
	if d.Form.Values == nil {
		d.Form.Values = map[string]string{"role": "user"}
	}
	for _, x := range users {
		name := x.DisplayName
		if name == "" {
			name = x.Email
		}
		d.Users = append(d.Users, views.AdminUserRow{ID: x.ID.String(), Email: x.Email, Name: name, Role: string(x.Role),
			Created: views.When(ctx, x.CreatedAt), LastSeen: views.When(ctx, x.LastSeen), Sessions: x.Sessions,
			Passkey: x.Passkey, Disabled: x.Disabled, Self: x.ID == u.ID})
	}
	for _, i := range invites {
		d.Invites = append(d.Invites, views.AdminInviteRow{ID: i.ID.String(), Email: i.Email, Role: string(i.Role),
			Expires: views.When(ctx, i.ExpiresAt)})
	}
	for _, a := range audit {
		if text := auditText(ctx, a); text != "" {
			d.Audit = append(d.Audit, views.AdminAuditRow{At: views.When(ctx, a.At), Text: text})
		}
	}
	// Inviting, revoking or changing a user answers a POST under its own path; the address bar shows the users page,
	// so a reload neither lands on a 404 nor shows a one-time invitation link again.
	if r.Method == http.MethodPost {
		w.Header().Set("HX-Replace-Url", "/admin/users")
	}
	s.render(w, r, status, views.AdminUsersPage(d))
}

// auditText puts an admin action in words; the account an action was about is named by its address while it exists.
func auditText(ctx context.Context, a operator.Entry) string {
	who := func() string {
		if a.SubjectName != "" {
			return a.SubjectName
		}
		return views.T(ctx, "admin.audit.someone")
	}
	switch a.Code {
	case "admin.invitation_created":
		return views.T(ctx, "admin.audit.invited", "role", views.T(ctx, "admin.role."+fmt.Sprint(a.Details["role"])))
	case "admin.invitation_revoked":
		return views.T(ctx, "admin.audit.revoked")
	case "admin.role_changed":
		return views.T(ctx, "admin.audit.role", "user", who(), "role", views.T(ctx, "admin.role."+fmt.Sprint(a.Details["role"])))
	case "admin.signed_out":
		return views.T(ctx, "admin.audit.signed_out", "user", who())
	case "admin.user_disabled", "admin.user_enabled":
		return views.T(ctx, "admin.audit."+strings.TrimPrefix(a.Code, "admin.user_"), "user", who())
	case "admin.user_deleted":
		return views.T(ctx, "admin.audit.deleted")
	case "admin.source_enabled", "admin.source_disabled":
		return views.T(ctx, "admin.audit."+strings.TrimPrefix(a.Code, "admin."), "source", fmt.Sprint(a.Details["source"]))
	case "admin.maintenance_changed":
		if on, _ := a.Details["on"].(bool); on {
			return views.T(ctx, "admin.audit.maintenance_on")
		}
		return views.T(ctx, "admin.audit.maintenance_off")
	case "admin.crawl_started":
		return views.T(ctx, "admin.audit.crawl_started")
	case "admin.job_retried":
		return views.T(ctx, "admin.audit.job_retried", "job", fmt.Sprint(a.Details["job"]))
	}
	return ""
}

// adminInvite creates an invitation and shows its link once; with "send" it also mails the link in the chosen
// language, naming the admin as the inviter (#630).
func (s *Server) adminInvite(w http.ResponseWriter, r *http.Request, u *identity.User) {
	email, role := strings.TrimSpace(r.PostFormValue("email")), r.PostFormValue("role")
	send, locale := r.PostFormValue("send") == "on", r.PostFormValue("locale")
	by := u.ID
	req := identity.InviteRequest{Email: email, Role: identity.Role(role), By: &by, Locale: i18n.Parse(locale)}
	link, expires, err := s.Identity.CreateInvitation(r.Context(), req)
	logDetail(r, "role", role)
	d := views.AdminUsersData{Form: views.Form{Values: map[string]string{"email": email, "role": role, "locale": locale,
		"send": r.PostFormValue("send")}, Errors: map[string]string{}}}
	switch {
	case err == nil:
		d.Form.Values = nil
		d.Link, d.LinkExpires = link, views.When(r.Context(), expires)
		if send && s.Identity.MailEnabled() {
			if err := s.Identity.SendInvitation(r.Context(), req, link, expires); err != nil {
				s.Logger.WarnContext(r.Context(), "invitation mail failed", "err", err)
				d.Notice, d.Failed = views.T(r.Context(), "admin.invite.send_failed"), true
			} else {
				d.Notice = views.T(r.Context(), "admin.invite.sent", "email", email)
			}
		}
		s.renderAdminUsers(w, r, u, http.StatusOK, d)
		return
	case errors.Is(err, identity.ErrInvalidEmail):
		d.Form.Errors["email"] = views.T(r.Context(), "profile.error.email")
	case errors.Is(err, identity.ErrEmailTaken):
		d.Form.Errors["email"] = views.T(r.Context(), "admin.invite.taken")
	case errors.Is(err, identity.ErrInvalidRole):
		d.Form.Errors["email"] = views.T(r.Context(), "profile.error.invalid")
	default:
		s.failed(w, r, u, err)
		return
	}
	d.Notice, d.Failed = views.T(r.Context(), "admin.invite.failed"), true
	s.renderAdminUsers(w, r, u, http.StatusUnprocessableEntity, d)
}

func pathID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	return id, err == nil
}

// accountID reads the account an action is about and tells the log.
func accountID(r *http.Request) (uuid.UUID, bool) {
	id, ok := pathID(r)
	if ok {
		logSubject(r, id)
	}
	return id, ok
}

// adminDone answers an admin action: back to the list with a message, or the list with what went wrong.
func (s *Server) adminDone(w http.ResponseWriter, r *http.Request, u *identity.User, done string, err error) {
	var key string
	switch {
	case err == nil:
		http.Redirect(w, r, "/admin/users?done="+done, http.StatusSeeOther)
		return
	case errors.Is(err, identity.ErrNotFound):
		key = "admin.error.gone"
	case errors.Is(err, identity.ErrLastAdmin):
		key = "admin.error.last_admin"
	case errors.Is(err, identity.ErrSelf):
		key = "admin.error.self"
	case errors.Is(err, identity.ErrNoPasskey):
		key = "admin.error.no_passkey"
	case errors.Is(err, errDeleteAdmin):
		key = "admin.error.delete_admin"
	default:
		s.failed(w, r, u, err)
		return
	}
	s.renderAdminUsers(w, r, u, http.StatusConflict, views.AdminUsersData{Notice: views.T(r.Context(), key), Failed: true})
}

func (s *Server) adminRevoke(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	logDetail(r, "invitation", id)
	s.adminDone(w, r, u, "revoked", s.Identity.RevokeInvite(r.Context(), id))
}

func (s *Server) adminRole(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := accountID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	logDetail(r, "role", r.PostFormValue("role"))
	s.adminDone(w, r, u, "role", s.Identity.SetRole(r.Context(), u.ID, id, identity.Role(r.PostFormValue("role"))))
}

func (s *Server) adminSignOut(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := accountID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	_, err := s.Identity.SignOutAccount(r.Context(), u.ID, id)
	s.adminDone(w, r, u, "signed_out", err)
}

// adminDisable disables (disabled) or enables an account.
func (s *Server) adminDisable(disabled bool) func(http.ResponseWriter, *http.Request, *identity.User) {
	done := "enabled"
	if disabled {
		done = "disabled"
	}
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := accountID(r)
		if !ok {
			s.notFound(w, r, u)
			return
		}
		s.adminDone(w, r, u, done, s.Identity.SetDisabled(r.Context(), u.ID, id, disabled))
	}
}

// adminDelete removes an account with all its data, the same way the account owner can.
func (s *Server) adminDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := accountID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	if id == u.ID {
		s.adminDone(w, r, u, "", identity.ErrSelf)
		return
	}
	target, err := s.Identity.UserByID(r.Context(), id)
	if err != nil {
		s.adminDone(w, r, u, "", err)
		return
	}
	if target.Role.Operator() {
		s.adminDone(w, r, u, "", errDeleteAdmin)
		return
	}
	if s.Privacy == nil {
		s.failed(w, r, u, errors.New("privacy service unavailable"))
		return
	}
	if err := s.Privacy.DeleteAccount(r.Context(), id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.adminDone(w, r, u, "deleted", nil)
}

func (s *Server) adminSystem(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	bi := buildinfo.Get()
	yes := func(b bool) (string, ui.Tone) {
		if b {
			return views.T(ctx, "admin.system.on"), ui.Success
		}
		return views.T(ctx, "admin.system.off"), ui.Warning
	}
	rows := []views.AdminSystemRow{
		{Key: "admin.system.version", Value: bi.Version},
		{Key: "admin.system.commit", Value: bi.Commit},
		{Key: "admin.system.built", Value: bi.Date},
		{Key: "admin.system.go", Value: bi.GoVersion},
	}
	if s.System != nil {
		f, err := s.System.Facts(ctx)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		proxy, proxyTone := yes(f.EgressProxy)
		if f.EgressReachable != nil && *f.EgressReachable {
			proxy, proxyTone = views.T(ctx, "admin.system.reachable"), ui.Success
		} else if f.EgressReachable != nil {
			proxy, proxyTone = views.T(ctx, "admin.system.unreachable"), ui.Danger
		}
		backup, backupTone := views.T(ctx, "admin.system.backup_none"), ui.Warning
		if !f.LastBackup.IsZero() {
			backup = views.T(ctx, "admin.system.backup_at", "when", views.When(ctx, f.LastBackup),
				"size", views.Size(ctx, int(f.LastBackupBytes)))
			if backupTone = ui.Success; time.Since(f.LastBackup) > backupMaxAge {
				backupTone = ui.Warning
			}
		}
		mail, mailTone := yes(f.Mail)
		rows = append(rows,
			views.AdminSystemRow{Key: "admin.system.postgres", Value: f.Postgres},
			views.AdminSystemRow{Key: "admin.system.migration", Value: strconv.FormatInt(f.Migration, 10)},
			views.AdminSystemRow{Key: "admin.system.url", Value: f.PublicURL},
			views.AdminSystemRow{Key: "admin.system.egress", Value: proxy, Tone: proxyTone},
			views.AdminSystemRow{Key: "admin.system.backup", Value: backup, Tone: backupTone},
			views.AdminSystemRow{Key: "admin.system.mail", Value: mail, Tone: mailTone})
	}
	passkeys, tone := yes(s.Identity.PasskeysEnabled())
	rows = append(rows, views.AdminSystemRow{Key: "admin.system.passkeys", Value: passkeys, Tone: tone})
	rows = slices.DeleteFunc(rows, func(r views.AdminSystemRow) bool { return r.Value == "" })
	d := views.AdminSystemData{Name: u.DisplayName, Rows: rows}
	if s.Maintenance != nil {
		st, err := s.Maintenance.State(ctx)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Maintenance = &views.AdminMaintenance{On: st.On, Message: st.Message, Max: maintenance.MaxMessage}
		if st.On {
			d.Maintenance.Since = views.When(ctx, st.Since)
		}
	}
	s.render(w, r, http.StatusOK, views.AdminSystemPage(d))
}
