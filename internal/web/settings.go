package web

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The settings: an overview and one page per topic. Each topic saves on its own and leads back to itself.

// oldSettings lead the earlier settings pages to their topic.
var oldSettings = map[string]string{"notifications": "notify", "connections": "advanced", "integrations": "advanced", "account": "sign-in",
	"search": "apply", "automation": "apply"}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.renderSettings(w, r, u, http.StatusOK, "", nil)
}

func (s *Server) settingsTopic(w http.ResponseWriter, r *http.Request, u *identity.User) {
	topic := r.PathValue("topic")
	if now := oldSettings[topic]; now != "" {
		http.Redirect(w, r, "/settings/"+now, http.StatusMovedPermanently)
		return
	}
	s.renderSettings(w, r, u, http.StatusOK, topic, nil)
}

// renderSettings shows the page of a topic, or the overview without one; change puts in what an action has to say.
func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, u *identity.User, status int, topic string, change func(*views.SettingsData)) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	d, err := s.settingsData(r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Topics = settingsTopics(r.Context(), d)
	if topic == "" {
		s.render(w, r, status, views.SettingsPage(d))
		return
	}
	if !slices.ContainsFunc(d.Topics, func(t views.Topic) bool { return t.Key == topic && t.Href == "/settings/"+topic }) {
		http.Redirect(w, r, "/settings", http.StatusSeeOther) // not for good: the operator may switch a topic on again
		return
	}
	d.Topic = topic
	if change != nil {
		change(&d)
		w.Header().Set("HX-Replace-Url", "/settings/"+topic)
	}
	s.render(w, r, status, views.SettingsTopic(d))
}

// settingsTopics are the topics with how each is set, in words.
func settingsTopics(ctx context.Context, d views.SettingsData) []views.Topic {
	f := d.Form
	on := 0
	for _, k := range []string{"mail_needs_you", "mail_new_jobs", "mail_summary", "mail_weekly", "mail_news"} {
		if f.Checks[k] {
			on++
		}
	}
	mails := T(ctx, "settings.is.mails", "n", on)
	if f.Checks["quiet"] {
		mails += ", " + T(ctx, "settings.is.quiet", "from", f.Values["quiet_start"], "to", f.Values["quiet_end"])
	}
	apply := T(ctx, "settings.is.off")
	if f.Checks["mandate"] && f.Values["mode"] != "" {
		apply = T(ctx, "mode."+f.Values["mode"], "n", f.Values["daily_limit"])
	}
	out := []views.Topic{{Key: "apply", State: apply}, {Key: "notify", State: mails},
		{Key: "mail", State: cmp.Or(d.Address, T(ctx, "settings.address_none", "email", d.Email))},
		{Key: "sign-in", State: T(ctx, "settings.is.sign_in", "keys", len(d.Passkeys), "n", len(d.Sessions))}}
	if views.BillingOn(ctx) {
		out = append(out, views.Topic{Key: "plan", Href: "/plan", State: T(ctx, "settings.plan_text")})
	}
	out = append(out, views.Topic{Key: "look", State: T(ctx, "locale."+string(views.Locale(ctx))) + " · " + T(ctx, "settings.theme."+cmp.Or(d.Theme, "system"))},
		views.Topic{Key: "data", State: T(ctx, "settings.is.data")})
	if d.AdvancedOn(ctx) {
		state := T(ctx, "settings.is.advanced")
		switch {
		case d.RunnerOff:
			state = T(ctx, "settings.runner_off")
		case d.MailboxState == "failed":
			state = T(ctx, "settings.mailbox") + ": " + T(ctx, "settings.mailbox.failed", "when", d.Checked)
		}
		out = append(out, views.Topic{Key: "advanced", State: state})
	}
	for i := range out {
		out[i].Href = cmp.Or(out[i].Href, "/settings/"+out[i].Key)
	}
	return out
}

func (s *Server) settingsData(r *http.Request, u *identity.User) (views.SettingsData, error) {
	ctx := r.Context()
	d := views.SettingsData{Name: u.DisplayName, Email: u.Email, Push: s.VAPIDPublicKey != "", Model: s.legal(r.Context()).Model,
		Papers: s.Papers != nil, Exportable: s.Privacy != nil, Theme: cookieTheme(r)}
	if r.URL.Query().Get("added") == "1" {
		d.Notice = T(ctx, "passkey.added")
	}
	var err error
	if d.Form, err = s.applyForm(ctx, u); err != nil {
		return d, err
	}
	np, err := s.notifyPreferences(ctx, u)
	if err != nil {
		return d, err
	}
	merge(d.Form, notifyForm(np))
	if s.Papers != nil {
		o, err := s.Papers.Options(ctx, u.ID)
		if err != nil {
			return d, err
		}
		d.Form.Checks["tailor_cv"], d.Form.Checks["letters"] = o.TailorCV, o.Letters
	}
	if s.Searches != nil {
		list, err := s.Searches.List(ctx, u.ID)
		if err != nil {
			return d, err
		}
		for _, x := range list {
			d.Searches = append(d.Searches, views.SearchRow{ID: strconv.FormatInt(x.ID, 10), Name: x.Name})
		}
	}
	if err := s.mailSettings(ctx, u, &d); err != nil {
		return d, err
	}
	if err := s.connectionSettings(ctx, u, &d); err != nil {
		return d, err
	}
	return d, s.signInSettings(r, u, &d)
}

func merge(f, more views.Form) {
	for k, v := range more.Values {
		f.Values[k] = v
	}
	for k, v := range more.Checks {
		f.Checks[k] = v
	}
}

// mailSettings fills the user's address, their mailbox and the accounts at employers.
func (s *Server) mailSettings(ctx context.Context, u *identity.User, d *views.SettingsData) error {
	if s.Mail != nil {
		addr, _, err := s.Mail.Address(ctx, u.ID)
		if err != nil {
			return err
		}
		if d.Address = addr; addr != "" {
			a, err := s.Mail.AddressSettings(ctx, u.ID)
			if err != nil {
				return err
			}
			d.Form.Checks["in_forms"], d.Form.Checks["follow_up"] = a.InForms, a.AutoFollowUp
		}
	}
	if s.Tracking != nil && s.features(ctx).Mailbox {
		mb, err := s.Tracking.GetMailbox(ctx, u.ID)
		if err == nil {
			d.Form.Values["mailbox_host"], d.Form.Values["mailbox_username"] = mb.Host, mb.Username
			d.Form.Values["mailbox_port"] = strconv.Itoa(cmp.Or(mb.Port, 993))
			d.Form.Checks["mailbox_enabled"] = mb.Enabled
			d.MailboxState, d.Checked = mailboxState(ctx, mb)
		}
	}
	if s.SiteAccounts != nil {
		list, err := s.SiteAccounts.List(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, a := range list {
			d.Accounts = append(d.Accounts, views.SiteAccountRow{Host: a.Host, Login: a.Login, Created: views.Date(ctx, a.CreatedAt)})
		}
	}
	return nil
}

// signInSettings fills the passkeys and the signed-in browsers.
func (s *Server) signInSettings(r *http.Request, u *identity.User, d *views.SettingsData) error {
	if s.Identity == nil {
		return nil
	}
	ctx := r.Context()
	list, err := s.Identity.Sessions(ctx, u.ID, sessionToken(r))
	if err != nil {
		return err
	}
	for _, si := range list {
		d.Sessions = append(d.Sessions, views.SessionRow{ID: si.ID.String(), Device: si.Device, Method: string(si.Method), LastSeen: views.Since(ctx, si.LastSeen), Current: si.Current})
	}
	if d.PasskeysOn = s.Identity.PasskeysEnabled(); d.PasskeysOn {
		keys, err := s.Identity.Passkeys(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, k := range keys {
			p := views.PasskeyRow{ID: base64.RawURLEncoding.EncodeToString(k.ID), Name: k.Name}
			if !k.LastUsed.IsZero() {
				p.LastUsed = views.Since(ctx, k.LastUsed)
			}
			d.Passkeys = append(d.Passkeys, p)
		}
	}
	rec, err := s.Identity.Recovery(ctx, u.ID)
	if err != nil || rec == nil {
		return err
	}
	d.Recovery = T(ctx, "account.recovery.pending", "requested", views.DateTime(ctx, rec.RequestedAt), "ready", views.DateTime(ctx, rec.ReadyAt),
		"until", views.DateTime(ctx, rec.ExpiresAt))
	return nil
}

// settingsInvalid shows the topic again with the typed values and what is wrong about them.
func (s *Server) settingsInvalid(w http.ResponseWriter, r *http.Request, u *identity.User, topic string, errs map[string]string) {
	s.renderSettings(w, r, u, http.StatusUnprocessableEntity, topic, func(d *views.SettingsData) {
		for k := range r.PostForm {
			d.Form.Values[k], d.Form.Checks[k] = r.PostForm.Get(k), r.PostForm.Get(k) == "on"
		}
		d.Form.Errors, d.Notice, d.Failed = errs, T(r.Context(), "me.invalid"), true
	})
}

// settingsNotice shows the topic with a message of the action just done, e.g. a fresh code. It is never put into the
// address, and with it into the history or the logs.
func (s *Server) settingsNotice(w http.ResponseWriter, r *http.Request, u *identity.User, topic, notice string) {
	s.renderSettings(w, r, u, http.StatusOK, topic, func(d *views.SettingsData) { d.Notice = notice })
}

func (s *Server) settingsSaved(w http.ResponseWriter, r *http.Request, topic string) {
	s.flash(w, "flash.saved")
	http.Redirect(w, r, "/settings/"+topic, http.StatusSeeOther)
}

// applySave stores how the agent applies.
func (s *Server) applySave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	st, err := s.settings(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if st.Mandate != nil && r.PostFormValue("mandate") != "on" {
		// The user takes the permission back: the agent stops, whatever else the form says.
		st.Mandate, st.Accounts, st.Level = nil, false, application.LevelSuggest
		if err := s.saveApply(ctx, u, st); err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.flash(w, "flash.run.withdrawn")
		http.Redirect(w, r, "/settings/apply", http.StatusSeeOther)
		return
	}
	st, errs := s.readApply(r, st)
	if len(errs) > 0 {
		s.settingsInvalid(w, r, u, "apply", fieldErrors(ctx, errs))
		return
	}
	// A score set in between stays as long as its word does.
	switch strong := posted(r)("fit") == "strong"; {
	case strong && st.MinScore < strongFit:
		st.MinScore = strongFit
	case !strong && (st.MinScore < goodFit || st.MinScore >= strongFit):
		st.MinScore = goodFit
	}
	if s.legal(r.Context()).Model { // without a model the page does not ask
		st.Assist = readConsent(r, "assist", st.Assist)
	}
	err = s.saveApply(ctx, u, st)
	if err == nil && s.Papers != nil {
		err = s.Papers.SetOptions(ctx, u.ID, documents.Options{TailorCV: r.PostFormValue("tailor_cv") == "on", Letters: r.PostFormValue("letters") == "on"})
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsSaved(w, r, "apply")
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
			"mail_summary": np.EmailDailySummary, "mail_weekly": np.EmailWeekly, "mail_news": np.EmailNews, "push": np.WebPushEnabled, "push_new_jobs": np.NewJobs, "push_summary": np.DailySummaryEnabled,
			"quiet": np.QuietHoursEnabled, "ntfy": np.NtfyEnabled},
	}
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
	np.EmailNewJobs, np.EmailDailySummary, np.EmailWeekly, np.EmailNews = on("mail_new_jobs"), on("mail_summary"), on("mail_weekly"), on("mail_news")
	np.EmailEnabled = np.AnyEmailEvent()
	if s.VAPIDPublicKey != "" {
		np.WebPushEnabled = on("push")
	}
	np.NewJobs, np.DailySummaryEnabled = on("push_new_jobs"), on("push_summary")
	np.DailySummaryTime = cmp.Or(v("summary_time"), np.DailySummaryTime)
	np.QuietHoursEnabled = on("quiet")
	np.QuietHoursStart, np.QuietHoursEnd = cmp.Or(v("quiet_start"), np.QuietHoursStart), cmp.Or(v("quiet_end"), np.QuietHoursEnd)
	s.savePreferences(w, r, u, np, "notify")
}

// ntfySave stores where messages go beside mails and devices.
func (s *Server) ntfySave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || !s.features(r.Context()).Ntfy {
		s.notFound(w, r, u)
		return
	}
	np, err := s.notifyPreferences(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	v := posted(r)
	np.NtfyEnabled, np.NtfyTopic = v("ntfy") == "on", v("ntfy_topic")
	np.NtfyURL, np.NtfyToken = cmp.Or(v("ntfy_url"), np.NtfyURL), cmp.Or(v("ntfy_token"), np.NtfyToken)
	s.savePreferences(w, r, u, np, "advanced")
}

func (s *Server) savePreferences(w http.ResponseWriter, r *http.Request, u *identity.User, np notify.Preferences, topic string) {
	if bad := np.Invalid(); len(bad) > 0 {
		errs := map[string]string{}
		names := map[string]string{"daily_summary_time": "summary_time", "quiet_hours_start": "quiet_start", "quiet_hours_end": "quiet_end"}
		for _, b := range bad {
			errs[cmp.Or(names[b], b)] = T(r.Context(), "profile.error.invalid")
		}
		s.settingsInvalid(w, r, u, topic, errs)
		return
	}
	if s.Notify != nil {
		if err := s.Notify.SavePreferences(r.Context(), np); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.settingsSaved(w, r, topic)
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
	http.Redirect(w, r, "/settings/notify", http.StatusSeeOther)
}

// searchDelete ends the alerts of a saved search. Searches can no longer be saved: the agent looks for one set of
// wishes.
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
	s.settingsSaved(w, r, "notify")
}

// connectionSettings fills the other ways of sending the operator allows.
func (s *Server) connectionSettings(ctx context.Context, u *identity.User, d *views.SettingsData) error {
	st, err := s.settings(ctx, u)
	if err != nil {
		return err
	}
	f := d.Form
	f.Values["runner_choice"] = string(cmp.Or(st.RunnerChoice, application.RunnerServer))
	f.Checks["easy_apply_enabled"], f.Checks["easy_apply_terms_accepted"] = st.EasyApplyEnabled, st.EasyApplyTermsAcceptedAt != nil
	// A way of sending the operator switched off keeps the user's applications waiting; say so and offer the server.
	if !slices.Contains(s.features(ctx).Runners(), f.Values["runner_choice"]) {
		d.RunnerOff, f.Values["runner_choice"] = true, string(application.RunnerServer)
	}
	if s.Portals == nil || !s.features(ctx).EasyApply {
		return nil
	}
	accounts, err := s.Portals.ListAccounts(ctx, u.ID)
	for _, a := range accounts {
		d.Portals = append(d.Portals, views.PortalRow{Key: a.Portal, Status: a.Status, Limit: a.DailyLimit})
	}
	return err
}

// mailboxSave connects the user's own mailbox, read only.
func (s *Server) mailboxSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Tracking == nil || !s.features(r.Context()).Mailbox {
		s.notFound(w, r, u)
		return
	}
	v := posted(r)
	port, err := strconv.ParseUint(cmp.Or(v("mailbox_port"), "993"), 10, 16)
	if err != nil || port == 0 {
		s.settingsInvalid(w, r, u, "advanced", map[string]string{"mailbox_port": T(r.Context(), "profile.error.invalid")})
		return
	}
	errs := map[string]string{}
	for _, name := range []string{"mailbox_host", "mailbox_username"} {
		if v(name) == "" {
			errs[name] = T(r.Context(), "profile.error.required")
		}
	}
	if len(errs) > 0 {
		s.settingsInvalid(w, r, u, "advanced", errs)
		return
	}
	if err := s.Tracking.SaveMailbox(r.Context(), u.ID, v("mailbox_host"), int(port), true, v("mailbox_username"), r.PostFormValue("mailbox_password"), v("mailbox_enabled") == "on"); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsSaved(w, r, "advanced")
}

func (s *Server) connectionsSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		s.notFound(w, r, u)
		return
	}
	ctx, v := r.Context(), posted(r)
	if portal := v("disconnect_portal"); portal != "" {
		if s.Portals != nil && portals.ValidatePortal(portal) == nil {
			if err := s.Portals.Disconnect(ctx, u.ID, portal); err != nil {
				s.failed(w, r, u, err)
				return
			}
		}
		s.settingsSaved(w, r, "advanced")
		return
	}
	st, err := s.settings(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	errs := map[string]string{}
	if c := application.RunnerChoice(v("runner_choice")); c != "" {
		st.RunnerChoice = c
		if !slices.Contains(s.features(r.Context()).Runners(), string(c)) {
			errs["runner_choice"] = T(ctx, "profile.error.invalid")
		}
	}
	if s.features(r.Context()).EasyApply {
		st.EasyApplyEnabled = v("easy_apply_enabled") == "on"
		if v("easy_apply_terms_accepted") == "on" && st.EasyApplyTermsAcceptedAt == nil {
			now := time.Now()
			st.EasyApplyTermsAcceptedAt = &now
		}
		if st.EasyApplyEnabled && st.EasyApplyTermsAcceptedAt == nil {
			errs["easy_apply_terms_accepted"] = T(ctx, "profile.error.terms_required")
		}
	}
	if len(errs) > 0 {
		s.settingsInvalid(w, r, u, "advanced", errs)
		return
	}
	if s.Apps != nil {
		err = s.Apps.SaveSettings(ctx, u.ID, st)
	}
	if err == nil && s.Portals != nil {
		for _, portal := range []string{portals.PortalLinkedIn, portals.PortalIndeed} {
			if n, bad := strconv.Atoi(v("portal_limit_" + portal)); bad == nil && n >= portals.MinDailyLimit && n <= portals.MaxDailyLimit && err == nil {
				err = s.Portals.SetDailyLimit(ctx, u.ID, portal, n)
			}
		}
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsSaved(w, r, "advanced")
}

// sitePassword shows the password of an account the agent opened at an employer.
func (s *Server) sitePassword(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.SiteAccounts == nil {
		s.notFound(w, r, u)
		return
	}
	list, err := s.SiteAccounts.List(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	host := posted(r)("host")
	s.renderSettings(w, r, u, http.StatusOK, "mail", func(d *views.SettingsData) {
		for i := range d.Accounts {
			if j := slices.IndexFunc(list, func(a portals.SiteAccount) bool { return a.Host == host }); j >= 0 && d.Accounts[i].Host == host {
				d.Accounts[i].Password = list[j].Password
			}
		}
	})
}

// accountForget deletes what is known of an account; the account itself stays at the employer.
func (s *Server) accountForget(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.SiteAccounts == nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.SiteAccounts.Forget(r.Context(), u.ID, posted(r)("host")); err != nil && !errors.Is(err, portals.ErrNoSiteAccount) {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, "flash.accounts.forgotten")
	http.Redirect(w, r, "/settings/mail", http.StatusSeeOther)
}

// accountsAllow is the user's yes to accounts at employers, where an application waits for it. It is a part of acting
// for them, so without that permission the settings ask for both.
func (s *Server) accountsAllow(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	st, err := s.settings(r.Context(), u)
	if err == nil && st.Mandate == nil {
		http.Redirect(w, r, "/settings/apply", http.StatusSeeOther)
		return
	}
	if err == nil {
		st.Accounts = true
		err = s.Apps.SaveSettings(r.Context(), u.ID, st)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, "flash.accounts.allowed")
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}

func (s *Server) assistPair(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Assist == nil || !s.features(r.Context()).Extension {
		s.notFound(w, r, u)
		return
	}
	code, err := s.Assist.GeneratePairingCode(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsNotice(w, r, u, "advanced", T(r.Context(), "settings.extension_code", "code", code))
}

func (s *Server) runnerToken(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Apps == nil || !s.features(r.Context()).HomeRunner {
		s.notFound(w, r, u)
		return
	}
	tok, err := s.Apps.GenerateHomeRunnerToken(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsNotice(w, r, u, "advanced", T(r.Context(), "settings.computer_key", "key", tok, "env", "GETAFJOB_GATEWAY_TOKEN"))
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
