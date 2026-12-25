package engine

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// ErrSent reports a sign-up that turned out to be the whole application; it is recorded as sent.
var ErrSent = errors.New("the application went out with the sign-up")

// ErrSignIn reports a site that wants an account the run does not have: the user does not allow accounts, or the site
// did not take the one there is.
var ErrSignIn = errors.New("the site wants an account")

// Login is the user's account with the site of a form.
type Login struct {
	Name, Password string
	Known          bool // the site took it before; else it has to be created there first
}

// Accounts is optionally implemented by coordinators that keep accounts with employers' sites.
type Accounts interface {
	// Account returns the account for the site of a page, a new one if there is none yet. ErrSignIn: the user does not
	// allow accounts, or the page does not belong to the job.
	Account(ctx context.Context, page string) (Login, error)
	// AccountWorks reports that the site took the account.
	AccountWorks(ctx context.Context, page string) error
}

// QuestionLink is the kind of the question for a link the site mailed; the run goes on once it was opened.
const QuestionLink = "confirm_link"

// maxWalls bounds the steps of a run through account pages.
const maxWalls = 8

var (
	// signInRx names the ways into an account, signUpRx those to a new one.
	signInRx = regexp.MustCompile(`(?i)\b(sign ?in|log ?in|already (registered|have an account))\b|\b(anmelden|einloggen|anmeldung|login|bereits registriert|bereits ein konto)\b`)
	signUpRx = regexp.MustCompile(`(?i)\b(sign ?up|register|create (an |your |my |new )?(account|profile))\b|\b(registrieren|registrierung)\b|(konto|account|profil) (erstellen|anlegen|eröffnen)|neues (konto|profil)|noch kein konto`)
	// verifyRx names the button behind a code.
	verifyRx = regexp.MustCompile(`(?i)\b(verify|confirm|validate|activate)\b|bestätigen|verifizieren|aktivieren|überprüfen`)
	// mailedRx is a page that waits until the user opened a link in a mail.
	mailedRx = regexp.MustCompile(`(?i)(check|open) your (e-?mail|inbox)|(we('ve| have)?|has been) (just )?(sent|emailed) (you |to you )?(an? )?(e-?mail|link|message)|(confirm|verify|activate) your (e-?mail|account)|(activation|confirmation|verification|magic) link|` +
		`(bestätigungs|aktivierungs|anmelde|verifizierungs)-?(link|mail|e-?mail)|e-?mail(-?adresse)? (zu )?bestätigen|prüfen? sie ihr(en)? (e-?mail|posteingang)|(haben|wurde) (ihnen|dir|an).{0,60}(e-?mail|link).{0,40}(gesendet|geschickt|verschickt)`)
	// existsRx says that somebody has an account with this address already.
	existsRx = regexp.MustCompile(`(?i)already (exists?|registered|in use|taken|have an account)|(existiert|vergeben|registriert|verwendet|vorhanden).{0,20}(bereits|schon)|(bereits|schon) (registriert|vergeben|vorhanden|verwendet|ein konto|in verwendung)|existiert bereits`)
	mailRx   = regexp.MustCompile(`(?i)e-?mail`)
	userRx   = regexp.MustCompile(`(?i)\b(user ?name|user ?id|login ?name|benutzer(name|kennung)?|login)\b`)
)

// passwords are the visible password fields of a page.
func passwords(st *browser.State) []browser.Field {
	var out []browser.Field
	for _, f := range st.Fields() {
		if f.Kind == "password" {
			out = append(out, f)
		}
	}
	return out
}

func hasPassword(st *browser.State) bool { return len(passwords(st)) > 0 }

// signUp reports a page that creates an account: it asks for a new password (twice, or under such a heading) and takes
// no documents. A form that takes documents and a password at once is the application itself.
func signUp(st *browser.State) bool {
	pw := passwords(st)
	if len(pw) == 0 || slices.ContainsFunc(st.Fields(), func(f browser.Field) bool { return f.Kind == "file" }) {
		return false
	}
	if len(pw) > 1 {
		return true
	}
	_, ok := pick(st, func(b browser.Button) bool {
		return b.Form == pw[0].Form && b.Kind != "link" && !b.Autofill && !b.Cookie && signUpRx.MatchString(b.Text)
	})
	_, in := pick(st, func(b browser.Button) bool {
		return b.Form == pw[0].Form && b.Kind != "link" && !b.Autofill && !b.Cookie && signInRx.MatchString(b.Text)
	})
	return ok && !in
}

// codeOnly reports a page that asks for nothing but a one-time code.
func codeOnly(st *browser.State) bool {
	n := 0
	for _, f := range st.Fields() {
		if !IsSecurityCode(f) {
			return false
		}
		n++
	}
	return n > 0
}

// mailed reports a page that waits for a link the site has just mailed.
func mailed(st *browser.State) bool {
	if len(st.Fields()) > 1 || hasPassword(st) || confirmation(st) {
		return false
	}
	top := st.Frames[0]
	return len(top.Text) < 4000 && mailedRx.MatchString(strings.Join(append(top.Headings, top.Text), " "))
}

// wall reports a page that only goes on with an account or the proof of the address: a sign-in, a sign-up, a code or a
// link from a mail.
func wall(st *browser.State) bool { return accountWall(st) || codeOnly(st) }

// accountWall is a wall within a form: a code there belongs to the form (Greenhouse asks for one after the submit).
func accountWall(st *browser.State) bool { return hasPassword(st) && !hasForm(st) || mailed(st) }

// signIn reports a page that only offers ways into an account and no form.
func signIn(st *browser.State) bool {
	if hasPassword(st) {
		return true
	}
	if len(st.Fields()) == 0 || len(st.Fields()) > 3 {
		return false
	}
	_, ok := pick(st, func(b browser.Button) bool {
		return !b.Cookie && b.Kind != "link" && (signInRx.MatchString(b.Text) || signUpRx.MatchString(b.Text))
	})
	return ok
}

// enter takes one step through an account wall: it creates the account or signs in, types the code from the mail, or
// waits for the link. The user must have allowed accounts; without that, or when the site does not take what there is,
// it ends with ErrSignIn. What else the page asks (name, country, consents) is answered like in any form.
func (e *Engine) enter(ctx context.Context, p *rod.Page, st *browser.State) error {
	acc, ok := e.Coord.(Accounts)
	if !ok && hasPassword(st) || e.walls >= maxWalls {
		return ErrSignIn
	}
	e.walls++
	if e.OnArrival != nil {
		e.OnArrival(st)
	}
	if mailed(st) {
		return e.ask(ctx, []Question{{Kind: QuestionLink, Label: hostOf(st)}})
	}
	up := signUp(st)
	if hasPassword(st) {
		if err := e.account(ctx, acc, wallURL(st)); err != nil {
			return err
		}
		if up == e.login.Known { // the other door
			rx := signUpRx
			if up {
				rx = signInRx
			}
			if b, ok := pick(st, func(b browser.Button) bool { return !b.Cookie && !b.Autofill && !b.Disabled && rx.MatchString(b.Text) }); ok {
				return e.through(p, st, b) //nolint:contextcheck // the page carries the run's context
			}
			if !up {
				return ErrSignIn // only for people who have an account
			}
		}
	}
	dialogs := browser.GuardDialogs(p)
	defer dialogs.Stop()
	st, plan, qs, err := e.fillPage(ctx, p, max(e.page, 1), st, dialogs)
	if err != nil {
		return err
	}
	if hasPassword(st) {
		if st, err = e.typeLogin(st, plan.Origins, true); err != nil {
			return err
		}
		qs = slices.DeleteFunc(qs, func(q Question) bool {
			f, ok := st.Field(q.FieldID)
			return ok && f.Value != "" && !f.Invalid
		})
	}
	if len(qs) > 0 {
		return e.ask(ctx, qs)
	}
	if qs := e.humanCheck(p, st); len(qs) > 0 {
		return e.askCheck(ctx, qs)
	}
	btn, ok := wallButton(st, up)
	if !ok {
		return ErrSignIn
	}
	if err := e.checkpoint(ctx, p, max(e.page, 1), StepAccount, st, nil, nil, dialogs); err != nil {
		return err
	}
	e.log().InfoContext(ctx, "run step", "step", StepAccount, "new", up, "code", codeOnly(st))
	if _, err := st.Click(btn.ID, e.wait()); err != nil { //nolint:contextcheck // the page carries ctx
		return err
	}
	after := e.afterWall(p, st, btn)
	switch {
	case after == nil:
		return ErrSignIn
	case confirmation(after) && !mailed(after): // the sign-up was the application
		return cmp.Or(e.Coord.Submitted(ctx, true, browser.Effect{}), ErrSent)
	case !hasPassword(after):
		if acc != nil && e.login != nil && !mailed(after) && !codeOnly(after) {
			e.login.Known = true
			return acc.AccountWorks(ctx, wallURL(st))
		}
		return nil
	}
	return e.refusedLogin(st, after, btn, up)
}

// account fetches the login for the site of a page once per run.
func (e *Engine) account(ctx context.Context, acc Accounts, page string) error {
	if e.login != nil {
		return nil
	}
	l, err := acc.Account(ctx, page)
	if err != nil {
		return err
	}
	e.login = &l
	return nil
}

// refusedLogin decides what a wall that is still there means: an account that exists after all, one that does not, or a
// field the site did not like, which is planned again.
func (e *Engine) refusedLogin(before, after *browser.State, btn browser.Button, up bool) error {
	text := strings.Join(after.Frames[0].Errors, " ") + " " + after.Frames[0].Text
	switch {
	case signUp(after) != up:
		return nil // it moved on to the other door
	case up && existsRx.MatchString(text):
		if e.refusedIn {
			return ErrSignIn // somebody has an account there, and not with our password
		}
		e.login.Known = true
		return nil
	case up:
		if e.refusal(before, after, btn, nil) == "" {
			return ErrSignIn
		}
		return nil
	case e.refusedIn:
		return ErrSignIn
	}
	e.refusedIn, e.login.Known = true, false // the site does not know it: create it
	return nil
}

// through clicks from one door of a wall to the other.
func (e *Engine) through(p *rod.Page, st *browser.State, b browser.Button) error {
	if _, err := st.Click(b.ID, min(e.wait(), 5*time.Second)); err != nil && st.Press(b.ID) != nil {
		return ErrSignIn
	}
	up := signUp(st)
	for deadline := e.clock().Add(e.wait()); e.clock().Before(deadline); time.Sleep(lookEvery) {
		if now, err := browser.Extract(p); err == nil && (signUp(now) != up || !hasPassword(now)) && says(now) {
			return nil
		}
	}
	return ErrSignIn
}

// afterWall waits until a wall is gone or says why it is not. nil: the page cannot be read.
func (e *Engine) afterWall(p *rod.Page, before *browser.State, btn browser.Button) *browser.State {
	var last *browser.State
	for deadline := e.clock().Add(2 * e.wait()); e.clock().Before(deadline); {
		time.Sleep(lookEvery)
		now, err := browser.Extract(p)
		if err != nil {
			continue
		}
		last = now
		if pageOf(now) != pageOf(before) && says(now) || !formThere(now, btn) && says(now) || confirmation(now) {
			return now
		}
		said := slices.ContainsFunc(now.Frames[0].Errors, func(m string) bool { return !slices.Contains(before.Frames[0].Errors, m) })
		if said || slices.ContainsFunc(now.Fields(), func(f browser.Field) bool { return f.Invalid }) {
			return now
		}
	}
	return last
}

// wallURL is the address the account belongs to: that of the frame that asks for the password.
func wallURL(st *browser.State) string {
	for _, f := range passwords(st) {
		if fr, err := st.FrameOf(f.ID); err == nil && webLink(fr.URL) {
			return fr.URL
		}
	}
	return pageOf(st)
}

// typeLogin types the account's password and its name: on an account page into the address, in an application form only
// where it asks for a user name. Passwords go only to origins the run may fill, never into a checkpoint, a log or the
// evidence.
func (e *Engine) typeLogin(st *browser.State, origins []string, page bool) (*browser.State, error) {
	for _, f := range st.Fields() {
		text := ""
		switch {
		case f.Kind == "password":
			text = e.login.Password
		case f.Kind == "text" && (page && mailRx.MatchString(f.Label+" "+f.InputType) || f.Value == "" && userRx.MatchString(f.Label+" "+f.Name)):
			text = e.login.Name
		default:
			continue
		}
		if f.Value == text && text != "" && f.Kind != "password" {
			continue
		}
		fr, err := st.FrameOf(f.ID)
		if err != nil {
			return st, err
		}
		if !slices.Contains(origins, fr.Origin()) {
			return st, executor.ErrForeignOrigin
		}
		if err := st.Type(f.ID, text); err != nil {
			return st, err
		}
	}
	return st.Refresh()
}

// wallButton is the button that takes the account page further: in the form of the password or the code.
func wallButton(st *browser.State, up bool) (browser.Button, bool) {
	form := ""
	for _, f := range st.Fields() {
		if f.Kind == "password" || IsSecurityCode(f) {
			form = f.Form
			break
		}
	}
	first := signInRx
	if up {
		first = signUpRx
	}
	for _, rx := range []*regexp.Regexp{first, verifyRx, nextRx, finalRx, anyRx} {
		if b, ok := pick(st, func(b browser.Button) bool {
			return !b.Disabled && !b.Cookie && !b.Autofill && b.Kind != "link" && b.Form == form && rx.MatchString(b.Text) &&
				(rx != anyRx || b.Kind == "submit")
		}); ok {
			return b, true
		}
	}
	return browser.Button{}, false
}

var anyRx = regexp.MustCompile(``)

// passwordInForm types the password of an application form that creates an account along with the application. Without
// the user's permission a field that must not stay empty stops the run.
func (e *Engine) passwordInForm(ctx context.Context, st *browser.State, plan executor.Plan) (*browser.State, error) {
	pw := passwords(st)
	if !slices.ContainsFunc(pw, func(f browser.Field) bool { return f.Required && f.Value == "" }) {
		return st, nil
	}
	acc, ok := e.Coord.(Accounts)
	if !ok {
		return st, ErrSignIn
	}
	if err := e.account(ctx, acc, wallURL(st)); err != nil {
		return st, err
	}
	return e.typeLogin(st, plan.Origins, false)
}

// OpenConfirmation opens the link the site mailed, presses its confirm button if there is one, and lets the next step go
// on: with the form when the link leads to it, else from the posting again. The caller has checked that the link belongs
// to the site.
func (e *Engine) OpenConfirmation(ctx context.Context, p *rod.Page, link string) error {
	p = p.Context(ctx)
	e.alive()
	if err := p.Navigate(link); err != nil {
		return err
	}
	_ = p.Timeout(e.wait()).WaitLoad()
	st, err := e.look(p)
	if err != nil {
		return err
	}
	if b, ok := pick(st, func(b browser.Button) bool {
		return !b.Cookie && !b.Disabled && b.Kind != "link" && verifyRx.MatchString(b.Text)
	}); ok && len(st.Fields()) == 0 {
		if _, err := st.Click(b.ID, e.wait()); err != nil { //nolint:contextcheck // the page carries ctx
			return err
		}
		time.Sleep(lookEvery)
		if st, err = e.look(p); err != nil {
			return err
		}
	}
	if e.login != nil {
		e.login.Known = true
	}
	e.again = !hasForm(st)
	e.log().InfoContext(ctx, "run step", "step", StepAccount, "confirmed", true, "form", hasForm(st))
	return nil
}

// parkAccount stops a run at a wall it cannot pass.
func (e *Engine) parkAccount(ctx context.Context, p *rod.Page, st *browser.State) error {
	e.seen(ctx, FormAccount, nil)
	return e.park(ctx, p, ParkAccount+cmp.Or(hostOf(st), "the site"))
}
