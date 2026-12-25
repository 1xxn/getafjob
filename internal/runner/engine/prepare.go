package engine

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

// ErrNoForm reports a posting from which no application form could be reached.
var ErrNoForm = errors.New("no application form found")

// ErrEmailApply reports a posting whose apply action opens an email address (mailto:).
var ErrEmailApply = errors.New("posting requires email application")

const (
	// maxHops bounds the ways tried from the posting to the form.
	maxHops = 8
	// maxCookieClicks bounds cookie banner dismissals per page.
	maxCookieClicks = 3
	// lookEvery is how often a page that builds itself is read again.
	lookEvery = 300 * time.Millisecond
)

var (
	// applyRx names the link or button that leads from a posting to its form or original company page (#509).
	applyRx = regexp.MustCompile(`(?i)\bapply\b|apply now|apply on company site|view original|bewerb|zur bewerbung|jetzt bewerben|interessiert|externe seite|zur stellenanzeige|zum original|auf unternehmenswebsite|\bi( a|['’´` + "`" + `]?)m interested\b|start (your |my |the )?application|bewerbung starten|` +
		`sollicite|postule|je suis intéress|candidat(e|ar|ati|ature|ura|arse|arme)|inscribirme|aplicar|ansök|ansøg|\bsøk\b|\bhae\b|aplikuj|odpov[eě]d|uchádza[tť]|jelentkez`)
	// notApplyRx names buttons that only mention applying.
	notApplyRx = regexp.MustCompile(`(?i)filter|how to apply|tips|alert|\blater\b|später|\bshare\b|teilen|\bsaved?\b|speichern|privacy|datenschutz|https?:|whatsapp|` +
		`initiativ|unsolicited|spontan|speculative|bewerbungs(prozess|ablauf|tipps|verfahren|check|coach|frist)|application (process|deadline|tips)|recruiting process|bewerberportal|meine bewerbung|my applications?\b|\bapplicants?\b`)
	// originalRx is a link of a job board to the employer's own posting.
	originalRx = regexp.MustCompile(`(?i)view original|externe seite|zur stellenanzeige|zum original|auf unternehmenswebsite`)
	// plainApplyRx is a button that says nothing but apply.
	plainApplyRx = regexp.MustCompile(`(?i)^\W*(jetzt |hier |online |direkt |gleich )*(online[- ])?(bewerben|apply( now| here| online| today)?( (for|to) (this|the) (job|position|role|vacancy))?|bewerbung starten|zur bewerbung|zum bewerbungsformular|solliciteer( direct| nu)?|solliciteren|postuler|ansök( nu| här)?|start (your |the )?application)\W*$`)
	// withoutAccountRx names the way past an account or an import: the form itself.
	withoutAccountRx = regexp.MustCompile(`(?i)(without|ohne) (an? |ein(en?)? )?(account|konto|registrierung|registration|anmeldung|login|profil)|(as|als) (a )?(guest|gast)|gastbewerbung|guest application|apply manually|manuell (bewerben|ausfüllen|eingeben)|(bewerbungs)?formular ausfüllen|fill (in|out) (the |an )?(application )?form|^\W*online-?(bewerbungs)?formular\W*$`)
	// withMailRx opens the sign-in with an address where a site offers several accounts first.
	withMailRx = regexp.MustCompile(`(?i)^\W*(sign in|log in|continue|anmelden|einloggen|weiter) (with|mit|via|per) (your |ihrer |deiner )?e-?mail\b`)
	// ownFormRx is the address of the form of a posting, whatever the link to it says (umantis: "Meine Bewerbung").
	ownFormRx = regexp.MustCompile(`(?i)/Vacancies/[0-9]+/Application/`)
	// formURLRx is an address that leads to a form.
	formURLRx = regexp.MustCompile(`(?i)[/?&=._-](apply|application|bewerb\w*|bewerbung|formapply|candidate|sollicit\w*|apply-?now|applyonline)\b`)
	// alertRx names a box for job alerts and newsletters, which also asks for an e-mail address.
	alertRx  = regexp.MustCompile(`(?i)job ?alerts?|jobalarm|job ?abo|newsletter|notify me|benachrichtig|subscribe|abonnieren|talent (community|network)|stay (in touch|connected)`)
	personRx = regexp.MustCompile(`(?i)\b(e-?mail|first ?name|given ?names?|last ?name|family ?name|full ?name|legal ?name|surname|vorname|nachname|familienname|voornaam|achternaam|prénom|nombre|apellidos?)\b|^(your )?name\b`)
	// rejectRx names the least consent a cookie banner offers.
	rejectRx = regexp.MustCompile(`(?i)reject|decline|deny|refuse|ablehnen|nur (technisch )?(notwendige|erforderliche|essenzielle|essentielle)|` +
		`(notwendige|erforderliche|essenzielle|essentielle|necessary|essential)( cookies)? (akzeptieren|zulassen|erlauben|auswählen|only)|accept (only )?(necessary|essential|required)|` +
		`only (necessary|essential|required)|nicht (zustimmen|einverstanden)|(continue|weiter) (without|ohne)|ohne (zustimmung|einwilligung)|` +
		`weigeren|noodzakelijke? (cookies )?accepteren|alleen noodzakelijk|refuser|sans accepter|rechazar|rifiuta|avvisa|neka|endast nödvändiga|afvis|kun nødvendige|odrzuć`)
)

// scrollJS scrolls to the end so that lazy iframes load.
const scrollJS = `() => { window.scrollTo(0, document.documentElement.scrollHeight); return true; }`

// Prepare brings a run from the posting to the application form. It declines optional cookies (it never accepts
// them), loads lazy iframes, and follows the apply link or button, also into a new tab; a popup that closes
// itself leaves the flow where it was. When one way leads nowhere it tries the next one the page offers. Buttons that
// import data from third parties (autofill, apply with ...) are never used. A check for humans on the way goes to the
// user (ErrAsked); Prepare then goes on from the returned page. It returns the page that shows the form.
func (e *Engine) Prepare(ctx context.Context, p *rod.Page) (*rod.Page, error) {
	p = p.Context(ctx)
	e.log().InfoContext(ctx, "run step", "step", StepPrepare)
	e.asked, e.current = "", p
	if e.start == "" {
		if info, err := p.Info(); err == nil {
			e.start = info.URL
		}
	}
	if e.again { // the account works now: from the posting once more, signed in this time
		e.again = false
		if err := p.Navigate(e.start); err != nil {
			return p, err
		}
	}
	p, err := e.reach(ctx, p)
	e.current = p
	switch {
	case err == nil && e.OnArrival != nil:
		if st, xerr := browser.Extract(p); xerr == nil {
			e.OnArrival(st)
		}
	case errors.Is(err, ErrSignIn):
		e.seen(ctx, FormAccount, nil)
	case errors.Is(err, ErrNoForm):
		e.seen(ctx, FormNone, nil)
	}
	return p, err
}

func (e *Engine) reach(ctx context.Context, p *rod.Page) (*rod.Page, error) {
	tried, again := map[string]bool{}, false
	for hops, cookies := 0, 0; ; {
		e.alive()
		st, err := e.look(p)
		if err != nil {
			return p, err
		}
		if cookies < maxCookieClicks && e.dismissCookies(ctx, st) {
			cookies++
			continue // read the page again without the banner (does not count as a hop)
		}
		if st = e.lazyForm(p, st); hasForm(st) {
			return p, nil
		}
		if qs := captcha(st); len(qs) > 0 {
			if qs = e.humanCheck(p, st); len(qs) > 0 {
				return p, e.askCheck(ctx, qs)
			}
			_ = p.Timeout(e.wait()).WaitLoad()
			continue // it checked by itself and lets the visitor through
		}
		b, ok := nextWay(st, tried)
		if ok && isMail(b) {
			return p, ErrEmailApply
		}
		if wall(st) && (!ok || !withoutAccountRx.MatchString(b.Text) && !leadsAway(st, b)) {
			if err := e.enter(ctx, p, st); err != nil {
				return p, err
			}
			tried = map[string]bool{}
			continue
		}
		if !ok && !again && broken(st) { // servers stumble; once more
			again = true
			time.Sleep(min(e.wait(), 2*time.Second))
			if err := p.Reload(); err != nil {
				return p, err
			}
			_ = p.Timeout(e.wait()).WaitLoad()
			continue
		}
		if !ok || hops >= maxHops {
			if signIn(st) {
				return p, ErrSignIn
			}
			return p, ErrNoForm
		}
		tried[wayKey(st, b)] = true
		p, err = e.follow(ctx, p, st, b)
		if e.current = p; err != nil {
			return p, err
		}
		hops++
		cookies = 0
		if info, err := p.Info(); err == nil {
			if u, err := url.Parse(info.URL); err == nil && u.Hostname() != "" {
				e.log().InfoContext(ctx, "prepare hop", "step", StepPrepare, "hop", hops, "host", u.Hostname())
			}
		}
	}
}

// brokenRx is what servers and the networks in front of them say instead of a page.
var brokenRx = regexp.MustCompile(`(?i)error occurred while processing|(internal server|proxy|gateway|server) error|bad gateway|service (temporarily )?unavailable|gateway time-?out|temporarily unavailable|\b50[0234]\b`)

// broken reports a page that is only an error of the server.
func broken(st *browser.State) bool {
	top := st.Frames[0]
	return len(top.Text) < 600 && len(st.Fields()) == 0 && brokenRx.MatchString(top.Title+" "+top.Text)
}

// leadsAway reports an apply link to another page beside a sign-in: a posting whose site also has accounts.
func leadsAway(st *browser.State, b browser.Button) bool {
	if b.Kind != "link" || !webLink(b.Href) || !plainApplyRx.MatchString(b.Text) {
		return false
	}
	page, _, _ := strings.Cut(pageOf(st), "#")
	to, _, _ := strings.Cut(b.Href, "#")
	return to != page
}

// look reads the page once it says something: a form, a way to one, a check or a wall. Pages that build themselves get
// until the wait is over; then it is read as it is.
func (e *Engine) look(p *rod.Page) (*browser.State, error) {
	for deadline := e.clock().Add(e.wait()); ; time.Sleep(lookEvery) {
		st, err := browser.Extract(p)
		if err == nil && says(st) || e.clock().After(deadline) {
			return st, err
		}
		if err == nil {
			_, _ = p.Eval(scrollJS)
		}
	}
}

func says(st *browser.State) bool {
	if hasForm(st) || wall(st) || len(captcha(st)) > 0 {
		return true
	}
	if _, ok := cookieButton(st); ok {
		return true
	}
	_, ok := nextWay(st, nil)
	return ok
}

// lazyForm gives a form further down the page the moment it needs to load once it comes into view.
func (e *Engine) lazyForm(p *rod.Page, st *browser.State) *browser.State {
	if hasForm(st) || wall(st) {
		return st
	}
	if _, err := p.Eval(scrollJS); err != nil {
		return st
	}
	for range 3 {
		time.Sleep(lookEvery)
		if now, err := browser.Extract(p); err == nil {
			if st = now; hasForm(st) {
				break
			}
		}
	}
	return st
}

func cookieButton(st *browser.State) (browser.Button, bool) {
	return pick(st, func(b browser.Button) bool { return b.Cookie && !b.Disabled && rejectRx.MatchString(b.Text) })
}

// dismissCookies declines a cookie banner and waits until it is gone: many fade out, and a banner on its way out still
// lies over the page. It reports whether there was one to decline.
func (e *Engine) dismissCookies(ctx context.Context, st *browser.State) bool {
	b, ok := cookieButton(st)
	if !ok {
		return false
	}
	eff, err := st.Click(b.ID, 2*time.Second) //nolint:contextcheck // the page carries ctx
	if (err != nil || !eff.Any()) && st.Press(b.ID) != nil {
		return true // gone meanwhile
	}
	gone := st.WaitGone(b.ID, 2*time.Second)
	e.log().InfoContext(ctx, "prepare dismissed cookie banner", "step", StepPrepare, "gone", gone)
	return true
}

func isMail(b browser.Button) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(b.Href)), "mailto:")
}

// wayKey names a button of a page: the same page offers the same way only once.
func wayKey(st *browser.State, b browser.Button) string {
	page, _, _ := strings.Cut(st.Frames[0].URL, "#")
	return page + "|" + b.Text + "|" + b.Href
}

// nextWay is the best button that may lead to the form and was not tried yet. A link to an e-mail address comes last.
func nextWay(st *browser.State, tried map[string]bool) (browser.Button, bool) {
	best, points := browser.Button{}, 0
	for _, b := range st.Buttons() {
		if n := way(b); n > points && !tried[wayKey(st, b)] && !otherJob(st, b) && !sameSitePosting(st, b) {
			best, points = b, n
		}
	}
	return best, points > 0
}

var (
	otherJobsRx = regexp.MustCompile(`(?i)(similar|related|other|more|recommended) (open )?(jobs|positions|roles|openings|vacancies)|(ähnliche|weitere|andere|passende) (offene )?(stellen|jobs|positionen)`)
	jobIDRx     = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f-]{22}|[0-9]{4,}|[0-9a-z]{20,}`)
)

// sameSitePosting reports one of several links to postings on the site the page is on: those are other jobs, not the
// original of this one.
func sameSitePosting(st *browser.State, b browser.Button) bool {
	if !originalRx.MatchString(b.Text) || b.Kind != "link" {
		return false
	}
	n := 0
	for _, o := range st.Buttons() {
		if u, err := url.Parse(o.Href); err == nil && o.Kind == "link" && strings.EqualFold(o.Text, b.Text) && strings.EqualFold(u.Hostname(), hostOf(st)) {
			n++
		}
	}
	return n > 1
}

// otherJob reports a link that belongs to another posting on the page. When several links carry the same text, only the
// one that names this job counts, or the first when none does.
func otherJob(st *browser.State, b browser.Button) bool {
	if otherJobsRx.MatchString(b.Section) {
		return true
	}
	if b.Kind != "link" {
		return false
	}
	page := pageOf(st)
	named := func(href string) bool {
		return slices.ContainsFunc(jobIDRx.FindAllString(strings.ToLower(href), -1), func(id string) bool {
			return strings.Contains(strings.ToLower(page), id)
		})
	}
	first, any := "", false
	for _, o := range st.Buttons() {
		if o.Kind != "link" || way(o) == 0 || !strings.EqualFold(o.Text, b.Text) {
			continue
		}
		first = cmp.Or(first, o.Href)
		any = any || named(o.Href)
	}
	if any {
		return !named(b.Href)
	}
	return b.Href != first
}

// way rates a button as a way to the form; 0: it is none.
func way(b browser.Button) int {
	if b.Cookie || b.Autofill || b.Disabled {
		return 0
	}
	n := 0
	switch {
	case ownFormRx.MatchString(b.Href):
		n = 60
	case withMailRx.MatchString(b.Text):
		return 20
	case notApplyRx.MatchString(b.Text):
		return 0
	case withoutAccountRx.MatchString(b.Text):
		n = 90
	case plainApplyRx.MatchString(b.Text):
		n = 60
	case applyRx.MatchString(b.Text):
		n = 30
	default:
		return 0
	}
	switch {
	case isMail(b):
		return 1
	case formURLRx.MatchString(b.Href):
		n += 10
	case b.Kind != "link":
		n += 5
	}
	return n
}

// follow uses a way: a click as a person would, and when that changes nothing (a layer above the button, a button that
// hides itself) the link's own target or the button's script. It returns the page the way led to.
func (e *Engine) follow(ctx context.Context, p *rod.Page, st *browser.State, b browser.Button) (*rod.Page, error) {
	eff, err := st.Click(b.ID, min(e.wait(), 5*time.Second)) //nolint:contextcheck // the page carries ctx
	if err != nil && !errors.Is(err, browser.ErrNotVisible) && !errors.Is(err, browser.ErrUnknownID) {
		return p, err
	}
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
		_ = p.Timeout(e.wait()).WaitLoad()
		return p, nil
	}
	if err != nil || !e.moved(p, st) {
		if webLink(b.Href) {
			if err := p.Navigate(b.Href); err != nil {
				return p, err
			}
		} else if st.Press(b.ID) == nil {
			e.moved(p, st)
		}
	}
	_ = p.Timeout(e.wait()).WaitLoad()
	return p, nil
}

// moved waits a moment for what a click opened and reports whether the page offers something new.
func (e *Engine) moved(p *rod.Page, before *browser.State) bool {
	was := ways(before)
	for deadline := e.clock().Add(min(e.wait(), 3*time.Second)); e.clock().Before(deadline); time.Sleep(lookEvery) {
		now, err := browser.Extract(p)
		if err != nil {
			continue // on its way to another page
		}
		if pageOf(now) != pageOf(before) || hasForm(now) || wall(now) || len(captcha(now)) > 0 || !slices.Equal(ways(now), was) {
			return true
		}
	}
	return false
}

func pageOf(st *browser.State) string { return st.Frames[0].URL }

func ways(st *browser.State) []string {
	var out []string
	for _, b := range st.Buttons() {
		if way(b) > 0 {
			out = append(out, wayKey(st, b))
		}
	}
	return out
}

func webLink(href string) bool {
	u, err := url.Parse(href)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// hasForm reports a page that shows an application form: it asks who the applicant is or takes a file, and has a button
// that sends or goes on. A search, a job alert, a sign-in, a box that only reads a CV and a page that only creates an
// account are none.
func hasForm(st *browser.State) bool {
	if signUp(st) {
		return false
	}
	fields := st.Fields()
	password := len(passwords(st)) > 0
	for _, f := range fields {
		file := f.Kind == "file"
		person := personRx.MatchString(f.Label) || strings.EqualFold(f.InputType, "email")
		if !file && (!person || password) || alertRx.MatchString(f.Label+" "+f.Section) {
			continue
		}
		together, people := 0, 0
		for _, o := range fields {
			if o.Form == f.Form {
				together++
				if personRx.MatchString(o.Label) {
					people++
				}
			}
		}
		sends, alert := false, false
		for _, b := range st.Buttons() {
			if b.Cookie || b.Autofill || b.Form != f.Form || b.Kind == "link" {
				continue
			}
			alert = alert || alertRx.MatchString(b.Text) || f.Form != "" && alertRx.MatchString(b.Section)
			sends = sends || b.Kind == "submit" || finalRx.MatchString(b.Text) || nextRx.MatchString(b.Text)
		}
		switch {
		case alert:
		case file && (people > 0 || sends):
			return true
		case !file && sends && (together >= 2 || firstStep(st, f)):
			return true
		case people >= 2:
			if _, ok := buttonBelow(st, f.Form); ok {
				return true
			}
		}
	}
	return false
}

// firstStep reports a form that begins with nothing but the e-mail address (JOIN).
func firstStep(st *browser.State, f browser.Field) bool {
	fr, err := st.FrameOf(f.ID)
	return err == nil && formURLRx.MatchString(fr.URL)
}

func pick(st *browser.State, ok func(browser.Button) bool) (browser.Button, bool) {
	for _, b := range st.Buttons() {
		if ok(b) {
			return b, true
		}
	}
	return browser.Button{}, false
}
