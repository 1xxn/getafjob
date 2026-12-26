package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The CV and the letter for a job: what will go out and can still be changed, or exactly what went out.

// inBrowser reports an application whose documents are with the runner: a change would not reach it any more.
func inBrowser(st application.State) bool {
	return st == application.Running || st == application.Submitting || st == application.NeedsInput
}

// appPapers fills the CV and the letter the company has or gets.
func (s *Server) appPapers(ctx context.Context, u *identity.User, app application.App, d *views.AppDetail) {
	for _, f := range d.Fields {
		if kind, _ := splitSource(f.Source); kind == "document" && d.CVFile == "" && !holdsLetter(f) {
			d.CVFile = f.Value
		}
	}
	if s.Papers == nil || app.State == application.Skipped {
		return
	}
	cvAsked := d.CVFile != ""
	var err error
	if app.State.Sent() || inBrowser(app.State) || app.State == application.SubmitUnknown {
		err = s.sentPapers(ctx, u, app, d)
	} else {
		err = s.plannedPapers(ctx, u, app.JobID, d)
	}
	if err != nil {
		s.Logger.WarnContext(ctx, "documents of an application", "err", err)
	}
	d.LetterLocked = d.Letter != "" && inBrowser(app.State)
	// Many forms have no place for a letter, and then the company does not get one. A form that nobody has read, or that is
	// only filled in halfway, may still ask for it.
	whole := app.State.Sent() || len(d.Fields) > 0 && (app.State == application.Queued || d.Key == "review")
	switch asked := slices.ContainsFunc(d.Fields, holdsLetter); {
	case asked:
	case whole:
		d.LetterLeft = true
	default:
		d.LetterIfAsked = true
	}
	d.CVLeft = whole && len(d.Fields) > 0 && !cvAsked
}

// letterFile is the name of a letter that goes out as a file (documents.LetterPage, planner).
var letterFile = regexp.MustCompile(`(?i)cover[-_ ]?letter|anschreiben`)

// holdsLetter reports a field of the form that took the letter, as text or as a file.
func holdsLetter(f views.SentField) bool {
	kind, _ := splitSource(f.Source)
	return kind == "textblock" || kind == "document" && letterFile.MatchString(f.Value)
}

// sentPapers are the documents the runner was handed, word for word.
func (s *Server) sentPapers(ctx context.Context, u *identity.User, app application.App, d *views.AppDetail) error {
	sent, err := s.Papers.Sent(ctx, u.ID, app.ID)
	if errors.Is(err, documents.ErrNotFound) {
		return nil // before there were any, or sent by hand
	}
	if err != nil {
		return err
	}
	if sent.Letter != nil {
		d.Letter = sent.Letter.Body
	}
	if sent.CV != nil {
		d.OwnCV, d.CVNotes = true, cvChanges(ctx, sent.CV.Changes)
	} else if d.CVFile == "" {
		d.CVFile = sent.CVName
	}
	return nil
}

// plannedPapers are the documents an application would go out with now.
func (s *Server) plannedPapers(ctx context.Context, u *identity.User, jobID int64, d *views.AppDetail) error {
	o, err := s.Papers.Options(ctx, u.ID)
	if err != nil {
		return err
	}
	if o.TailorCV {
		cv, err := s.Papers.CV(ctx, u.ID, jobID)
		if err != nil {
			return err
		}
		d.OwnCV, d.CVNotes = cv.HTML != "", cvChanges(ctx, cv.Changes)
	}
	edits, err := s.Papers.Edits(ctx, u.ID)
	if err != nil {
		return err
	}
	if _, d.LetterEdited = edits[jobID]; !o.Letters && !d.LetterEdited {
		return nil
	}
	l, err := s.Papers.Letter(ctx, u.ID, jobID)
	d.Letter, d.LetterOpen = l.Body, l.Body != ""
	return err
}

// cvChanges says how a CV for a job differs from the profile.
func cvChanges(ctx context.Context, cs []documents.Change) []string {
	var out []string
	for _, c := range cs {
		vs := c.Values
		if c.Code == "lines" {
			vs = nil
			for _, v := range c.Values {
				if t := documents.TopicName(v, string(views.Locale(ctx))); t != "" {
					v = t
				}
				vs = append(vs, v)
			}
		}
		key := "cv.change." + c.Code
		if text := T(ctx, key, "what", views.SentenceList(ctx, vs[:min(len(vs), 5)])); text != key {
			out = append(out, text)
		}
	}
	return out
}

// document writes a page made from the user's own profile, as a document of its own that can load and run nothing.
func document(w http.ResponseWriter, html string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:")
	_, _ = w.Write([]byte(html))
}

// appCV shows the CV an application went out with, or would.
func (s *Server) appCV(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	app, err := s.Apps.Get(r.Context(), u.ID, id)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	if s.Papers == nil {
		s.notFound(w, r, u)
		return
	}
	if app.State.Sent() || inBrowser(app.State) || app.State == application.SubmitUnknown {
		sent, err := s.Papers.Sent(r.Context(), u.ID, id)
		if err != nil || sent.CV == nil {
			s.notFound(w, r, u)
			return
		}
		document(w, sent.CV.HTML)
		return
	}
	s.cvForJob(w, r, u, app.JobID)
}

func (s *Server) cvForJob(w http.ResponseWriter, r *http.Request, u *identity.User, jobID int64) {
	cv, err := s.Papers.CV(r.Context(), u.ID, jobID)
	if err != nil || cv.HTML == "" {
		s.notFound(w, r, u)
		return
	}
	document(w, cv.HTML)
}

// jobCV shows the CV as it would go to a job.
func (s *Server) jobCV(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.jobID(w, r, u)
	if !ok {
		return
	}
	if s.Papers == nil {
		s.notFound(w, r, u)
		return
	}
	s.cvForJob(w, r, u, id)
}

// errLetterLocked: the runner has the letter already.
var errLetterLocked = errors.New("the application is being filled in")

// appLetter keeps the user's words for the letter of an application that has not started, or goes back to the draft.
func (s *Server) appLetter(r *http.Request, u *identity.User, id uuid.UUID) error {
	ctx := r.Context()
	app, err := s.Apps.Get(ctx, u.ID, id)
	switch {
	case err != nil:
		return err
	case s.Papers == nil || app.State.Sent():
		return application.ErrTransition
	case inBrowser(app.State):
		return errLetterLocked
	case r.PostFormValue("reset") != "":
		return s.Papers.ResetLetter(ctx, u.ID, app.JobID)
	}
	l, err := s.Papers.Letter(ctx, u.ID, app.JobID)
	if err != nil {
		return err
	}
	if l.Body, err = mailText(r); err != nil {
		return err
	}
	return s.Papers.SaveLetter(ctx, u.ID, app.JobID, l)
}

// setupPapers shows a letter and the CV for a real job that fits. Both are suggested; nothing is written before the
// user has seen them and says yes.
func (s *Server) setupPapers(ctx context.Context, u *identity.User, d *views.SetupData) error {
	o, err := s.Papers.Options(ctx, u.ID)
	if err != nil {
		return err
	}
	st, err := s.settings(ctx, u)
	if err != nil {
		return err
	}
	if !st.Saved && !o.TailorCV && !o.Letters {
		o = documents.Options{TailorCV: true, Letters: true}
	}
	d.Form = views.Form{Values: map[string]string{}, Checks: map[string]bool{"tailor_cv": o.TailorCV, "letters": o.Letters}}
	if s.Jobs == nil {
		return nil
	}
	l, err := s.Jobs.List(ctx, u.ID, matching.Filter{Decisions: []matching.Decision{matching.Match}, Sort: "match", Page: 1, ItemsOnly: true})
	if err != nil || len(l.Items) == 0 {
		return err
	}
	job := l.Items[0]
	letter, err := s.Papers.Letter(ctx, u.ID, job.JobID)
	if err != nil {
		return err
	}
	cv, err := s.Papers.CV(ctx, u.ID, job.JobID)
	if err != nil {
		return err
	}
	d.Example = &views.PaperExample{JobID: job.JobID, Title: job.Title, Company: job.Company, Letter: strings.TrimSpace(letter.Body), HasCV: cv.HTML != "", Changes: cvChanges(ctx, cv.Changes)}
	return nil
}
