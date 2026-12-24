package engine

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

// ErrNoForm reports a posting from which no application form could be reached.
var ErrNoForm = errors.New("no application form found")

// ErrEmailApply reports a posting whose apply action opens an email address (mailto:).
var ErrEmailApply = errors.New("posting requires email application")

// ErrSignIn reports a site that wants an account before it shows its form.
var ErrSignIn = errors.New("the site wants an account")

const (
	// maxHops bounds the clicks from the posting to the form.
	maxHops = 4
	// maxCookieClicks bounds cookie banner dismissals per page.
	maxCookieClicks = 3
)

var (
	// applyRx names the link or button that leads from a posting to its form or original company page (#509).
	applyRx = regexp.MustCompile(`(?i)\bapply\b|apply now|apply on company site|view original|bewerb|zur bewerbung|jetzt bewerben|interessiert|externe seite|zur stellenanzeige|zum original|auf unternehmenswebsite|\bi( a|['’´` + "`" + `]?)m interested\b|start (your |my |the )?application|bewerbung starten`)
	// notApplyRx names buttons that only mention applying.
	notApplyRx = regexp.MustCompile(`(?i)filter|how to apply|tips|alert|\blater\b|später|\bshare\b|teilen|\bsaved?\b|speichern|privacy|datenschutz|https?:`)
	// alertRx names a box for job alerts and newsletters, which also asks for an e-mail address.
	alertRx = regexp.MustCompile(`(?i)job ?alerts?|jobalarm|job ?abo|newsletter|notify me|benachrichtig|subscribe|abonnieren|talent (community|network)|stay (in touch|connected)`)
	// signInRx names the ways into an account.
	signInRx = regexp.MustCompile(`(?i)\b(sign ?in|log ?in|sign ?up|create (an |your )?account|register)\b|\b(anmelden|einloggen|registrieren)\b|konto (erstellen|anlegen)`)
	personRx = regexp.MustCompile(`(?i)\b(e-?mail|first ?name|given ?names?|last ?name|family ?name|full ?name|legal ?name|surname|vorname|nachname|familienname)\b|^(your )?name\b`)
	// rejectRx names the least consent a cookie banner offers.
	rejectRx = regexp.MustCompile(`(?i)reject|decline|deny|ablehnen|nur (notwendige|erforderliche|essenzielle)|` +
		`only (necessary|essential|required)|necessary only|essential only|nicht zustimmen|alle ablehnen`)
)

// scrollJS scrolls to the end so that lazy iframes load.
const scrollJS = `() => { window.scrollTo(0, document.documentElement.scrollHeight); return true; }`

// Prepare brings a run from the posting to the application form. It declines optional cookies (it never accepts
// them), loads lazy iframes, and follows the apply link or button, also into a new tab; a popup that closes
// itself leaves the flow where it was. Buttons that import data from third parties (autofill, apply with ...)
// are never used. A check for humans on the way goes to the user (ErrAsked); Prepare then goes on from the returned
// page. It returns the page that shows the form.
func (e *Engine) Prepare(ctx context.Context, p *rod.Page) (*rod.Page, error) {
	p = p.Context(ctx)
	e.log().InfoContext(ctx, "run step", "step", StepPrepare)
	e.asked = ""
	for hops, cookieClicks := 0, 0; ; {
		st, err := browser.Extract(p)
		if err != nil {
			return p, err
		}
		if cookieClicks < maxCookieClicks {
			if b, ok := pick(st, func(b browser.Button) bool { return b.Cookie && rejectRx.MatchString(b.Text) }); ok {
				if _, err := st.Click(b.ID, e.wait()); err != nil { //nolint:contextcheck // the page carries ctx
					return p, err
				}
				cookieClicks++
				e.log().InfoContext(ctx, "prepare dismissed cookie banner", "step", StepPrepare)
				continue // the banner is gone; read the page again (does not count as a hop)
			}
		}
		if hasForm(st) {
			return p, nil
		}
		if _, err := p.Eval(scrollJS); err == nil {
			time.Sleep(500 * time.Millisecond)
			if st, err = browser.Extract(p); err == nil && hasForm(st) {
				return p, nil
			}
		}
		if qs := captcha(st); len(qs) > 0 {
			if qs = e.humanCheck(p, st); len(qs) > 0 {
				return p, e.ask(ctx, qs)
			}
			_ = p.Timeout(e.wait()).WaitLoad()
			continue // it checked by itself and lets the visitor through
		}
		b, ok := pick(st, func(b browser.Button) bool {
			return !b.Cookie && !b.Autofill && !b.Disabled && applyRx.MatchString(b.Text) && !notApplyRx.MatchString(b.Text)
		})
		if !ok || hops >= maxHops {
			if signIn(st) {
				return p, ErrSignIn
			}
			return p, ErrNoForm
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(b.Href)), "mailto:") {
			return p, ErrEmailApply
		}
		eff, err := st.Click(b.ID, e.wait()) //nolint:contextcheck // the page carries ctx
		if err != nil {
			return p, err
		}
		hops++
		cookieClicks = 0
		for i := len(eff.NewTargets) - 1; i >= 0; i-- { // the newest tab is the form
			tab, guard, err := browser.Adopt(p.Browser(), eff.NewTargets[i], 3*time.Second)
			if errors.Is(err, browser.ErrPopupClosed) {
				continue
			}
			if err != nil {
				return p, err
			}
			guard.Stop()
			p = tab.Context(ctx)
			break
		}
		_ = p.Timeout(e.wait()).WaitLoad()
		time.Sleep(150 * time.Millisecond)
		if info, err := p.Info(); err == nil {
			if u, err := url.Parse(info.URL); err == nil && u.Hostname() != "" {
				e.log().InfoContext(ctx, "prepare hop", "step", StepPrepare, "hop", hops, "host", u.Hostname())
			}
		}
	}
}

// hasForm reports a page that shows an application form: it takes a file, or asks who the applicant is and has a button
// that sends or goes on. A search, a job alert and a sign-in are none.
func hasForm(st *browser.State) bool {
	fields := st.Fields()
	for _, f := range fields {
		if f.Kind == "file" {
			return true
		}
	}
	if hasPassword(st) {
		return false
	}
	for _, f := range fields {
		if !personRx.MatchString(f.Label) && !strings.EqualFold(f.InputType, "email") || alertRx.MatchString(f.Label+" "+f.Section) {
			continue
		}
		together, alert := 0, false
		for _, o := range fields {
			if o.Form == f.Form {
				together++
			}
		}
		sends := false
		for _, b := range st.Buttons() {
			if b.Cookie || b.Autofill || b.Form != f.Form {
				continue
			}
			alert = alert || alertRx.MatchString(b.Text) || f.Form != "" && alertRx.MatchString(b.Section)
			sends = sends || b.Kind == "submit" || finalRx.MatchString(b.Text) || nextRx.MatchString(b.Text)
		}
		if together >= 2 && sends && !alert {
			return true
		}
	}
	return false
}

func hasPassword(st *browser.State) bool {
	for _, f := range st.Fields() {
		if f.Kind == "password" {
			return true
		}
	}
	return false
}

// signIn reports a page that only goes on with an account.
func signIn(st *browser.State) bool {
	if hasPassword(st) {
		return true
	}
	if len(st.Fields()) == 0 || len(st.Fields()) > 3 {
		return false
	}
	_, ok := pick(st, func(b browser.Button) bool { return !b.Cookie && b.Kind != "link" && signInRx.MatchString(b.Text) })
	return ok
}

func pick(st *browser.State, ok func(browser.Button) bool) (browser.Button, bool) {
	for _, b := range st.Buttons() {
		if ok(b) {
			return b, true
		}
	}
	return browser.Button{}, false
}
