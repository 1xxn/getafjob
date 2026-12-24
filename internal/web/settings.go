package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

// oldSettings lead the earlier settings pages to where their fields are now.
var oldSettings = map[string]string{"search": "/autopilot", "automation": "/autopilot", "integrations": "/settings/connections"}

// settingsPage shows notifications or connections; the account has its own handler.
func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	section := r.PathValue("section")
	if to, ok := oldSettings[section]; ok {
		http.Redirect(w, r, to, http.StatusMovedPermanently)
		return
	}
	switch {
	case section == "notifications":
		np, err := s.notifyPreferences(r.Context(), u)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.renderNotifications(w, r, u, http.StatusOK, notifyForm(np))
	case section == "connections" && s.Features.Connections():
		f, err := s.connectionsForm(r.Context(), u)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.renderConnections(w, r, u, http.StatusOK, f)
	default:
		s.notFound(w, r, u)
	}
}

// notifyPreferences are the user's notification preferences, the defaults until they save some.
func (s *Server) notifyPreferences(ctx context.Context, u *identity.User) (notify.Preferences, error) {
	if s.Notify == nil {
		return notify.DefaultPreferences(u.ID, u.Email), nil
	}
	return s.Notify.GetPreferences(ctx, u.ID)
}

func notifyForm(np notify.Preferences) views.Form {
	return views.Form{
		Values: map[string]string{"summary_time": cmp.Or(np.DailySummaryTime, "18:00"), "quiet_start": cmp.Or(np.QuietHoursStart, "22:00"),
			"quiet_end": cmp.Or(np.QuietHoursEnd, "08:00"), "ntfy_url": cmp.Or(np.NtfyURL, "https://ntfy.sh"), "ntfy_topic": np.NtfyTopic, "ntfy_token": np.NtfyToken},
		Checks: map[string]bool{"mail_needs_you": np.EmailNeedsInput || np.EmailApprovals, "mail_new_jobs": np.EmailNewJobs,
			"mail_summary": np.EmailDailySummary, "push": np.WebPushEnabled, "push_new_jobs": np.NewJobs, "push_summary": np.DailySummaryEnabled,
			"quiet": np.QuietHoursEnabled, "ntfy": np.NtfyEnabled},
	}
}

func (s *Server) renderNotifications(w http.ResponseWriter, r *http.Request, u *identity.User, status int, f views.Form) {
	d := views.NotificationsData{Name: u.DisplayName, Email: u.Email, Form: f, Push: s.VAPIDPublicKey != "", Zone: s.TimeZone.String()}
	if s.Searches != nil {
		list, err := s.Searches.List(r.Context(), u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		for _, x := range list {
			d.Searches = append(d.Searches, views.SearchRow{ID: strconv.FormatInt(x.ID, 10), Name: x.Name})
		}
	}
	s.render(w, r, status, views.NotificationsPage(d))
}

func (s *Server) notificationsSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	on := func(name string) bool { return r.PostFormValue(name) == "on" }
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	np, err := s.notifyPreferences(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	np.EmailNeedsInput, np.EmailApprovals = on("mail_needs_you"), on("mail_needs_you")
	np.EmailNewJobs, np.EmailDailySummary = on("mail_new_jobs"), on("mail_summary")
	np.EmailEnabled = np.AnyEmailEvent()
	if s.VAPIDPublicKey != "" {
		np.WebPushEnabled = on("push")
	}
	np.NewJobs, np.DailySummaryEnabled = on("push_new_jobs"), on("push_summary")
	np.DailySummaryTime = cmp.Or(v("summary_time"), np.DailySummaryTime)
	np.QuietHoursEnabled = on("quiet")
	np.QuietHoursStart, np.QuietHoursEnd = cmp.Or(v("quiet_start"), np.QuietHoursStart), cmp.Or(v("quiet_end"), np.QuietHoursEnd)
	if s.Features.Ntfy { // switched off, the stored ntfy settings stay as they are
		np.NtfyEnabled, np.NtfyTopic = on("ntfy"), v("ntfy_topic")
		np.NtfyURL, np.NtfyToken = cmp.Or(v("ntfy_url"), np.NtfyURL), cmp.Or(v("ntfy_token"), np.NtfyToken)
	}
	if bad := np.Invalid(); len(bad) > 0 {
		f := posted(r)
		names := map[string]string{"daily_summary_time": "summary_time", "quiet_hours_start": "quiet_start", "quiet_hours_end": "quiet_end"}
		for _, b := range bad {
			f.Errors[cmp.Or(names[b], b)] = views.T(r.Context(), "profile.error.invalid")
		}
		f.Notice, f.Failed = views.T(r.Context(), "profile.invalid"), true
		s.renderNotifications(w, r, u, http.StatusUnprocessableEntity, f)
		return
	}
	if s.Notify != nil {
		if err := s.Notify.SavePreferences(r.Context(), np); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.flash(w, "flash.saved")
	http.Redirect(w, r, "/settings/notifications", http.StatusSeeOther)
}

func (s *Server) notifyTest(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Notify != nil {
		if err := s.Notify.SendTestNotification(r.Context(), u.ID); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.flash(w, "flash.tested")
	http.Redirect(w, r, "/settings/notifications", http.StatusSeeOther)
}

// searchDelete ends the alerts of a saved search. Searches can no longer be saved: the autopilot looks for one set
// of wishes.
func (s *Server) searchDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Searches == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.notFound(w, r, u)
		return
	}
	if _, err := s.Searches.Delete(r.Context(), u.ID, id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/settings/notifications#searches", http.StatusSeeOther)
}

// connectionsForm holds the mailbox, the job portals and where applications are sent from.
func (s *Server) connectionsForm(ctx context.Context, u *identity.User) (views.Form, error) {
	st, err := s.settings(ctx, u)
	if err != nil {
		return views.Form{}, err
	}
	f := views.Form{Values: map[string]string{"runner_choice": string(cmp.Or(st.RunnerChoice, application.RunnerServer))},
		Checks: map[string]bool{"easy_apply_enabled": st.EasyApplyEnabled, "easy_apply_terms_accepted": st.EasyApplyTermsAcceptedAt != nil}}
	// A way of sending the operator switched off keeps the user's applications waiting; say so and offer the server.
	if c := f.Values["runner_choice"]; !slices.Contains(s.Features.Runners(), c) {
		f.Values["runner_off"], f.Values["runner_choice"] = c, string(application.RunnerServer)
	}
	if s.Tracking != nil {
		if mb, err := s.Tracking.GetMailbox(ctx, u.ID); err == nil {
			f.Values["mailbox_host"], f.Values["mailbox_username"] = mb.Host, mb.Username
			if mb.Port > 0 {
				f.Values["mailbox_port"] = strconv.Itoa(mb.Port)
			}
			f.Checks["mailbox_enabled"] = mb.Enabled
			f.Values["mailbox_state"], f.Values["mailbox_checked"] = mailboxState(ctx, mb)
		}
	}
	if s.Portals != nil {
		if accounts, err := s.Portals.ListAccounts(ctx, u.ID); err == nil {
			for _, a := range accounts {
				f.Values["portal_status_"+a.Portal] = a.Status
				if a.DailyLimit > 0 {
					f.Values["portal_limit_"+a.Portal] = strconv.Itoa(a.DailyLimit)
				}
			}
		}
	}
	return f, nil
}

func (s *Server) renderConnections(w http.ResponseWriter, r *http.Request, u *identity.User, status int, f views.Form) {
	if n, ok := r.Context().Value(secretNoticeKey{}).(string); ok {
		f.Notice = n
	}
	s.render(w, r, status, views.ConnectionsPage(u.DisplayName, f))
}

func (s *Server) connectionsSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if !s.Features.Connections() {
		s.notFound(w, r, u)
		return
	}
	ctx := r.Context()
	w.Header().Set("HX-Replace-Url", "/settings/connections")
	if portal := strings.TrimSpace(r.PostFormValue("disconnect_portal")); portal != "" {
		if s.Portals != nil && portals.ValidatePortal(portal) == nil {
			if err := s.Portals.Disconnect(ctx, u.ID, portal); err != nil {
				s.failed(w, r, u, err)
				return
			}
		}
		s.connectionsSaved(w, r)
		return
	}
	st, err := s.settings(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	errs := map[string]string{}
	if c := application.RunnerChoice(r.PostFormValue("runner_choice")); c != "" {
		st.RunnerChoice = c
		if !slices.Contains(s.Features.Runners(), string(c)) {
			errs["runner_choice"] = "profile.error.invalid"
		}
	}
	if s.Features.EasyApply {
		st.EasyApplyEnabled = r.PostFormValue("easy_apply_enabled") == "on"
		if r.PostFormValue("easy_apply_terms_accepted") == "on" && st.EasyApplyTermsAcceptedAt == nil {
			now := time.Now()
			st.EasyApplyTermsAcceptedAt = &now
		}
		if st.EasyApplyEnabled && st.EasyApplyTermsAcceptedAt == nil {
			errs["easy_apply_terms_accepted"] = "profile.error.terms_required"
		}
	}
	port := 993
	if v := strings.TrimSpace(r.PostFormValue("mailbox_port")); v != "" && s.Features.Mailbox {
		n, err := strconv.ParseUint(v, 10, 16)
		if port = int(n); err != nil || n == 0 {
			errs["mailbox_port"] = "profile.error.invalid"
		}
	}
	if len(errs) > 0 {
		f, err := s.connectionsForm(ctx, u)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		p := posted(r)
		for k, v := range p.Values {
			f.Values[k], f.Checks[k] = v, p.Checks[k]
		}
		f.Errors = map[string]string{}
		for k, code := range errs {
			f.Errors[k] = views.T(ctx, code)
		}
		f.Notice, f.Failed = views.T(ctx, "profile.invalid"), true
		s.renderConnections(w, r, u, http.StatusUnprocessableEntity, f)
		return
	}
	if err := s.saveConnections(r, u, st, port); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.connectionsSaved(w, r)
}

func (s *Server) connectionsSaved(w http.ResponseWriter, r *http.Request) {
	s.flash(w, "flash.saved")
	http.Redirect(w, r, "/settings/connections", http.StatusSeeOther)
}

func (s *Server) saveConnections(r *http.Request, u *identity.User, st application.Settings, port int) error {
	ctx := r.Context()
	if s.Apps != nil {
		if err := s.Apps.SaveSettings(ctx, u.ID, st); err != nil {
			return err
		}
	}
	if s.Portals != nil {
		for _, portal := range []string{portals.PortalLinkedIn, portals.PortalIndeed} {
			if n, err := strconv.Atoi(r.PostFormValue("portal_limit_" + portal)); err == nil && n >= portals.MinDailyLimit && n <= portals.MaxDailyLimit {
				if err := s.Portals.SetDailyLimit(ctx, u.ID, portal, n); err != nil {
					return err
				}
			}
		}
	}
	host, user := strings.TrimSpace(r.PostFormValue("mailbox_host")), strings.TrimSpace(r.PostFormValue("mailbox_username"))
	if s.Tracking == nil || !s.Features.Mailbox || host == "" || user == "" {
		return nil
	}
	return s.Tracking.SaveMailbox(ctx, u.ID, host, port, true, user, r.PostFormValue("mailbox_password"), r.PostFormValue("mailbox_enabled") == "on")
}

// secretNoticeKey carries a notice with a fresh secret (pairing code, connection key) into the settings page.
type secretNoticeKey struct{}

// showSecret answers the POST with the connections page and the secret in its notice. A redirect would put the
// secret into the URL, and with it into the history, logs and referrers; the answer is never cached.
func (s *Server) showSecret(w http.ResponseWriter, r *http.Request, u *identity.User, notice string) {
	w.Header().Set("HX-Replace-Url", "/settings/connections")
	r = r.WithContext(context.WithValue(r.Context(), secretNoticeKey{}, notice))
	f, err := s.connectionsForm(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.renderConnections(w, r, u, http.StatusOK, f)
}

func (s *Server) assistPair(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Assist == nil || !s.Features.Extension {
		s.notFound(w, r, u)
		return
	}
	code, err := s.Assist.GeneratePairingCode(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.showSecret(w, r, u, views.T(r.Context(), "profile.assist.code", "code", code))
}

func (s *Server) runnerToken(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Apps == nil || !s.Features.HomeRunner {
		s.notFound(w, r, u)
		return
	}
	tok, err := s.Apps.GenerateHomeRunnerToken(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.showSecret(w, r, u, views.T(r.Context(), "profile.home_runner.token_notice", "key", tok, "env", "GETAFJOB_GATEWAY_TOKEN"))
}

// mailboxState says what the last inbox check found: "" (no mailbox), "waiting" (not checked yet), "ok" or
// "failed", with the time of the check. The worker's raw IMAP error stays in the log; the page explains in words.
func mailboxState(ctx context.Context, mb tracking.MailboxAccount) (state, checked string) {
	switch {
	case mb.Host == "" || !mb.Enabled:
		return "", ""
	case mb.LastCheckedAt == nil:
		return "waiting", ""
	case mb.LastError != "":
		return "failed", views.Since(ctx, *mb.LastCheckedAt)
	default:
		return "ok", views.Since(ctx, *mb.LastCheckedAt)
	}
}
