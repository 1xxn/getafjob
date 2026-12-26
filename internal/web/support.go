package web

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The conversations with support, seen by the customer: a user, or a visitor with the link from their mail.

// askEvery is how often one network may send the form for visitors; the support module has the limits for a day.
const askEvery = 2 * time.Minute

// chatProblem names what is wrong with a message; "" for an unexpected error.
func chatProblem(err error) string {
	switch {
	case errors.Is(err, support.ErrEmpty):
		return "help.error.empty"
	case errors.Is(err, support.ErrTooLong):
		return "help.error.long"
	case errors.Is(err, support.ErrTooMany):
		return "help.error.many"
	case errors.Is(err, support.ErrFile):
		return "help.error.file"
	case errors.Is(err, support.ErrAddress):
		return "signup.error.email"
	}
	return ""
}

// helpMine lists all conversations of the user.
func (s *Server) helpMine(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	d := views.HelpData{Name: u.DisplayName, All: true, CanWrite: true}
	var err error
	if d.Mine, err = s.Support.Mine(r.Context(), u.ID); err == nil {
		d.Promise, err = s.Support.Promise(r.Context())
	}
	switch {
	case err != nil:
		s.failed(w, r, u, err)
	case inPanel(r):
		s.render(w, r, http.StatusOK, views.HelpHome(d))
	default:
		s.render(w, r, http.StatusOK, views.HelpPage(d))
	}
}

// attached reads the files of a form.
func attached(r *http.Request) ([]support.File, error) {
	if err := r.ParseMultipartForm(support.MaxFile); err != nil { //nolint:gosec // httpx.Protect bounds the body
		if errors.Is(err, http.ErrNotMultipart) {
			return nil, nil
		}
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return nil, support.ErrFile
		}
		return nil, err
	}
	var out []support.File
	for _, h := range r.MultipartForm.File["file"] {
		if h.Size == 0 {
			continue
		}
		if h.Size > support.MaxFile || len(out) == support.MaxFiles {
			return nil, support.ErrFile
		}
		f, err := h.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(f)
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		out = append(out, support.File{Name: h.Filename, Data: data})
	}
	return out, nil
}

// helpSend starts a conversation, or adds to the one the form names.
func (s *Server) helpSend(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	files, ferr := attached(r)
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	text := r.PostFormValue("text")
	if to, err := uuid.Parse(r.PostFormValue("to")); err == nil {
		if err = ferr; err == nil {
			err = s.Support.Reply(ctx, support.Who{User: u.ID}, to, text, files)
		}
		s.sent(w, r, u, to, text, err)
		return
	}
	app, _ := uuid.Parse(r.PostFormValue("app"))
	req := support.NewRequest{User: u.ID, Locale: u.Locale, Topic: support.Topic(r.PostFormValue("topic")), Application: app, Text: text, Files: files,
		Look: r.PostFormValue("look") == "on"}
	c, err := support.Conversation{}, ferr
	if err == nil {
		c, err = s.Support.Open(ctx, req)
	}
	if key := chatProblem(err); key != "" {
		s.writeForm(w, r, u, http.StatusUnprocessableEntity, views.AskData{Text: text, Topic: string(req.Topic), Look: req.Look, Problem: views.T(ctx, key)}, app.String())
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/help/messages/"+c.ID.String(), http.StatusSeeOther)
}

func (s *Server) sent(w http.ResponseWriter, r *http.Request, u *identity.User, id uuid.UUID, text string, err error) {
	switch key := chatProblem(err); {
	case key != "":
		s.showChat(w, r, u, id, http.StatusUnprocessableEntity, text, views.T(r.Context(), key))
	case errors.Is(err, support.ErrNotFound):
		s.notFound(w, r, u)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		http.Redirect(w, r, "/help/messages/"+id.String(), http.StatusSeeOther) //nolint:gosec // a path on this site with an ID that was read
	}
}

func (s *Server) helpChat(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if u == nil { // a link in a mail, opened on a device that is not signed in
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	s.showChat(w, r, u, id, http.StatusOK, "", "")
}

func (s *Server) showChat(w http.ResponseWriter, r *http.Request, u *identity.User, id uuid.UUID, status int, text, problem string) {
	ctx, self := r.Context(), "/help/messages/"+id.String()
	d, err := s.chatData(ctx, support.Who{User: u.ID}, id, !inPanel(r))
	if errors.Is(err, support.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err == nil {
		d.App, err = s.appRef(r, u, d.T.Application)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Name, d.Self, d.Send, d.Events, d.Files, d.Text, d.Problem = u.DisplayName, self, "/help/messages", "", "/help/files/", text, problem
	if inPanel(r) {
		s.render(w, r, status, views.Chat(d))
		return
	}
	s.render(w, r, status, views.ChatPage(d))
}

// chatData reads a thread. A whole page counts as read; the script says itself when somebody looks at the panel.
func (s *Server) chatData(ctx context.Context, who support.Who, id uuid.UUID, seen bool) (d views.ChatData, err error) {
	if d.T, err = s.Support.Read(ctx, who, id); err != nil {
		return d, err
	}
	if seen && d.T.State != support.Unconfirmed {
		if err = s.Support.Seen(ctx, who, id); err != nil {
			return d, err
		}
	}
	d.Promise, err = s.Support.Promise(ctx)
	return d, err
}

// done answers a small step of the script, or goes back to the page without it.
func (s *Server) done(w http.ResponseWriter, r *http.Request, u *identity.User, back string, err error) {
	switch {
	case errors.Is(err, support.ErrNotFound):
		s.notFound(w, r, u)
	case err != nil:
		s.failed(w, r, u, err)
	case inPanel(r):
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // every caller builds the path itself
	}
}

func (s *Server) chatDo(do func(ctx context.Context, w support.Who, id uuid.UUID) error) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, err := uuid.Parse(r.PathValue("id"))
		if u == nil || err != nil {
			s.notFound(w, r, u)
			return
		}
		s.done(w, r, u, "/help/messages/"+id.String(), do(r.Context(), support.Who{User: u.ID}, id))
	}
}

func helpful(r *http.Request) *bool {
	v := r.PostFormValue("helpful")
	if v == "" {
		return nil
	}
	return new(v == "1")
}

func (s *Server) helpSolve(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.chatDo(func(ctx context.Context, who support.Who, id uuid.UUID) error {
		return s.Support.Solve(ctx, who, id, helpful(r))
	})(w, r, u)
}

// helpLook lets support look at the application of a conversation, or takes that back.
func (s *Server) helpLook(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.chatDo(func(ctx context.Context, who support.Who, id uuid.UUID) error {
		t, err := s.Support.Read(ctx, who, id)
		if err != nil {
			return err
		}
		if r.PostFormValue("on") != "1" {
			return s.Support.EndLook(ctx, who.User, t.Application)
		}
		return s.Support.AllowLook(ctx, who.User, t.Application, time.Now().Add(support.LookTime))
	})(w, r, u)
}

func (s *Server) helpFile(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		s.notFound(w, r, u)
		return
	}
	s.sendFile(w, r, u, support.Who{User: u.ID})
}

// sendFile hands out a picture or a PDF. The kind was read from its first bytes, and nothing in it runs here.
func (s *Server) sendFile(w http.ResponseWriter, r *http.Request, u *identity.User, who support.Who) {
	id, err := uuid.Parse(r.PathValue("file"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	f, err := s.Support.File(r.Context(), who, id)
	s.fileOut(w, r, u, f, err)
}

func (s *Server) fileOut(w http.ResponseWriter, r *http.Request, u *identity.User, f support.File, err error) {
	if errors.Is(err, support.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	disposition := "inline"
	if !f.Picture() {
		disposition = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", f.Mime)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400, immutable")
	h.Set("Content-Length", itoa(len(f.Data)))
	_, _ = w.Write(f.Data)
}

// askData is the form for visitors; false when nobody can write without an account.
func (s *Server) askData(r *http.Request) (views.AskData, bool) {
	if !s.Support.ForVisitors() {
		return views.AskData{}, false
	}
	p, err := s.Support.Promise(r.Context())
	if err != nil {
		s.Logger.WarnContext(r.Context(), "no word about when support answers", "err", err)
	}
	return views.AskData{Promise: p}, true
}

// helpAsk takes a message of a visitor. Whoever fills the field nobody sees is told the same and forgotten.
func (s *Server) helpAsk(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil {
		http.Redirect(w, r, "/help/write", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	email, text := strings.TrimSpace(r.PostFormValue("email")), r.PostFormValue("text")
	err := support.ErrTooMany
	switch {
	case r.PostFormValue("website") != "":
		err = nil
	case s.asks.Allow(httpx.ClientIP(r), time.Now()):
		_, err = s.Support.Open(ctx, support.NewRequest{Visitor: support.Visitor{Email: email}, Locale: views.Locale(ctx), Topic: support.TopicOther, Text: text, Client: network(r)})
	}
	if key := chatProblem(err); key != "" {
		d := views.HelpData{CanWrite: true}
		d.Ask, _ = s.askData(r)
		d.Ask.Email, d.Ask.Text, d.Ask.Problem = email, text, views.T(ctx, key)
		p := s.publicData(r, nil)
		p.Path = "/help"
		d.Articles = s.commonFor(views.Locale(ctx), "/")
		s.render(w, r, http.StatusUnprocessableEntity, views.PublicHelp(p, d))
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.AskSent(s.publicData(r, nil), email))
}

// visitor reads the link of a visitor's conversation.
func (s *Server) visitor(w http.ResponseWriter, r *http.Request, u *identity.User) (who support.Who, self string, ok bool) {
	link := r.PathValue("link")
	who, err := s.Support.VisitorOf(r.Context(), link)
	if errors.Is(err, support.ErrNotFound) {
		s.notFound(w, r, u)
		return who, "", false
	}
	if err != nil {
		s.failed(w, r, u, err)
		return who, "", false
	}
	return who, "/help/m/" + link, true
}

func (s *Server) visitorChat(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.showVisitor(w, r, u, http.StatusOK, "", "")
}

func (s *Server) showVisitor(w http.ResponseWriter, r *http.Request, u *identity.User, status int, text, problem string) {
	who, self, ok := s.visitor(w, r, u)
	if !ok {
		return
	}
	d, err := s.chatData(r.Context(), who, who.Visitor, !inPanel(r))
	if errors.Is(err, support.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Self, d.Send, d.Events, d.Files, d.Text, d.Problem = self, self, self+"/events", self+"/files/", text, problem
	r = r.WithContext(views.WithLocale(r.Context(), d.T.Locale))
	if inPanel(r) {
		s.render(w, r, status, views.Chat(d))
		return
	}
	s.render(w, r, status, views.VisitorChat(s.publicData(r, u), d))
}

func (s *Server) visitorConfirm(w http.ResponseWriter, r *http.Request, u *identity.User) {
	who, self, ok := s.visitor(w, r, u)
	if !ok {
		return
	}
	_, err := s.Support.ConfirmVisitor(r.Context(), who)
	s.done(w, r, u, self, err)
}

func (s *Server) visitorReply(w http.ResponseWriter, r *http.Request, u *identity.User) {
	who, self, ok := s.visitor(w, r, u)
	if !ok {
		return
	}
	if _, err := attached(r); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	text := r.PostFormValue("text")
	err := s.Support.Reply(r.Context(), who, who.Visitor, text, nil)
	switch key := chatProblem(err); {
	case key != "":
		s.showVisitor(w, r, u, http.StatusUnprocessableEntity, text, views.T(r.Context(), key))
	case errors.Is(err, support.ErrNotFound):
		s.notFound(w, r, u)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		http.Redirect(w, r, self, http.StatusSeeOther) //nolint:gosec // a path on this site with a link that was checked
	}
}

func (s *Server) visitorDo(do func(ctx context.Context, w support.Who, id uuid.UUID) error) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if who, self, ok := s.visitor(w, r, u); ok {
			s.done(w, r, u, self, do(r.Context(), who, who.Visitor))
		}
	}
}

func (s *Server) visitorSolve(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.visitorDo(func(ctx context.Context, who support.Who, id uuid.UUID) error {
		return s.Support.Solve(ctx, who, id, helpful(r))
	})(w, r, u)
}

func (s *Server) visitorFile(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if who, _, ok := s.visitor(w, r, u); ok {
		s.sendFile(w, r, u, who)
	}
}

// visitorEvents is the stream of one conversation: a visitor has nothing else to hear of.
func (s *Server) visitorEvents(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if who, _, ok := s.visitor(w, r, u); ok {
		s.stream(w, r, who.Visitor, nil)
	}
}

// network is what counts as one sender: an IPv4 network of 256 addresses or an IPv6 one of a household.
func network(r *http.Request) string {
	ip, err := netip.ParseAddr(httpx.ClientIP(r))
	if err != nil {
		return httpx.ClientIP(r)
	}
	bits := 24
	if ip = ip.Unmap(); ip.Is6() {
		bits = 56
	}
	p, err := ip.Prefix(bits)
	if err != nil {
		return ip.String()
	}
	return p.String()
}
