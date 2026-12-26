package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) customerRoutes() []operatorRoute {
	return []operatorRoute{
		{pattern: "GET /admin/customers", role: identity.RoleSupport, handle: s.consoleCustomers},
		{pattern: "GET /admin/customers/{id}", role: identity.RoleSupport, handle: s.consoleCustomer},
		{pattern: "POST /admin/customers/{id}/message", role: identity.RoleSupport, code: "support.answer", own: true, handle: s.customerWrite},
		{pattern: "POST /admin/customers/{id}/sign-out", role: identity.RoleSupport, code: "admin.signed_out", handle: s.customerDo(s.customerSignOut)},
		{pattern: "POST /admin/customers/{id}/allowance", code: operator.CodeGift, own: true, handle: s.customerGive},
		{pattern: "POST /admin/customers/{id}/allowance/end", code: operator.CodeTakeBack, own: true, handle: s.customerDo(s.customerTakeBack)},
		{pattern: "POST /admin/customers/{id}/block", code: "admin.user_disabled", fresh: true, handle: s.customerDo(s.customerBlock(true))},
		{pattern: "POST /admin/customers/{id}/unblock", code: "admin.user_enabled", handle: s.customerDo(s.customerBlock(false))},
		{pattern: "POST /admin/customers/{id}/queue/empty", code: "admin.queue_emptied", fresh: true, handle: s.customerDo(s.customerEmptyQueue)},
		{pattern: "POST /admin/customers/{id}/role", code: "admin.role_changed", fresh: true, handle: s.customerDo(s.customerRole)},
		{pattern: "POST /admin/customers/{id}/delete", code: "admin.user_deleted", fresh: true, handle: s.customerDelete},
		{pattern: "GET /admin/customers/invite", handle: s.consoleInvites},
		{pattern: "POST /admin/customers/invite", code: "admin.invitation_created", fresh: true, limited: true, handle: s.consoleInvite},
		{pattern: "POST /admin/customers/invite/{id}/revoke", code: "admin.invitation_revoked", handle: s.consoleInviteRevoke},
		{pattern: "POST /admin/customers/waitlist", code: "admin.waitlist_invited", limited: true, handle: s.consoleWaitlist},
	}
}

var customerStates = []string{"", operator.StateHelp, operator.StateRunning, operator.StatePaused, operator.StateOff, operator.StateBlocked, operator.StateWaitlist, operator.StateInvited}

// consoleCustomers is the list: who are they, and who needs help?
func (s *Server) consoleCustomers(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	d := views.CustomersData{Name: u.DisplayName, List: list(r, "state", "q", "plan", "sort"), States: customerStates, Counts: map[string]int{}, Mail: s.Identity.MailEnabled()}
	f := operator.CustomerFilter{Query: d.List.Get("q"), Plan: d.List.Get("plan"), State: d.List.Get("state"), Sort: d.List.Get("sort"), Cursor: r.URL.Query().Get("after")}
	p, err := s.Operator.Customers(ctx, f)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Rows, d.Total, d.List.Next = p.Rows, p.Total, p.Next
	for _, state := range []string{"", operator.StateHelp, operator.StateWaitlist} { // the headline
		if f.State == state && f.Query == "" && f.Plan == "" {
			d.Counts[state] = p.Total
			continue
		}
		c, err := s.Operator.Customers(ctx, operator.CustomerFilter{State: state, Limit: 1})
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Counts[state] = c.Total
	}
	if d.Plans, err = s.planNames(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.Customers(d))
}

// planNames are the names of the plans by key, without those the console names itself (free, gift).
func (s *Server) planNames(ctx context.Context) ([][2]string, error) {
	if !s.Billing.Enabled() {
		return nil, nil
	}
	offers, err := s.Billing.Offers(ctx)
	if err != nil {
		return nil, err
	}
	var out [][2]string
	for _, o := range offers {
		if o.PriceCents > 0 {
			out = append(out, [2]string{o.Key, o.Title(views.Locale(ctx))})
		}
	}
	return out, nil
}

func (s *Server) consoleCustomer(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	s.customerPage(w, r, u, id, http.StatusOK, views.Form{})
}

// customerPage shows one customer; form keeps what was typed into a form that was not taken.
func (s *Server) customerPage(w http.ResponseWriter, r *http.Request, u *identity.User, id uuid.UUID, status int, form views.Form) {
	ctx := r.Context()
	c, err := s.Operator.Customer(ctx, id)
	if errors.Is(err, operator.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.CustomerData{Name: u.DisplayName, ID: id.String(), Customer: c, Owner: u.Role == identity.RoleOwner, Self: id == u.ID, Form: form, Support: s.Support.On(), Billing: s.Billing.Enabled(), Now: time.Now()}
	if d.Plans, err = s.planNames(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if d.Support {
		in, err := s.Support.Conversations(ctx, support.Filter{User: id, PerPage: 5})
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Conversations = in.List
	}
	if r.Method != http.MethodGet {
		w.Header().Set("HX-Replace-Url", "/admin/customers/"+id.String())
	}
	s.render(w, r, status, views.CustomerPage(d))
}

// customerDo carries out an action on an account and goes back to it. The action names the message to show.
func (s *Server) customerDo(do func(r *http.Request, by, id uuid.UUID) (string, error)) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := pathID(r)
		if !ok {
			s.notFound(w, r, u)
			return
		}
		logSubject(r, id)
		_, err := s.Identity.UserByID(r.Context(), id)
		key := ""
		if err == nil {
			key, err = do(r, u.ID, id)
		}
		switch {
		case err == nil:
		case errors.Is(err, identity.ErrNotFound), errors.Is(err, operator.ErrNotFound):
			s.notFound(w, r, u)
			return
		case errors.Is(err, identity.ErrLastAdmin):
			key = "last_owner_failed"
		case errors.Is(err, identity.ErrSelf):
			key = "self_failed"
		case errors.Is(err, identity.ErrNoPasskey):
			key = "no_passkey_failed"
		default:
			s.failed(w, r, u, err)
			return
		}
		if err != nil {
			logNothing(r)
		}
		s.flashed(w, r, "flash.console."+key, "/admin/customers/"+id.String())
	}
}

func (s *Server) customerSignOut(r *http.Request, by, id uuid.UUID) (string, error) {
	_, err := s.Identity.SignOutAccount(r.Context(), by, id)
	return "signed_out", err
}

func (s *Server) customerBlock(block bool) func(*http.Request, uuid.UUID, uuid.UUID) (string, error) {
	return func(r *http.Request, by, id uuid.UUID) (string, error) {
		return map[bool]string{true: "blocked", false: "unblocked"}[block], s.Identity.SetDisabled(r.Context(), by, id, block)
	}
}

func (s *Server) customerEmptyQueue(r *http.Request, _, id uuid.UUID) (string, error) {
	n, err := s.Apps.EmptyQueue(r.Context(), id)
	logDetail(r, "count", n)
	return "queue_emptied", err
}

func (s *Server) customerRole(r *http.Request, by, id uuid.UUID) (string, error) {
	role := r.PostFormValue("role")
	logDetail(r, "role", role)
	return "role", s.Identity.SetRole(r.Context(), by, id, identity.Role(role))
}

func (s *Server) customerTakeBack(r *http.Request, by, id uuid.UUID) (string, error) {
	return "allowance_ended", s.Operator.TakeBack(r.Context(), by, id)
}

// customerGive gives a customer another allowance than the one of the plan.
func (s *Server) customerGive(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	f := views.Form{Values: map[string]string{"per_month": strings.TrimSpace(r.PostFormValue("per_month")), "until": r.PostFormValue("until"), "reason": r.PostFormValue("reason")}, Errors: map[string]string{}}
	g := operator.Gift{Reason: f.Values["reason"]}
	n, err := strconv.Atoi(f.Values["per_month"])
	if err != nil || n < 1 && r.PostFormValue("unlimited") != "on" {
		n = -1 // the service names it as out of range
	}
	if g.PerMonth = n; r.PostFormValue("unlimited") == "on" {
		g.PerMonth = 0
	}
	if t, err := time.ParseInLocation(time.DateOnly, f.Values["until"], views.Zone(r.Context())); err == nil {
		end := t.AddDate(0, 0, 1) // the day counts
		g.Until = &end
	}
	err = s.Operator.Give(r.Context(), u.ID, id, g)
	var bad *operator.InvalidError
	switch {
	case err == nil:
		s.flashed(w, r, "flash.console.allowance", "/admin/customers/"+id.String())
	case errors.As(err, &bad):
		f.Errors[bad.Field] = views.T(r.Context(), "admin.invalid."+bad.Reason)
		s.customerPage(w, r, u, id, http.StatusUnprocessableEntity, f)
	case errors.Is(err, operator.ErrNotFound):
		s.notFound(w, r, u)
	default:
		s.failed(w, r, u, err)
	}
}

// customerWrite starts a conversation with a customer.
func (s *Server) customerWrite(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok || !s.Support.On() {
		s.notFound(w, r, u)
		return
	}
	text := r.PostFormValue("text")
	c, err := s.Support.Begin(r.Context(), u.ID, id, uuid.Nil, support.Topic(r.PostFormValue("topic")), text)
	if key := chatError(err); key != "" {
		s.customerPage(w, r, u, id, http.StatusUnprocessableEntity, views.Form{Values: map[string]string{"text": text}, Errors: map[string]string{"text": views.T(r.Context(), key)}})
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flashed(w, r, "flash.console.answered", "/admin/messages/"+c.ID.String())
}

// chatError is the text about a message that was not taken; empty for a server error or none.
func chatError(err error) string {
	switch {
	case errors.Is(err, support.ErrEmpty):
		return "admin.message.empty"
	case errors.Is(err, support.ErrTooLong):
		return "admin.message.long"
	case errors.Is(err, support.ErrFile):
		return "admin.message.file"
	}
	return ""
}

// customerDelete removes an account with all its data, the same way its owner can. An operator is made a customer first,
// so the last one can never go.
func (s *Server) customerDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok || s.Privacy == nil {
		s.notFound(w, r, u)
		return
	}
	logSubject(r, id)
	target, err := s.Identity.UserByID(r.Context(), id)
	if errors.Is(err, identity.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	back := "/admin/customers/" + id.String()
	switch {
	case target.Role.Operator():
		logNothing(r)
		s.flashed(w, r, "flash.console.delete_operator_failed", back)
	case !strings.EqualFold(strings.TrimSpace(r.PostFormValue("confirm")), target.Email):
		logNothing(r)
		s.flashed(w, r, "flash.console.delete_confirm_failed", back)
	default:
		if err := s.Privacy.DeleteAccount(r.Context(), id); err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.flashed(w, r, "flash.console.deleted", "/admin/customers")
	}
}

func (s *Server) consoleInvites(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.invitePage(w, r, u, http.StatusOK, views.InvitationsData{Form: views.Form{Values: map[string]string{"role": "user", "locale": string(u.Locale), "send": "on"}}})
}

func (s *Server) invitePage(w http.ResponseWriter, r *http.Request, u *identity.User, status int, d views.InvitationsData) {
	open, err := s.Identity.PendingInvites(r.Context())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Name, d.Mail, d.Open = u.DisplayName, s.Identity.MailEnabled(), open
	s.render(w, r, status, views.InvitePage(d))
}

// consoleInvite creates an invitation and shows its link once; with "send" it also goes out by mail, naming the
// operator (#630).
func (s *Server) consoleInvite(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	f := views.Form{Values: map[string]string{}, Errors: map[string]string{}}
	for _, n := range []string{"email", "role", "locale", "send"} {
		f.Values[n] = strings.TrimSpace(r.PostFormValue(n))
	}
	by := u.ID
	req := identity.InviteRequest{Email: f.Values["email"], Role: identity.Role(f.Values["role"]), By: &by, Locale: i18n.Parse(f.Values["locale"])}
	link, expires, err := s.Identity.CreateInvitation(ctx, req)
	logDetail(r, "role", f.Values["role"])
	d := views.InvitationsData{Form: f}
	switch {
	case err == nil:
		d.Link, d.Expires, d.To = link, expires, req.Email
		d.Form.Values = map[string]string{"role": "user", "locale": f.Values["locale"], "send": f.Values["send"]}
		if f.Values["send"] == "on" && s.Identity.MailEnabled() {
			if err := s.Identity.SendInvitation(ctx, req, link, expires); err != nil {
				s.Logger.WarnContext(ctx, "invitation mail failed", "err", err)
				d.NotSent = true
			} else {
				d.Sent = true
			}
		}
		s.invitePage(w, r, u, http.StatusOK, d)
		return
	case errors.Is(err, identity.ErrInvalidEmail):
		f.Errors["email"] = views.T(ctx, "admin.invalid.email")
	case errors.Is(err, identity.ErrEmailTaken):
		f.Errors["email"] = views.T(ctx, "admin.invite.taken")
	case errors.Is(err, identity.ErrInvalidRole):
		f.Errors["role"] = views.T(ctx, "admin.invalid.unknown")
	default:
		s.failed(w, r, u, err)
		return
	}
	s.invitePage(w, r, u, http.StatusUnprocessableEntity, d)
}

func (s *Server) consoleInviteRevoke(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	logDetail(r, "invitation", id)
	err := s.Identity.RevokeInvite(r.Context(), id)
	if err != nil && !errors.Is(err, identity.ErrNotFound) {
		s.failed(w, r, u, err)
		return
	}
	s.flashed(w, r, "flash.console.invite_revoked", "/admin/customers/invite")
}

// waitlistSteps are how many people of the waitlist one click invites.
var waitlistSteps = []int{10, 25, 50, 100}

// consoleWaitlist invites those who wait longest.
func (s *Server) consoleWaitlist(w http.ResponseWriter, r *http.Request, u *identity.User) {
	n, _ := strconv.Atoi(r.PostFormValue("count"))
	if !slices.Contains(waitlistSteps, n) || !s.Identity.MailEnabled() {
		s.notFound(w, r, u)
		return
	}
	sent, err := s.Identity.InviteWaiting(r.Context(), n)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "count", sent)
	s.flashed(w, r, "flash.console.waitlist", "/admin/customers?state="+operator.StateInvited)
}
