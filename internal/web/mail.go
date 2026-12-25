package web

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The exchange with the companies: the thread of an application, answers, appointments, and the mails that need a word
// of the user before they change anything.

// maxMail is the longest answer in bytes the pages take; the mail module has its own limit in characters.
const maxMail = 20000

// appMail adds the exchange with the company, what a mail leaves open and the offer to ask a silent company.
func (s *Server) appMail(ctx context.Context, u *identity.User, id uuid.UUID, st application.State, d *views.AppDetail) error {
	if s.Mail == nil || !st.Sent() {
		return nil
	}
	thread, err := s.Mail.Thread(ctx, u.ID, id)
	if err != nil {
		return err
	}
	for _, m := range thread {
		row := views.MailRow{ID: m.ID.String(), Out: m.Out, From: senderName(m.From), Subject: m.Subject, Text: m.Text, At: m.At, State: m.State, Unsure: m.Unsure && !m.Out, Files: m.Files,
			Waits: m.Out && m.Delivery == tracking.DeliveryPending}
		if m.Deadline != nil && m.Deadline.After(time.Now().Add(-24*time.Hour)) {
			row.Deadline = *m.Deadline
		}
		if m.Agreed == nil {
			for _, at := range m.Slots {
				if at.After(time.Now()) {
					row.Slots = append(row.Slots, views.MailSlot{Value: at.UTC().Format(time.RFC3339), Label: slotWords(ctx, at)})
				}
			}
		}
		if row.Unsure {
			d.Ask = &views.MailAsk{ID: row.ID, From: row.From, Subject: m.Subject, Kind: string(m.Kind), Unsure: true, App: views.AppRef{ID: d.ID, Company: d.Company}}
		}
		if row.State != "" && row.State == d.State {
			d.ByMail = row.ID
		}
		d.CanReply = d.CanReply || !m.Out && m.CanAnswer
		d.Thread = append(d.Thread, row)
	}
	if d.CanReply && st != application.Rejected && st != application.Withdrawn {
		i := slices.IndexFunc(thread, func(m tracking.Message) bool { return !m.Out && m.CanAnswer })
		if d.WithdrawText, err = s.Mail.Draft(ctx, u.ID, thread[i].ID, tracking.DraftWithdraw, nil); err != nil {
			return err
		}
	}
	if st != application.Submitted && st != application.Confirmed {
		return nil
	}
	list, err := s.Mail.FollowUps(ctx, u.ID)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(list, func(f tracking.FollowUp) bool { return f.Application == id }); i >= 0 {
		d.FollowUp = list[i].Text
	}
	return nil
}

// senderName is the name of a sender, or the address without one.
func senderName(from string) string {
	if a, err := mail.ParseAddress(from); err == nil {
		if a.Name != "" {
			return a.Name
		}
		return a.Address
	}
	return from
}

// slotWords is an appointment on a button: Tuesday, Dec 29, 10:00.
func slotWords(ctx context.Context, at time.Time) string {
	return views.Weekday(ctx, at) + ", " + views.DateTime(ctx, at)
}

// openMails are the mails that wait for a word of the user, as questions.
func (s *Server) openMails(ctx context.Context, u *identity.User, apps []application.PipelineApplication) ([]views.MailAsk, error) {
	if s.Mail == nil {
		return nil, nil
	}
	list, err := s.Mail.Open(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	ref := func(id uuid.UUID) (views.AppRef, bool) {
		i := slices.IndexFunc(apps, func(a application.PipelineApplication) bool { return a.ID == id })
		if i < 0 {
			return views.AppRef{}, false
		}
		return views.AppRef{ID: id.String(), Title: apps[i].Title, Company: apps[i].Company}, true
	}
	var out []views.MailAsk
	for _, m := range list {
		q := views.MailAsk{ID: m.ID.String(), From: senderName(m.From), Subject: m.Subject, Text: views.Clip(strings.Join(strings.Fields(m.Text), " "), 200), Kind: string(m.Kind), Unsure: !m.Open()}
		if q.Unsure {
			if m.Application == nil {
				continue
			}
			if q.App, _ = ref(*m.Application); q.App.ID == "" {
				continue
			}
			out = append(out, q)
			continue
		}
		for _, id := range m.Candidates[:min(len(m.Candidates), 3)] {
			if a, ok := ref(id); ok {
				q.Likely = append(q.Likely, a)
			}
		}
		for _, a := range apps {
			if a.State.Sent() && !slices.Contains(m.Candidates, a.ID) {
				q.Others = append(q.Others, views.AppRef{ID: a.ID.String(), Title: a.Title, Company: a.Company})
			}
		}
		slices.SortFunc(q.Others, func(a, b views.AppRef) int {
			return strings.Compare(strings.ToLower(a.Company), strings.ToLower(b.Company))
		})
		out = append(out, q)
	}
	return out, nil
}

// silent is an application whose company has not answered for long; off are the things the user put off.
func (s *Server) silent(ctx context.Context, u *identity.User, apps []application.PipelineApplication, off []string) views.AppRef {
	if s.Mail == nil {
		return views.AppRef{}
	}
	id, ok, err := s.Mail.Silent(ctx, u.ID, func(id uuid.UUID) bool { return slices.Contains(off, "silent-"+id.String()[:8]) })
	if err != nil {
		s.Logger.WarnContext(ctx, "silent companies", "err", err)
	}
	i := slices.IndexFunc(apps, func(a application.PipelineApplication) bool { return ok && a.ID == id })
	if i < 0 {
		return views.AppRef{}
	}
	return views.AppRef{ID: id.String(), Title: apps[i].Title, Company: apps[i].Company}
}

// mailDo runs one step of the user on a mail and returns to the page it came from.
func (s *Server) mailDo(do func(r *http.Request, u *identity.User, id uuid.UUID) error, done string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, err := uuid.Parse(r.PathValue("mail"))
		if u == nil || s.Mail == nil || err != nil {
			s.notFound(w, r, u)
			return
		}
		key := done
		if err := do(r, u, id); err != nil {
			if key = mailProblem(err); key == "" {
				s.failed(w, r, u, err)
				return
			}
		}
		s.flash(w, key)
		http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
	}
}

// mailProblem names what kept a mail from going out or changing something; "" for an unexpected error.
func mailProblem(err error) string {
	switch {
	case errors.Is(err, tracking.ErrNoAnswer), errors.Is(err, tracking.ErrOff):
		return "flash.mail.no_answer_failed"
	case errors.Is(err, tracking.ErrTooMany):
		return "flash.mail.too_many_failed"
	case errors.Is(err, tracking.ErrNotFound), errors.Is(err, tracking.ErrInvalid), errors.Is(err, tracking.ErrUndone):
		return "flash.apps.moved_on_failed"
	}
	return ""
}

func (s *Server) mailKind(r *http.Request, u *identity.User, id uuid.UUID) error {
	return s.Mail.SetKind(r.Context(), u.ID, id, tracking.Category(r.PostFormValue("kind")))
}

func (s *Server) mailUndo(r *http.Request, u *identity.User, id uuid.UUID) error {
	return s.Mail.Undo(r.Context(), u.ID, id)
}

// mailAssign says which application a mail belongs to; without one, to none.
func (s *Server) mailAssign(r *http.Request, u *identity.User, id uuid.UUID) error {
	app := uuid.Nil
	if v := r.PostFormValue("app"); v != "" {
		var err error
		if app, err = uuid.Parse(v); err != nil {
			return tracking.ErrInvalid
		}
	}
	return s.Mail.Assign(r.Context(), u.ID, id, app)
}

// theirs is the last mail of the company that ok accepts.
func (s *Server) theirs(ctx context.Context, u *identity.User, app uuid.UUID, ok func(m tracking.Message) bool) (tracking.Message, error) {
	if s.Mail == nil {
		return tracking.Message{}, tracking.ErrOff
	}
	if _, err := s.Apps.Get(ctx, u.ID, app); err != nil {
		return tracking.Message{}, err
	}
	thread, err := s.Mail.Thread(ctx, u.ID, app)
	if err != nil {
		return tracking.Message{}, err
	}
	for _, m := range slices.Backward(thread) {
		if !m.Out && ok(m) {
			return m, nil
		}
	}
	return tracking.Message{}, tracking.ErrInvalid
}

// appSlot takes one of the appointments the company offered: it answers the mail and keeps the date.
func (s *Server) appSlot(r *http.Request, u *identity.User, id uuid.UUID) error {
	ctx := r.Context()
	at, err := time.Parse(time.RFC3339, r.PostFormValue("slot"))
	if err != nil {
		return tracking.ErrInvalid
	}
	m, err := s.theirs(ctx, u, id, func(m tracking.Message) bool { // only what the company offered
		return slices.ContainsFunc(m.Slots, func(x time.Time) bool { return x.Equal(at) })
	})
	if err != nil {
		return err
	}
	text, err := s.Mail.Draft(ctx, u.ID, m.ID, tracking.DraftAccept, []time.Time{at})
	if err != nil {
		return err
	}
	return s.Mail.Accept(ctx, u.ID, m.ID, at, text)
}

// appInterview keeps the date of an interview, with the mail that invites when there is one.
func (s *Server) appInterview(r *http.Request, u *identity.User, id uuid.UUID) error {
	ctx := r.Context()
	at, err := localTime(ctx, r.PostFormValue("interview"))
	if err != nil {
		return application.ErrTransition
	}
	if m, err := s.theirs(ctx, u, id, func(m tracking.Message) bool { return m.Kind == tracking.CategoryInvitation }); err == nil && at.After(time.Now()) {
		return s.Mail.Agree(ctx, u.ID, m.ID, at)
	}
	return s.setInterview(ctx, u, id, at)
}

// localTime reads a datetime-local field; it carries no zone, the user means the instance's local time.
func localTime(ctx context.Context, v string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02T15:04", strings.TrimSpace(v), views.Zone(ctx))
}

// appCounter puts other times into the answer; the user reads it before it goes out.
func (s *Server) appCounter(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	var times []time.Time
	for _, v := range r.PostForm["time"] {
		if at, err := localTime(ctx, v); err == nil && at.After(time.Now()) && len(times) < 5 {
			times = append(times, at)
		}
	}
	d, err := s.appDetail(ctx, u, id)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	m, err := s.theirs(ctx, u, id, func(m tracking.Message) bool { return m.CanAnswer })
	if err == nil && len(times) > 0 {
		d.Reply, err = s.Mail.Draft(ctx, u.ID, m.ID, tracking.DraftCounter, times)
	}
	if err != nil && mailProblem(err) == "" {
		s.failed(w, r, u, err)
		return
	}
	status := http.StatusOK
	if d.Reply == "" {
		d.CounterOpen, status = true, http.StatusUnprocessableEntity
	}
	w.Header().Set("HX-Replace-Url", "/applications/"+id.String())
	s.render(w, r, status, views.AppPage(d))
}

// mailText is what the user wrote to a company.
func mailText(r *http.Request) (string, error) {
	text := strings.TrimSpace(strings.ToValidUTF8(r.PostFormValue("text"), ""))
	if text == "" || len(text) > maxMail {
		return "", tracking.ErrInvalid
	}
	return text, nil
}

// appWrite sends the user's words to the company with send.
func (s *Server) appWrite(send func(m Mail) func(ctx context.Context, userID, appID uuid.UUID, text string) error) func(r *http.Request, u *identity.User, id uuid.UUID) error {
	return func(r *http.Request, u *identity.User, id uuid.UUID) error {
		text, err := mailText(r)
		if err != nil {
			return err
		}
		if s.Mail == nil {
			return tracking.ErrOff
		}
		if _, err := s.Apps.Get(r.Context(), u.ID, id); err != nil {
			return err
		}
		return send(s.Mail)(r.Context(), u.ID, id, text)
	}
}

// calendar is the calendar entry of the mail that agreed on the interview, with the link to the meeting; nil without one.
func (s *Server) calendar(ctx context.Context, u *identity.User, app uuid.UUID) []byte {
	m, err := s.theirs(ctx, u, app, func(m tracking.Message) bool { return m.Agreed != nil })
	if err != nil {
		return nil
	}
	ics, err := s.Mail.Calendar(ctx, u.ID, m.ID)
	if err != nil {
		s.Logger.WarnContext(ctx, "calendar entry of a mail", "err", err)
		return nil
	}
	return ics
}

// addressSave keeps where the user's address is used and whether silent companies are asked without the user.
func (s *Server) addressSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Mail == nil {
		s.notFound(w, r, u)
		return
	}
	key := "flash.saved"
	if err := s.Mail.SetAddress(r.Context(), u.ID, r.PostFormValue("in_forms") == "on", r.PostFormValue("follow_up") == "on"); err != nil {
		if key = mailProblem(err); key == "" {
			s.failed(w, r, u, err)
			return
		}
	}
	s.flash(w, key)
	http.Redirect(w, r, "/settings#mail", http.StatusSeeOther)
}
