package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) messageRoutes() []operatorRoute {
	const role = identity.RoleSupport
	list := []operatorRoute{
		{pattern: "GET /admin/messages", role: role, handle: s.consoleInbox},
		{pattern: "GET /admin/messages/announcements", handle: s.consoleAnnouncements},
		{pattern: "POST /admin/messages/announcements", code: operator.CodeAnnounced, own: true, fresh: true, handle: s.consoleAnnounce},
		{pattern: "POST /admin/messages/announcements/{id}/stop", code: operator.CodeStopped, own: true, handle: s.consoleAnnounceStop},
	}
	if !s.Support.On() {
		return list
	}
	return append(list,
		operatorRoute{pattern: "GET /admin/messages/{id}", role: role, handle: s.consoleThread},
		operatorRoute{pattern: "POST /admin/messages/send", role: role, code: "support.answer", own: true, handle: s.threadSend},
		operatorRoute{pattern: "POST /admin/messages/here", role: role, code: "support.here", own: true, handle: s.consoleHere},
		operatorRoute{pattern: "POST /admin/messages/{id}/read", role: role, code: "support.read", own: true, handle: s.threadDo(s.Support.Opened, "")},
		operatorRoute{pattern: "POST /admin/messages/{id}/typing", role: role, code: "support.typing", own: true, handle: s.threadDo(func(ctx context.Context, _, id uuid.UUID) error {
			return s.Support.AnswerTyping(ctx, id)
		}, "")},
		operatorRoute{pattern: "POST /admin/messages/{id}/note", role: role, code: "support.note", own: true, handle: s.threadNote},
		operatorRoute{pattern: "POST /admin/messages/{id}/assign", role: role, code: "support.assign", own: true, handle: s.threadAssign},
		operatorRoute{pattern: "POST /admin/messages/{id}/close", role: role, code: "support.close", own: true, handle: s.threadDo(s.Support.Close, "closed")},
		operatorRoute{pattern: "GET /admin/messages/files/{id}", role: role, handle: s.threadFile},
		operatorRoute{pattern: "GET /admin/messages/answers", role: role, handle: s.consoleSnippets},
		operatorRoute{pattern: "POST /admin/messages/answers", role: role, code: "support.snippet_saved", own: true, handle: s.snippetSave},
		operatorRoute{pattern: "POST /admin/messages/answers/{id}/delete", role: role, code: "support.snippet_deleted", own: true, handle: s.snippetDelete})
}

// inboxViews are the choices above the inbox and the states they show; the first one is the default.
var inboxViews = []views.InboxView{
	{Key: "", States: []support.State{support.New, support.WaitsForUs}},
	{Key: "mine", States: []support.State{support.New, support.WaitsForUs, support.WaitsForYou}},
	{Key: "them", States: []support.State{support.WaitsForYou}},
	{Key: "done", States: []support.State{support.Done}},
	{Key: "all"},
}

// consoleInbox shows what customers wrote: what waits for an answer first.
func (s *Server) consoleInbox(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	d := views.InboxData{Name: u.DisplayName, List: list(r, "state", "q", "topic"), Views: inboxViews}
	if !s.Support.On() {
		d.Off = true
		s.render(w, r, http.StatusOK, views.Inbox(d))
		return
	}
	f := support.Filter{Query: d.List.Get("q"), Topic: support.Topic(d.List.Get("topic"))}
	f.Page, _ = strconv.Atoi(r.URL.Query().Get("after"))
	for _, v := range inboxViews {
		if v.Key == d.List.Get("state") {
			f.States = v.States
		}
	}
	if d.List.Get("state") == "mine" {
		f.Assigned = u.ID
	}
	in, err := s.Support.Conversations(ctx, f)
	if err == nil {
		d.Report, err = s.Support.Report(ctx)
	}
	if err == nil {
		d.Here, err = s.Support.IsHere(ctx, u.ID)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Rows, d.Counts = in.List, in.Counts
	if in.More {
		d.List.Next = strconv.Itoa(f.Page + 1)
	}
	s.render(w, r, http.StatusOK, views.Inbox(d))
}

// consoleHere switches the live chat of an operator on or off.
func (s *Server) consoleHere(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if err := s.Support.Here(r.Context(), u.ID, r.PostFormValue("on") == "1"); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/admin/messages", http.StatusSeeOther)
}

func (s *Server) consoleThread(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	if !inPanel(r) { // a whole page counts as read; the script says itself when somebody looks
		if err := s.Support.Opened(r.Context(), u.ID, id); err != nil && !errors.Is(err, support.ErrNotFound) {
			s.failed(w, r, u, err)
			return
		}
	}
	s.threadPage(w, r, u, id, http.StatusOK, "", "")
}

// threadPage shows a conversation with the state of the customer beside it; text and problem are of an answer that
// was not taken.
func (s *Server) threadPage(w http.ResponseWriter, r *http.Request, u *identity.User, id uuid.UUID, status int, text, problem string) {
	ctx := r.Context()
	t, err := s.Support.Thread(ctx, id)
	if errors.Is(err, support.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.ThreadData{Name: u.DisplayName, T: t, Text: text, Problem: problem, Me: u.ID}
	if inPanel(r) {
		s.render(w, r, status, views.Thread(d))
		return
	}
	if d.Colleagues, err = s.Support.Colleagues(ctx); err == nil {
		d.Snippets, err = s.Support.Snippets(ctx)
	}
	if err == nil && t.User != uuid.Nil {
		var c operator.Customer
		if c, err = s.Operator.Customer(ctx, t.User); err == nil {
			d.Customer = &views.CustomerData{ID: t.User.String(), Customer: c, Now: time.Now()}
			d.Customer.Plans, err = s.planNames(ctx)
		} else if errors.Is(err, operator.ErrNotFound) {
			err = nil
		}
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("HX-Replace-Url", "/admin/messages/"+id.String())
	}
	s.render(w, r, status, views.ThreadPage(d))
}

// threadSend answers a customer. Files come with it, so it has an address of its own with a larger limit.
func (s *Server) threadSend(w http.ResponseWriter, r *http.Request, u *identity.User) {
	files, err := attached(r)
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	id, perr := uuid.Parse(r.PostFormValue("to"))
	if perr != nil {
		s.notFound(w, r, u)
		return
	}
	text := r.PostFormValue("text")
	if err == nil {
		err = s.Support.Answer(r.Context(), u.ID, id, text, files...)
	}
	switch key := chatError(err); {
	case key != "":
		s.threadPage(w, r, u, id, http.StatusUnprocessableEntity, text, views.T(r.Context(), key))
	case errors.Is(err, support.ErrNotFound):
		s.notFound(w, r, u)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		http.Redirect(w, r, "/admin/messages/"+id.String(), http.StatusSeeOther) //nolint:gosec // a path on this site with an ID that was read
	}
}

// threadDo carries out a step on a conversation and goes back to it, with a message when done names one.
func (s *Server) threadDo(do func(ctx context.Context, actor, id uuid.UUID) error, done string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := pathID(r)
		if !ok {
			s.notFound(w, r, u)
			return
		}
		err := do(r.Context(), u.ID, id)
		if err == nil && done != "" && !inPanel(r) {
			s.flash(w, "flash.console."+done)
		}
		s.done(w, r, u, "/admin/messages/"+id.String(), err)
	}
}

func (s *Server) threadNote(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.threadDo(func(ctx context.Context, actor, id uuid.UUID) error {
		err := s.Support.Note(ctx, actor, id, r.PostFormValue("text"))
		if chatError(err) != "" { // the field is required and bounded: only a form made by hand gets here
			return nil
		}
		return err
	}, "")(w, r, u)
}

func (s *Server) threadAssign(w http.ResponseWriter, r *http.Request, u *identity.User) {
	to, _ := uuid.Parse(r.PostFormValue("to")) // empty: nobody
	s.threadDo(func(ctx context.Context, actor, id uuid.UUID) error {
		return s.Support.Assign(ctx, actor, id, to)
	}, "assigned")(w, r, u)
}

func (s *Server) threadFile(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	f, err := s.Support.OperatorFile(r.Context(), id)
	s.fileOut(w, r, u, f, err)
}

func (s *Server) consoleSnippets(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.snippetPage(w, r, u, http.StatusOK, support.Snippet{}, "")
}

func (s *Server) snippetPage(w http.ResponseWriter, r *http.Request, u *identity.User, status int, typed support.Snippet, problem string) {
	list, err := s.Support.Snippets(r.Context())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, status, views.SnippetsPage(views.SnippetsData{Name: u.DisplayName, List: list, Typed: typed, Problem: problem}))
}

func (s *Server) snippetSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	x := support.Snippet{Title: r.PostFormValue("title"), EN: r.PostFormValue("en"), DE: r.PostFormValue("de")}
	x.ID, _ = uuid.Parse(r.PostFormValue("id")) // empty: a new one
	err := s.Support.SaveSnippet(r.Context(), u.ID, x)
	if key := chatError(err); key != "" {
		s.snippetPage(w, r, u, http.StatusUnprocessableEntity, x, views.T(r.Context(), key))
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flashed(w, r, "flash.console.saved", "/admin/messages/answers")
}

func (s *Server) snippetDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	if err := s.Support.DeleteSnippet(r.Context(), u.ID, id); err != nil && !errors.Is(err, support.ErrNotFound) {
		s.failed(w, r, u, err)
		return
	}
	s.flashed(w, r, "flash.console.snippet_deleted", "/admin/messages/answers")
}

func (s *Server) consoleAnnouncements(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.announcePage(w, r, u, http.StatusOK, views.Form{Values: map[string]string{"kind": operator.KindNews, "audience": operator.AudienceAll}, Checks: map[string]bool{"banner": true}})
}

func (s *Server) announcePage(w http.ResponseWriter, r *http.Request, u *identity.User, status int, f views.Form) {
	ctx := r.Context()
	list, err := s.Operator.Announcements(ctx)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.AnnouncementsData{Name: u.DisplayName, List: list, Form: f, Mail: s.Identity.MailEnabled(), Now: time.Now()}
	if d.Plans, err = s.planNames(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, status, views.AnnouncementsPage(d))
}

// consoleAnnounce tells everybody, or the customers of a plan, something: in the app, by mail or both.
func (s *Server) consoleAnnounce(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	f := views.Form{Values: map[string]string{}, Checks: map[string]bool{"banner": r.PostFormValue("banner") == "on", "mail": r.PostFormValue("mail") == "on"}, Errors: map[string]string{}}
	for _, n := range []string{"kind", "audience", "title.en", "title.de", "text.en", "text.de", "from", "until", "effective"} {
		f.Values[n] = strings.TrimSpace(r.PostFormValue(n))
	}
	zone := views.Zone(ctx)
	at := func(name string) time.Time { // the time a browser sends, in the zone the page shows
		t, _ := time.ParseInLocation("2006-01-02T15:04", f.Values[name], zone)
		return t
	}
	a := operator.Announcement{Kind: f.Values["kind"], Audience: f.Values["audience"], Banner: f.Checks["banner"], Mail: f.Checks["mail"], From: at("from"), Until: at("until"),
		Title: map[string]string{"en": f.Values["title.en"], "de": f.Values["title.de"]}, Text: map[string]string{"en": f.Values["text.en"], "de": f.Values["text.de"]}}
	if t, err := time.ParseInLocation(time.DateOnly, f.Values["effective"], zone); err == nil {
		a.Effective = t
	}
	err := s.Operator.Announce(ctx, u.ID, a)
	var bad *operator.InvalidError
	switch {
	case errors.As(err, &bad):
		f.Errors[bad.Field] = views.T(ctx, "admin.invalid."+bad.Reason)
		s.announcePage(w, r, u, http.StatusUnprocessableEntity, f)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		s.flashed(w, r, "flash.console.announced", "/admin/messages/announcements")
	}
}

func (s *Server) consoleAnnounceStop(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	if err := s.Operator.StopAnnouncement(r.Context(), u.ID, id); err != nil && !errors.Is(err, operator.ErrNotFound) {
		s.failed(w, r, u, err)
		return
	}
	s.flashed(w, r, "flash.console.announcement_stopped", "/admin/messages/announcements")
}
