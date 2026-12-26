package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/support/articles"
	"github.com/1xxn/getafjob/internal/web/views"
)

// Help: common questions with their answers, for everybody, and the way to a person. Signed in, the same addresses open
// in a panel beside the page: js/help.js asks for them with the header X-Help and gets only the inner part.

const (
	helpHeader  = "X-Help"
	helpPart    = "panel"   // a view of the panel
	helpResults = "results" // only what a search found
)

// helpRoutes adds the help and the conversations with support.
func (s *Server) helpRoutes(mux *http.ServeMux) {
	mux.Handle("GET /help", s.page(s.helpHome))
	mux.Handle("GET /help/all", s.page(s.helpAll))
	mux.Handle("GET /help/{slug}", s.page(s.helpAnswer))
	if !s.Support.On() {
		return
	}
	mux.Handle("GET /help/write", s.page(s.helpWrite))
	mux.Handle("GET /help/messages", s.page(s.helpMine))
	mux.Handle("POST /help/messages", s.page(s.helpSend))
	mux.Handle("GET /help/messages/{id}", s.page(s.helpChat))
	mux.Handle("POST /help/messages/{id}/read", s.page(s.chatDo(s.Support.Seen)))
	mux.Handle("POST /help/messages/{id}/typing", s.page(s.chatDo(s.Support.Typing)))
	mux.Handle("POST /help/messages/{id}/solve", s.page(s.helpSolve))
	mux.Handle("POST /help/messages/{id}/look", s.page(s.helpLook))
	mux.Handle("GET /help/files/{file}", s.page(s.helpFile))
	if s.Support.ForVisitors() {
		s.asks = httpx.NewLimiter(askEvery, 4)
		mux.Handle("POST /help/ask", s.page(s.helpAsk))
	}
	mux.Handle("GET /help/m/{link}", s.page(s.visitorChat))
	mux.Handle("POST /help/m/{link}", s.limited(s.page(s.visitorReply)))
	mux.Handle("POST /help/m/{link}/confirm", s.page(s.visitorConfirm))
	mux.Handle("GET /help/m/{link}/events", s.page(s.visitorEvents))
	mux.Handle("POST /help/m/{link}/read", s.page(s.visitorDo(s.Support.Seen)))
	mux.Handle("POST /help/m/{link}/typing", s.page(s.visitorDo(s.Support.Typing)))
	mux.Handle("POST /help/m/{link}/solve", s.page(s.visitorSolve))
	mux.Handle("GET /help/m/{link}/files/{file}", s.page(s.visitorFile))
}

func (s *Server) helpHas() articles.Has {
	return articles.Has{Billing: s.Features.Billing || s.Public.Legal.Billing, Inbox: s.Public.Legal.Inbox}
}

// inPanel reports a request of js/help.js, which puts the answer into the page that is open.
func inPanel(r *http.Request) bool { return r.Header.Get(helpHeader) != "" }

// common are the questions people ask first, by where they are.
var common = []struct {
	path  string
	slugs []string
}{
	{"/applications", []string{"why-stopped", "did-it-arrive", "captcha", "company-replies", "wrong-answer"}},
	{"/me", []string{"where-answers-come-from", "change-cv", "questions-again", "tailored-cv", "who-sees-my-data"}},
	{"/settings", []string{"review-before-sending", "notifications", "passkey", "download-data", "delete-account"}},
	{"/plan", []string{"what-counts", "change-plan", "cancel-plan", "invoices", "money-back"}},
	{"/jobs", []string{"which-jobs", "own-link", "where-jobs-come-from", "exclude-company", "apply-twice"}},
	{"/", []string{"nothing-goes-out", "review-before-sending", "why-stopped", "which-jobs", "where-answers-come-from"}},
}

// commonFor picks the questions for the page somebody is on.
func (s *Server) commonFor(l i18n.Locale, page string) (out []articles.Article) {
	i := slices.IndexFunc(common, func(c struct {
		path  string
		slugs []string
	}) bool {
		return strings.HasPrefix(page, c.path)
	})
	if i < 0 {
		i = len(common) - 1
	}
	for _, slug := range common[i].slugs {
		if a, ok := articles.Get(l, s.helpHas(), slug); ok {
			out = append(out, a)
		}
	}
	return out
}

func (s *Server) helpHome(w http.ResponseWriter, r *http.Request, u *identity.User) {
	r = inLanguage(w, r, u)
	ctx := r.Context()
	d := views.HelpData{Query: views.Clip(strings.TrimSpace(r.URL.Query().Get("q")), 200)}
	switch {
	case d.Query != "":
		d.Articles = articles.Search(views.Locale(ctx), s.helpHas(), d.Query)
	case u != nil:
		d.Articles = s.commonFor(views.Locale(ctx), r.Header.Get(helpHeader+"-Page"))
	default:
		d.Articles = articles.List(views.Locale(ctx), s.helpHas())
	}
	if r.Header.Get(helpHeader) == helpResults {
		if u == nil {
			s.render(w, r, http.StatusOK, views.PublicResults(d))
		} else {
			s.render(w, r, http.StatusOK, views.HelpResults(d))
		}
		return
	}
	if u == nil {
		w.Header().Add("Vary", "Accept-Language, Cookie")
		ask, ok := s.askData(r)
		d.CanWrite, d.Ask = ok, ask
		s.render(w, r, http.StatusOK, views.PublicHelp(s.publicData(r, nil), d))
		return
	}
	d.Name, d.CanWrite = u.DisplayName, s.Support.On()
	if d.CanWrite {
		var err error
		if d.Mine, err = s.Support.Mine(ctx, u.ID); err == nil {
			d.Promise, err = s.Support.Promise(ctx)
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	if inPanel(r) {
		s.render(w, r, http.StatusOK, views.HelpHome(d))
		return
	}
	s.render(w, r, http.StatusOK, views.HelpPage(d))
}

// helpAll lists every question by topic; for visitors that is the first page.
func (s *Server) helpAll(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/help", http.StatusSeeOther)
		return
	}
	d := views.HelpData{Name: u.DisplayName, Articles: articles.List(views.Locale(r.Context()), s.helpHas())}
	if inPanel(r) {
		s.render(w, r, http.StatusOK, views.AllHelp(d))
		return
	}
	s.render(w, r, http.StatusOK, views.AllHelpPage(d))
}

func (s *Server) helpAnswer(w http.ResponseWriter, r *http.Request, u *identity.User) {
	r = inLanguage(w, r, u)
	l := views.Locale(r.Context())
	a, ok := articles.Get(l, s.helpHas(), r.PathValue("slug"))
	if !ok {
		s.notFound(w, r, u)
		return
	}
	var more []articles.Article
	for _, x := range articles.List(l, s.helpHas()) {
		if x.Topic == a.Topic && x.Slug != a.Slug && len(more) < 4 {
			more = append(more, x)
		}
	}
	switch {
	case u == nil:
		w.Header().Add("Vary", "Accept-Language, Cookie")
		var form *views.AskData
		if ask, ok := s.askData(r); ok {
			form = &ask
		}
		s.render(w, r, http.StatusOK, views.PublicAnswer(s.publicData(r, nil), a, more, form))
	case inPanel(r):
		s.render(w, r, http.StatusOK, views.HelpAnswer(a, more))
	default:
		s.render(w, r, http.StatusOK, views.HelpAnswerPage(u.DisplayName, a, more))
	}
}

// topics leaves out what the instance does not have.
func (s *Server) topics() []support.Topic {
	return slices.DeleteFunc(slices.Clone(support.Topics), func(t support.Topic) bool { return t == support.TopicBilling && !s.helpHas().Billing })
}

// helpWrite shows the form to write to support, about an application when the address names one.
func (s *Server) helpWrite(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/help#write", http.StatusSeeOther)
		return
	}
	q := r.URL.Query()
	s.writeForm(w, r, u, http.StatusOK, views.AskData{Text: views.Clip(q.Get("q"), 200), Topic: q.Get("topic")}, q.Get("app"))
}

func (s *Server) writeForm(w http.ResponseWriter, r *http.Request, u *identity.User, status int, d views.AskData, app string) {
	ctx := r.Context()
	d.Topics = s.topics()
	if id, err := uuid.Parse(app); err == nil {
		ref, err := s.appRef(r, u, id)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.App = ref
	}
	if d.Topic == "" { // the last one catches what the others do not
		d.Topic = string(support.TopicAgent)
	}
	var err error
	if d.Promise, err = s.Support.Promise(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if inPanel(r) {
		s.render(w, r, status, views.WriteForm(d))
		return
	}
	s.render(w, r, status, views.WritePage(u.DisplayName, d))
}

// appRef names one of the user's applications; nil when there is none.
func (s *Server) appRef(r *http.Request, u *identity.User, id uuid.UUID) (*views.AppRef, error) {
	if s.Apps == nil || id == uuid.Nil {
		return nil, nil
	}
	list, err := s.Apps.Briefs(r.Context(), u.ID, []uuid.UUID{id})
	if errors.Is(err, application.ErrNotFound) || err == nil && len(list) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &views.AppRef{ID: id.String(), Title: list[0].Title, Company: list[0].Company}, nil
}
