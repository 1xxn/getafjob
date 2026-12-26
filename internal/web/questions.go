package web

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/foresight"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// What needs the user: questions nobody else can answer, asked once however many employers want to know, pages only
// a person can pass, applications to look at before they go out, and submits whose result was not visible.

// needs collects it; ids limits it to some applications.
func (s *Server) needs(ctx context.Context, u *identity.User, ids ...uuid.UUID) (views.Needs, error) {
	var d views.Needs
	if s.Apps == nil {
		return d, nil
	}
	wanted := func(id uuid.UUID) bool { return len(ids) == 0 || slices.Contains(ids, id) }
	approvals, err := s.Apps.Approvals(ctx, u.ID)
	if err != nil {
		return d, err
	}
	review := map[uuid.UUID]bool{}
	for _, a := range approvals {
		review[a.ID] = true
		if wanted(a.ID) {
			d.Reviews = append(d.Reviews, views.AppRef{ID: a.ID.String(), Title: a.Title, Company: a.Company, Since: a.Asked})
		}
	}
	waiting, err := s.Apps.Waiting(ctx, u.ID)
	if err != nil {
		return d, err
	}
	bank, err := s.bank(ctx, u)
	if err != nil {
		return d, err
	}
	for _, w := range waiting {
		if w.State == application.Parked && w.Stop == application.StopAccount && wanted(w.ID) {
			d.Accounts = append(d.Accounts, views.AppRef{ID: w.ID.String(), Title: w.Title, Company: w.Company, Since: w.Since})
			continue
		}
		if review[w.ID] || !wanted(w.ID) || w.State == application.Parked && w.Stop != application.StopAnswers && w.Stop != application.StopCheck {
			continue
		}
		ref := views.AppRef{ID: w.ID.String(), Title: w.Title, Company: w.Company, Since: w.Since, LeftMin: -1, Live: w.State == application.NeedsInput, AtHome: s.atHome(w.ID)}
		if w.HandoffUntil != nil && ref.Live {
			ref.LeftMin = max(0, int(time.Until(*w.HandoffUntil).Minutes()))
		}
		fields := fieldQuestions(w.Questions)
		if len(fields) == 0 || w.Stop == application.StopCheck {
			d.Checks = append(d.Checks, views.Check{AppRef: ref, Kind: checkKind(w.Questions)})
			continue
		}
		for _, q := range fields {
			if _, ok := answered(bank, w, q); !ok {
				d.Questions = addQuestion(d.Questions, openQuestion(q, bank), ref)
			}
		}
	}
	for i := range d.Questions {
		d.Questions[i].Everywhere = !specific(d.Questions[i])
	}
	apps, _, err := s.Apps.List(ctx, u.ID)
	if err != nil {
		return d, err
	}
	for _, a := range apps {
		if a.State == application.SubmitUnknown && wanted(a.ID) {
			d.Unclear = append(d.Unclear, views.AppRef{ID: a.ID.String(), Title: a.Title, Company: a.Company, Since: a.UpdatedAt})
		}
	}
	// A page that closes soon comes first.
	slices.SortStableFunc(d.Checks, func(a, b views.Check) int {
		left := func(c views.Check) int {
			if c.LeftMin < 0 {
				return 1 << 20
			}
			return c.LeftMin
		}
		return cmp.Compare(left(a), left(b))
	})
	return d, nil
}

func (s *Server) bank(ctx context.Context, u *identity.User) ([]profile.Answer, error) {
	if s.Items == nil {
		return nil, nil
	}
	return s.Items.Answers(ctx, u.ID)
}

func fieldQuestions(qs []application.Question) []application.Question {
	var out []application.Question
	for _, q := range qs {
		if q.Kind == application.QuestionField && q.Label != "" {
			out = append(out, q)
		}
	}
	return out
}

// checkKind names what a page wants from a person: a CAPTCHA, a code or a sign-in.
func checkKind(qs []application.Question) string {
	for _, q := range qs {
		switch {
		case q.Kind == "security_code":
			return "code"
		case strings.Contains(q.Kind, "session") || strings.Contains(q.Kind, "login"):
			return "sign_in"
		}
	}
	return "captcha"
}

func openQuestion(q application.Question, bank []profile.Answer) views.OpenQuestion {
	o := views.OpenQuestion{Label: q.Label, Hint: q.Hint, Input: q.Input, Options: q.Options, MaxLength: q.MaxLength, Consent: profile.IsConsent(q.Label), Key: questionKey(q.Label)}
	if a, ok := similarAnswer(q.Label, profile.AnswersFor(bank, "")); ok && !o.Consent && takes(q, a.Answer) {
		o.Draft, o.DraftFrom = a.Answer, `"`+a.Question+`"`
	}
	return o
}

// questionKey names a question in the "not now" cookie.
func questionKey(label string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(profile.NormalizeQuestion(label)))
	return "q" + strconv.FormatUint(uint64(h.Sum32()), 36)
}

// formQuestion is a question of a form that was read ahead, as an application asks it.
func formQuestion(q foresight.Question) application.Question {
	return application.Question{Kind: application.QuestionField, Label: q.Label, Hint: q.Hint, Section: q.Section, Input: q.Input, Options: q.Options, Required: q.Required, MaxLength: q.MaxLength}
}

// withUnlocks adds the questions many jobs ask to the ones applications wait for, the most useful first.
func withUnlocks(list []views.OpenQuestion, unlocks []foresight.Unlock) []views.OpenQuestion {
	for _, u := range unlocks {
		key := questionKey(u.Question.Label)
		i := slices.IndexFunc(list, func(q views.OpenQuestion) bool { return q.Key == key })
		if i < 0 {
			q := openQuestion(formQuestion(u.Question), nil)
			q.Everywhere = true
			list, i = append(list, q), len(list)
		}
		list[i].Jobs = u.Jobs
		if list[i].Draft == "" && u.Suggestion != "" && takes(formQuestion(u.Question), u.Suggestion) {
			list[i].Draft = u.Suggestion
		}
	}
	slices.SortStableFunc(list, func(a, b views.OpenQuestion) int { return cmp.Compare(b.Waits(), a.Waits()) })
	return list
}

// laterCookie keeps what the user put off, for a week.
const (
	laterCookie = "later"
	laterMax    = 30
	laterAge    = 7 * 24 * 3600
)

// putOff are the things the user does not want to be asked now.
func putOff(r *http.Request) []string {
	c, err := r.Cookie(laterCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	return strings.Split(c.Value, ".")
}

// later puts a question, a page or an offer off; nothing is lost, it stays with its application.
func (s *Server) later(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	putAside(w, r, r.PostFormValue("key"))
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}

var laterKey = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

func putAside(w http.ResponseWriter, r *http.Request, key string) {
	if !laterKey.MatchString(key) {
		return
	}
	list := append(slices.DeleteFunc(putOff(r), func(k string) bool { return k == key }), key)
	list = list[max(0, len(list)-laterMax):]
	http.SetCookie(w, &http.Cookie{Name: laterCookie, Value: strings.Join(list, "."), Path: "/", MaxAge: laterAge, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode})
}

// addQuestion merges the same question of several applications into one entry. Consent is given to each employer, a
// file belongs to one form: they stay apart.
func addQuestion(list []views.OpenQuestion, q views.OpenQuestion, app views.AppRef) []views.OpenQuestion {
	key := func(q views.OpenQuestion) string { return q.Key + "|" + strings.Join(q.Options, "|") }
	if !q.Consent && q.Input != "file" {
		for i := range list {
			if key(list[i]) == key(q) {
				if !slices.ContainsFunc(list[i].Apps, func(a views.AppRef) bool { return a.ID == app.ID }) {
					list[i].Apps = append(list[i].Apps, app)
				}
				return list
			}
		}
	}
	q.Apps = []views.AppRef{app}
	return append(list, q)
}

// motivationRx finds questions whose answer is about one employer.
var motivationRx = regexp.MustCompile(`\b(why|warum|weshalb|motivat|was reizt|what attracts|interests you|interessiert dich|interessiert sie)`)

// specific reports a question whose answer fits one company only, so it is not kept for others unless the user says so.
func specific(q views.OpenQuestion) bool {
	label := strings.ToLower(q.Label)
	if q.Consent || motivationRx.MatchString(label) || answers.JobBound(q.Label) {
		return true
	}
	return slices.ContainsFunc(q.Apps, func(a views.AppRef) bool {
		first, _, _ := strings.Cut(strings.ToLower(a.Company), " ")
		return utf8.RuneCountInString(first) > 2 && strings.Contains(label, first)
	})
}

// takes reports whether the form can take the answer: a listed option, Yes or No for a checkbox, not too long.
func takes(q application.Question, answer string) bool {
	switch {
	case answer == "", q.MaxLength > 0 && utf8.RuneCountInString(answer) > q.MaxLength:
		return false
	case q.Input == "checkbox" || q.Input == "aria_checkbox":
		return answer == "Yes" || answer == "No"
	case q.Input == "checkbox_group" && len(q.Options) > 0:
		for part := range strings.SplitSeq(answer, ";") {
			if !slices.Contains(q.Options, strings.TrimSpace(part)) {
				return false
			}
		}
		return true
	case len(q.Options) > 0:
		return slices.Contains(q.Options, answer)
	}
	return true
}

// answered returns the answer the user gave since the application asked; an older one did not help the form.
func answered(bank []profile.Answer, w application.Waiting, q application.Question) (profile.Answer, bool) {
	list := profile.AnswersFor(bank, w.ID.String())
	a, ok := profile.FindAnswer(list, q.Label, w.ID.String())
	if !ok {
		a, ok = profile.FindAnswer(list, q.Label, "")
	}
	return a, ok && a.Saved.After(w.Since) && takes(q, a.Answer)
}

// similarAnswer returns the saved answer whose question shares the most words with this one: at least two, and at
// least three quarters of the shorter question (filler words left out).
func similarAnswer(question string, bank []profile.Answer) (profile.Answer, bool) {
	want := words(question)
	if len(want) == 0 {
		return profile.Answer{}, false
	}
	var best profile.Answer
	bestScore := 0.0
	for _, a := range bank {
		have := words(a.Question)
		inter := 0
		for w := range want {
			if have[w] {
				inter++
			}
		}
		short := min(len(want), len(have))
		oneWord := inter == 1 && len(want) == 1 && len(have) == 1
		if short == 0 || (inter < 2 && !oneWord) {
			continue
		}
		if score := float64(inter) / float64(short); score > bestScore {
			best, bestScore = a, score
		}
	}
	return best, bestScore >= 0.75
}

// fillers are left out when questions are compared.
var fillers = map[string]bool{"the": true, "and": true, "are": true, "you": true, "your": true, "what": true,
	"will": true, "for": true, "per": true, "with": true, "this": true, "that": true, "have": true, "does": true,
	"how": true, "der": true, "die": true, "das": true, "und": true, "sie": true, "ihre": true, "ihr": true,
	"was": true, "wie": true, "haben": true, "sind": true, "fur": true, "mit": true, "ein": true, "eine": true}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(profile.NormalizeQuestion(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r <= 127
	}) {
		if len(w) > 2 && !fillers[w] {
			out[w] = true
		}
	}
	return out
}

// formAnswer turns the posted values of one question into the answer text: a single checkbox posts "No" from a
// hidden input and "Yes" when ticked (the last wins), a checkbox group joins the ticked choices.
func formAnswer(input string, values []string) string {
	var vs []string
	for _, v := range values {
		if v = strings.TrimSpace(strings.ToValidUTF8(v, "")); v != "" {
			vs = append(vs, v)
		}
	}
	switch {
	case len(vs) == 0:
		return ""
	case input == "checkbox_group":
		return strings.Join(vs, "; ")
	default:
		return vs[len(vs)-1]
	}
}

// toSave is how an answer is kept: for every employer when the user says so ("1", the last value of the switch), else
// for the applications that asked. Consent for every employer is marked as such (#625).
func toSave(question, answer string, everywhere, apps []string) []profile.Answer {
	a := profile.Answer{Question: question, Answer: answer}
	if len(everywhere) > 0 && everywhere[len(everywhere)-1] == "1" {
		a.AllEmployers = profile.IsConsent(question)
		return []profile.Answer{a}
	}
	var out []profile.Answer
	for _, id := range apps {
		if _, err := uuid.Parse(id); err == nil {
			a.Application = id
			out = append(out, a)
		}
	}
	return out
}

// maxAnswers bounds the questions of one form.
const maxAnswers = 100

// answersSave stores the answers of the open questions and lets every application go on that has all of its answers
// by now. Questions left empty stay open.
func (s *Server) answersSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil || s.Items == nil || s.Apps == nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	n := 0
	for i := range maxAnswers {
		key := strconv.Itoa(i)
		if _, ok := r.PostForm["question-"+key]; !ok {
			break
		}
		q := strings.TrimSpace(strings.ToValidUTF8(r.PostForm.Get("question-"+key), ""))
		a := formAnswer(r.PostForm.Get("input-"+key), r.PostForm["answer-"+key])
		if q == "" || a == "" {
			continue
		}
		for _, ans := range toSave(q, a, r.PostForm["everywhere-"+key], r.PostForm["app-"+key]) {
			if _, err := s.Items.SaveAnswer(r.Context(), u.ID, ans); err != nil {
				s.failed(w, r, u, err)
				return
			}
		}
		n++
	}
	key := "flash.answers.none"
	if n > 0 {
		key = "flash.answers.saved"
		if err := s.continueAnswered(r.Context(), u); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.flash(w, key)
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}

// continueAnswered lets the applications go on whose questions all have an answer: one that waits with its browser open
// gets the answers at once, the others are queued. Saving an answer also starts the planner, which does the same for
// those the server can answer itself; both may meet, the state machine lets only one through.
func (s *Server) continueAnswered(ctx context.Context, u *identity.User) error {
	waiting, err := s.Apps.Waiting(ctx, u.ID)
	if err != nil {
		return err
	}
	bank, err := s.bank(ctx, u)
	if err != nil {
		return err
	}
	for _, w := range waiting {
		if w.State == application.Parked && w.Stop != application.StopAnswers {
			continue
		}
		fields := fieldQuestions(w.Questions)
		var given []*runnerv1.Answer
		for _, q := range fields {
			if a, ok := answered(bank, w, q); ok {
				given = append(given, &runnerv1.Answer{Id: a.ID.String(), Question: q.Label, Answer: a.Answer})
			}
		}
		if len(fields) == 0 || len(given) < len(fields) {
			continue
		}
		if err := s.goOn(ctx, u, w, given); err != nil {
			return err
		}
	}
	return nil
}

// answerRun gives a run that waits for the user what it asked for; ErrTransition when no browser waits.
func (s *Server) answerRun(ctx context.Context, u *identity.User, id uuid.UUID, given []*runnerv1.Answer) error {
	sess, ok := s.session(id)
	if !ok || !sess.Interactive() {
		return application.ErrTransition
	}
	if _, err := s.Apps.Fire(ctx, u.ID, id, application.EvAnswer, application.ActorUser, nil); err != nil {
		return err
	}
	select {
	case sess.Input <- &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Resume{Resume: true}, Answers: given}:
	default:
	}
	return nil
}

// appCode hands the code the company sent to the run that waits for it. It is used once and never stored.
func (s *Server) appCode(r *http.Request, u *identity.User, id uuid.UUID) error {
	code := strings.TrimSpace(r.PostFormValue("code"))
	qs, err := s.Apps.Questions(r.Context(), u.ID, id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(qs, func(q application.Question) bool { return q.Kind == "security_code" })
	if i < 0 || code == "" || len(code) > 100 || !utf8.ValidString(code) {
		return application.ErrTransition
	}
	return s.answerRun(r.Context(), u, id, []*runnerv1.Answer{{Question: qs[i].Label, Answer: code}})
}

func (s *Server) goOn(ctx context.Context, u *identity.User, w application.Waiting, given []*runnerv1.Answer) error {
	var err error
	if w.State == application.NeedsInput {
		// Only a browser that waits right now takes the answers; after a restart or a closed window a new run uses them.
		if err = s.answerRun(ctx, u, w.ID, given); err == nil {
			return nil
		}
		_, err = s.Apps.Resume(ctx, u.ID, w.ID)
	} else {
		_, err = s.Apps.Continue(ctx, u.ID, w.ID)
	}
	if errors.Is(err, application.ErrTransition) || errors.Is(err, application.ErrConflict) || errors.Is(err, application.ErrAlreadySubmitted) {
		return nil // it went on meanwhile
	}
	return err
}
