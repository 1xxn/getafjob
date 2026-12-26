// Package engine runs one application in the browser: prepare, extract, plan, execute and verify per form page,
// with a checkpoint after every step, until the final submit. The server keeps the state (ADR 0014): the engine
// asks it before the submit click and reports every outcome.
package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// Step of a run.
type Step string

// Steps.
const (
	StepPrepare Step = "prepare"
	StepExtract Step = "extract"
	StepPlan    Step = "plan"
	StepExecute Step = "execute"
	StepVerify  Step = "verify"
	StepSubmit  Step = "submit"
	StepAccount Step = "account" // the account page before the form, filled in
)

// Checkpoint is what the server keeps of a step: the page as data and a screenshot.
type Checkpoint struct {
	Page       int               `json:"page"` // form page of a multi-page flow, from 1
	Step       Step              `json:"step"`
	URL        string            `json:"url"`
	Fields     []browser.Field   `json:"fields,omitempty"`
	Filled     []executor.Filled `json:"filled,omitempty"`
	Effect     *browser.Effect   `json:"effect,omitempty"`
	Errors     []string          `json:"errors,omitempty"`
	Dialogs    []browser.Dialog  `json:"dialogs,omitempty"`
	Said       string            `json:"said,omitempty"` // the text of the page after the submit, once the form is gone
	Screenshot []byte            `json:"-"`
	At         time.Time         `json:"at"`
}

// Question is something only the user can answer (an unknown field, a CAPTCHA, a code).
type Question struct {
	Kind    string `json:"kind"` // field, captcha, security_code, confirm_link
	FieldID string `json:"field_id,omitempty"`
	Label   string `json:"label"`
	// Input is the field kind (checkbox, radio, select, date, file, text, ...) and Options its choices, so the user
	// answers with a matching control instead of free text (#158).
	Input   string   `json:"input,omitempty"`
	Options []string `json:"options,omitempty"`
	// What the form says about the field, for whoever answers.
	Hint      string `json:"hint,omitempty"`
	Section   string `json:"section,omitempty"`
	Required  bool   `json:"required,omitempty"`
	MaxLength int    `json:"max_length,omitempty"`
}

// PlainLabel is a field label without the example the extraction adds from the placeholder; the example alone when the
// field has no other text.
func PlainLabel(label string) string {
	name, example, ok := strings.Cut(label, "(placeholder:")
	if !ok {
		return strings.TrimSpace(label)
	}
	if name = strings.TrimSpace(strings.TrimRight(name, "| ")); name != "" {
		return name
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(example), ")"))
}

// FieldQuestion asks for the value of a form field.
func FieldQuestion(f browser.Field) Question {
	q := Question{Kind: "field", FieldID: f.ID, Label: cmp.Or(PlainLabel(f.Label), f.Name), Input: f.Kind, Hint: f.Hint, Section: f.Section,
		Required: f.Required, MaxLength: f.MaxLength}
	if f.Invalid && f.Error != "" && !strings.Contains(f.Hint, f.Error) {
		q.Hint = strings.TrimSpace(f.Error + " " + f.Hint)
	}
	for _, o := range f.Options {
		if l := strings.TrimSpace(o.Label); l != "" {
			q.Options = append(q.Options, l)
		}
	}
	return q
}

// OpenQuestion asks for a field the planner cannot fill: a one-time code has a kind of its own.
func OpenQuestion(f browser.Field) Question {
	q := FieldQuestion(f)
	if IsSecurityCode(f) {
		return Question{Kind: "security_code", FieldID: f.ID, Label: cmp.Or(f.Label, f.Name, "security_code")}
	}
	return q
}

// Coordinator is the server side of a run (through the gateway).
type Coordinator interface {
	Checkpoint(ctx context.Context, c Checkpoint) error
	// Ask hands the run to the user; the run stops and resumes later.
	Ask(ctx context.Context, qs []Question) error
	// BeginSubmit registers the submit; only a nil answer allows the click.
	BeginSubmit(ctx context.Context) error
	// Bounced reports that the form refused the submit and nothing was sent; BeginSubmit registers the next one.
	Bounced(ctx context.Context, reason string) error
	// Submitted reports a submit click with an effect; confirmed when the page confirms the application.
	Submitted(ctx context.Context, confirmed bool, effect browser.Effect) error
	// Unclear reports a submit click after which the page did not show whether the application was sent.
	Unclear(ctx context.Context, effect browser.Effect) error
	// Park stops the run for a human look.
	Park(ctx context.Context, reason string, screenshot []byte) error
}

// Planner decides the values for a form page; questions stop the run (no guessing).
type Planner interface {
	Plan(ctx context.Context, st *browser.State) (executor.Plan, []Question, error)
}

// Resolution is a value the server found for the question at Index.
type Resolution struct {
	Index      int
	ID, Answer string
}

// Resolver is optionally implemented by coordinators whose server can answer questions the planner leaves open.
type Resolver interface {
	Resolve(ctx context.Context, url string, qs []Question) ([]Resolution, error)
}

// Learner is optionally implemented by planners that take values found during the run.
type Learner interface {
	Learn(q Question, r Resolution)
}

// StationExpander is optionally implemented by planners that can trigger repeating station groups.
type StationExpander interface {
	NextStationButton(st *browser.State) (buttonID string, ok bool)
}

// Run outcomes besides errors.
var (
	ErrAsked  = errors.New("run handed to the user")
	ErrParked = errors.New("run parked")
	// ErrNeedsApproval is the coordinator's answer to BeginSubmit when the user approves the submit first.
	ErrNeedsApproval = errors.New("the submit waits for the user's approval")
)

// ParkApproval is the park reason of a run that filled everything and waits for the user's approval; the approval
// queues the application again.
const ParkApproval = "waiting for your approval"

// ParkAccount starts the park reason of a run that needs an account the user has not allowed or the site did not take;
// the host follows.
const ParkAccount = "account: an account is needed on "

// FormState says what a run found of the application form.
type FormState string

// Form states, as the server keeps them for the job.
const (
	FormRead    FormState = "read"    // the fields are known
	FormNone    FormState = "none"    // no form was found
	FormBlocked FormState = "blocked" // a check for humans stands in front of it or inside
	FormAccount FormState = "account" // only people with an account get to it
)

// FormReporter is optionally implemented by coordinators that keep what a form asks for later. Fields are all fields
// seen so far, without values.
type FormReporter interface {
	FormSeen(ctx context.Context, state FormState, page string, fields []browser.Field) error
}

func hostOf(st *browser.State) string {
	if len(st.Frames) == 0 {
		return ""
	}
	u, err := url.Parse(st.Frames[0].URL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// maxPages bounds a multi-page flow (hostile pages can loop), maxBounces the submits a form may refuse in one run.
const (
	maxPages   = 12
	maxBounces = 3
)

// Engine runs applications.
type Engine struct {
	Exec    *executor.Executor
	Planner Planner
	Coord   Coordinator
	Logger  *slog.Logger
	Wait    time.Duration // per click; 0: 8 s (submits load the next page)
	// FillBeforeAsk fills the known fields of a page before asking for the rest, so the user takes over a nearly
	// complete form (#196). Off for ATS that keep drafts of what is typed (candidate accounts), so a parked
	// application leaves no data with the employer.
	FillBeforeAsk bool
	// OnArrival is called with the first page the run fills: the form or the account page in front of it.
	OnArrival func(*browser.State)
	// Alive is called whenever the run gets on, so that its caller can tell a slow page from one that hangs.
	Alive     func()
	now       func() time.Time
	page      int                         // form page of the last Run; Run continues there after the user answers
	asked     string                      // kind of the question the last Run ended with; the user may have moved the page on
	bounces   int                         // submits the form refused
	stops     int                         // times a page did not go on to the next
	refused   map[string]bool             // fields whose value the form refused in the last submit, by fieldKey
	bad       map[string][]string         // values fields did not take, by fieldKey
	options   map[string][]browser.Option // what lists offered once they were open, by fieldKey
	shown     map[string]string           // what fields showed after filling, by fieldKey
	handed    bool                        // the user had the page: what stands in a field may be theirs
	current   *browser.Page               // the page the run is on; it changes with new tabs
	start     string                      // address Prepare began at
	again     bool                        // begin at start once more: the account works now
	login     *Login                      // the account with the site, once it was needed
	refusedIn bool                        // the site refused the sign-in once
	walls     int                         // steps through account pages
	form      []browser.Field             // fields seen so far, without values
}

// Page is the page the run is on.
func (e *Engine) Page() *browser.Page { return e.current }

// errBounced sends the loop back to the page after the form refused the submit.
var errBounced = errors.New("the form refused the submit")

// fieldKey names a field across extractions of the same page, whose IDs change.
func fieldKey(f browser.Field) string {
	return f.Kind + "|" + executor.Normalize(f.Section) + "|" + executor.Normalize(cmp.Or(f.Label, f.Name))
}

func (e *Engine) log() *slog.Logger {
	if e != nil && e.Logger != nil {
		return e.Logger
	}
	return slog.New(slog.DiscardHandler)
}

func parkReasonCode(reason string) string {
	switch {
	case reason == ParkApproval:
		return "approval"
	case strings.HasPrefix(reason, "fill:"):
		return "fill"
	case strings.HasPrefix(reason, ParkAccount):
		return "account"
	case strings.HasPrefix(reason, "next page:"):
		return "next_page"
	case strings.HasPrefix(reason, "submit:") || strings.HasPrefix(reason, "submit had no effect") || strings.HasPrefix(reason, "the form rejected"):
		return "submit"
	case strings.HasPrefix(reason, "no submit or next button") || strings.HasPrefix(reason, "unclear form button"):
		return "no_form_button"
	case strings.HasPrefix(reason, "no form"):
		return "no_form"
	default:
		return "other"
	}
}

func (e *Engine) wait() time.Duration {
	if e.Wait > 0 {
		return e.Wait
	}
	return 8 * time.Second
}

func (e *Engine) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

// finalRx names a button that sends the application, nextRx one that moves to the next form page. A form button
// that matches neither parks the run: a click whose effect is unclear must never bypass the submit register.
var finalRx = regexp.MustCompile(`(?i)\b(submit|send|apply|senden|bewerben|versturen|verzenden|solliciteren|envoyer|postuler|soumettre|enviar|invia|skicka|indsend|wyślij)\b|absenden|abschicken|einreichen`)

// confirmRx recognizes a confirmation page. "was not submitted" does not match: nothing may stand in between.
var confirmRx = regexp.MustCompile(`(?i)thank(s| you)( (so|very) much)? for (submitting )?(your )?appl(ying|ication)|` +
	`application (has been |have been |was |is )?(successfully )?(received|submitted|sent|complete)\b|` +
	`(we have|we've|we) (successfully )?received your (job )?application|successfully (applied|submitted)|` +
	`(vielen dank|danke|dankeschön|herzlichen dank) für (ihre|deine|die|eure) (online-?)?bewerbung|` +
	`bewerbung (wurde |ist |war )?(erfolgreich )?(bei uns )?(eingegangen|erhalten|versendet|verschickt|übermittelt|gesendet|abgeschickt|abgesendet)|` +
	`(wir haben|haben) (ihre|deine) (online-?)?bewerbung (erfolgreich )?erhalten`)

// Run fills the application on page p (already at the employer's form) and submits it.
func (e *Engine) Run(ctx context.Context, p *browser.Page) error {
	p = p.Context(ctx) // every browser call below runs under ctx
	e.current = p
	if e.again {
		var err error
		if p, err = e.behindTheWall(ctx, p); err != nil {
			return ended(err)
		}
	}
	dialogs := browser.GuardDialogs(p)
	defer func() { dialogs.Stop() }()
	for page := max(e.page, 1); page <= maxPages; page++ {
		e.page = page
		st, err := browser.Extract(p)
		if err != nil {
			return err
		}
		if e.dismissCookies(ctx, st) {
			if st, err = browser.Extract(p); err != nil {
				return err
			}
		}
		if se, ok := e.Planner.(StationExpander); ok {
			for range 10 {
				btnID, needMore := se.NextStationButton(st)
				if !needMore || btnID == "" {
					break
				}
				eff, err := st.Click(btnID, e.wait()) //nolint:contextcheck // the page carries ctx (bound in Run)
				if err != nil || !eff.Any() {
					break
				}
				p.Settle(e.wait())
				time.Sleep(150 * time.Millisecond)
				newSt, err := browser.Extract(p)
				if err != nil {
					break
				}
				st = newSt
			}
		}
		e.log().InfoContext(ctx, "run step", "step", StepExtract, "page", page, "fields", len(st.Fields()), "buttons", len(st.Buttons()))
		if err := e.checkpoint(ctx, p, page, StepExtract, st, nil, nil, dialogs); err != nil {
			return err
		}
		if e.asked != "" {
			check := e.asked == "captcha"
			e.asked, e.handed, e.bad = "", true, nil
			if sent, confirmed := e.sentMeanwhile(p, st, check); sent {
				return e.Coord.Submitted(ctx, confirmed, browser.Effect{})
			}
		}
		if qs := captcha(st); len(qs) > 0 && len(st.Fields()) == 0 { // a check in front of the form
			return e.askCheck(ctx, qs)
		}
		if accountWall(st) {
			err := e.enter(ctx, p, st)
			if err == nil {
				dialogs.Stop()
				if p, err = e.behindTheWall(ctx, p); err == nil {
					dialogs = browser.GuardDialogs(p)
					page--
					continue
				}
			} else if errors.Is(err, ErrSignIn) {
				err = e.parkAccount(ctx, p, st)
			}
			return ended(err)
		}
		st, plan, qs, err := e.fillPage(ctx, p, page, st, dialogs)
		if err != nil {
			return err
		}
		if len(qs) > 0 {
			return e.ask(ctx, qs)
		}
		if st, err = e.passwordInForm(ctx, st, plan); errors.Is(err, ErrSignIn) {
			return e.parkAccount(ctx, p, st)
		} else if err != nil {
			return err
		}
		// The CAPTCHA comes last: everything else is filled in, and its token is only good for a short time.
		if qs := e.humanCheck(p, st); len(qs) > 0 {
			return e.askCheck(ctx, qs)
		}
		btn, final, err := formButton(st, plan)
		if err != nil {
			return e.park(ctx, p, err.Error())
		}
		if final {
			if err := e.submit(ctx, p, page, st, btn, dialogs); !errors.Is(err, errBounced) {
				return err
			}
			page-- // the same page again, with what the form said about it
			continue
		}
		eff, err := st.Click(btn.ID, e.wait()) //nolint:contextcheck // the page carries ctx (bound in Run)
		if err != nil {
			return err
		}
		stuck, moved := e.stuck(p, st, btn, eff)
		if stuck {
			page-- // the same page again: the form wants a field it did not mark
			continue
		}
		if !moved || len(eff.Invalid) > 0 {
			return e.park(ctx, p, fmt.Sprintf("next page: %q did not move on (invalid %v)", btn.Text, eff.Invalid))
		}
		if err := e.checkpoint(ctx, p, page, StepVerify, st, nil, &eff, dialogs); err != nil {
			return err
		}
		p.Settle(e.wait())
		time.Sleep(150 * time.Millisecond)
	}
	return e.park(ctx, p, fmt.Sprintf("more than %d form pages", maxPages))
}

// behindTheWall looks for the form again after an account page; without one the run stops there.
func (e *Engine) behindTheWall(ctx context.Context, p *browser.Page) (*browser.Page, error) {
	p, err := e.Prepare(ctx, p)
	switch {
	case errors.Is(err, ErrSignIn), errors.Is(err, ErrNoForm), errors.Is(err, ErrEmailApply):
		return p, e.park(ctx, p, ParkAccount+hostOfPage(p))
	}
	return p, err
}

// ended is what a run reports: an application that went out with the sign-up is sent.
func ended(err error) error {
	if errors.Is(err, ErrSent) {
		return nil
	}
	return err
}

func hostOfPage(p *browser.Page) string {
	if info, err := p.Info(); err == nil {
		if u, err := url.Parse(info.URL); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	return "the site"
}

// stuck waits for what follows a next button: another step, or what the page misses. It reports whether the page stayed
// and names fields, which are asked for then; moved is false when nothing happened at all.
func (e *Engine) stuck(p *browser.Page, before *browser.State, btn browser.Button, eff browser.Effect) (stuck, moved bool) {
	if eff.Navigated {
		return false, true
	}
	for deadline := e.clock().Add(e.wait()); e.clock().Before(deadline); {
		time.Sleep(lookEvery)
		after, err := browser.Extract(p)
		if err != nil {
			continue // on its way
		}
		if pageOf(after) != pageOf(before) || newFields(before, after) || newFields(after, before) || !formThere(after, btn) {
			return false, true
		}
		if e.refusal(before, after, btn, stoppedFields(before, eff)); len(e.refused) > 0 {
			if e.stops++; e.stops > maxBounces {
				e.refused = nil
				return false, false
			}
			return true, false
		}
	}
	return false, false
}

// stoppedFields are the fields the browser's own validation rejected, by fieldKey.
func stoppedFields(st *browser.State, eff browser.Effect) map[string]string {
	out := map[string]string{}
	for _, id := range eff.Invalid {
		for _, f := range st.Fields() {
			if id != "" && (id == f.ID || id == f.Name) {
				out[fieldKey(f)] = cmp.Or(f.Label, f.Name, f.Kind)
			}
		}
	}
	return out
}

// maxRounds bounds how often a page is planned again because filling it showed something new.
const maxRounds = 5

// fillPage plans and fills a form page until nothing new turns up: answers can show further fields, and a list is only
// known once it is open. No field stops the others. One that does not take its value stays empty when it is optional;
// a required one goes back to the planner and the server with what it offers, then to the user. It returns the filled
// page and the questions that are left.
func (e *Engine) fillPage(ctx context.Context, p *browser.Page, page int, st *browser.State, dialogs *browser.Dialogs) (
	*browser.State, executor.Plan, []Question, error,
) {
	for round := 1; ; round++ {
		e.addOptions(st)
		if hasForm(st) {
			e.seen(ctx, FormRead, st)
		}
		plan, qs, err := e.plan(ctx, st)
		if err != nil {
			return st, plan, nil, err
		}
		if round < maxRounds && e.readOptions(st, qs) {
			if st, err = st.Refresh(); err != nil {
				return st, plan, nil, err
			}
			continue // the choices may already say enough to answer
		}
		if len(qs) > 0 && (!e.FillBeforeAsk || len(plan.Values) == 0) {
			return st, plan, qs, nil
		}
		if err := e.checkpoint(ctx, p, page, StepPlan, st, nil, nil, dialogs); err != nil {
			return st, plan, nil, err
		}
		e.Exec.Alive = e.alive
		next, filled, err := e.Exec.Fill(st, plan)
		var failed executor.Failures
		if err != nil && !errors.As(err, &failed) {
			e.log().WarnContext(ctx, "run step failed", "step", StepExecute, "page", page)
			return st, plan, nil, e.park(ctx, p, fmt.Sprintf("fill: %v", err))
		}
		e.log().InfoContext(ctx, "run step", "step", StepExecute, "page", page, "filled_count", len(filled), "failed_count", len(failed))
		if err := e.checkpoint(ctx, p, page, StepExecute, next, filled, nil, dialogs); err != nil {
			return st, plan, nil, err
		}
		more := e.remember(st, next, filled, failed) || newFields(st, next)
		st = next
		if !more {
			return st, plan, qs, nil
		}
		if round >= maxRounds {
			for _, x := range failed {
				if f, ok := st.Field(x.Value.FieldID); ok && f.Required && !asks(qs, f.ID) {
					qs = append(qs, OpenQuestion(f))
				}
			}
			return st, plan, qs, nil
		}
	}
}

// remember keeps what filling a page showed and reports whether it has to be planned again.
func (e *Engine) remember(before, after *browser.State, filled []executor.Filled, failed executor.Failures) bool {
	if e.shown == nil {
		e.shown = map[string]string{}
	}
	again := false
	for _, x := range filled {
		f, ok := after.Field(x.FieldID)
		if !ok {
			continue
		}
		e.shown[fieldKey(f)] = f.Value
		if x.Value.Text != "" && f.Value == "" && x.Shown != "" && len(x.Value.Files) == 0 { // the page took it away again
			e.markBad(fieldKey(f), valueText(x.Value))
			again = true
		}
	}
	for _, x := range failed {
		f, ok := before.Field(x.Value.FieldID)
		if !ok {
			continue
		}
		k := fieldKey(f)
		if len(x.Options) > 0 && len(f.Options) == 0 && len(e.options[k]) == 0 {
			e.keepOptions(k, x.Options) // the planner may know another word for the value
		} else {
			e.markBad(k, valueText(x.Value))
		}
		again = true
	}
	return again
}

func (e *Engine) markBad(key, value string) {
	if e.bad == nil {
		e.bad = map[string][]string{}
	}
	e.bad[key] = append(e.bad[key], value)
}

func (e *Engine) keepOptions(key string, labels []string) {
	if e.options == nil {
		e.options = map[string][]browser.Option{}
	}
	opts := make([]browser.Option, len(labels))
	for i, l := range labels {
		opts[i].Label = l
	}
	e.options[key] = opts
}

// addOptions completes the lists of a page with what they offered when they were open.
func (e *Engine) addOptions(st *browser.State) {
	for _, fr := range st.Frames {
		for i, f := range fr.Fields {
			if f.Kind == "combobox" && len(f.Options) == 0 {
				fr.Fields[i].Options = e.options[fieldKey(f)]
			}
		}
	}
}

// readOptions opens the lists that are asked about, once each, and reports whether one had something to offer.
func (e *Engine) readOptions(st *browser.State, qs []Question) bool {
	if e.Exec == nil {
		return false
	}
	found := false
	for _, q := range qs {
		f, ok := st.Field(q.FieldID)
		if !ok || f.Kind != "combobox" || len(f.Options) > 0 {
			continue
		}
		if _, known := e.options[fieldKey(f)]; known {
			continue
		}
		labels := e.Exec.Options(st, f.ID)
		e.keepOptions(fieldKey(f), labels)
		found = found || len(labels) > 0
	}
	return found
}

// newFields reports whether a page has fields that were not there before.
func newFields(before, after *browser.State) bool {
	old := map[string]bool{}
	for _, f := range before.Fields() {
		old[fieldKey(f)] = true
	}
	return slices.ContainsFunc(after.Fields(), func(f browser.Field) bool { return !old[fieldKey(f)] })
}

func asks(qs []Question, id string) bool {
	return slices.ContainsFunc(qs, func(q Question) bool { return q.FieldID == id })
}

// addQuestion asks for a field the form does not go on without, whatever its marks say; a row of boxes for one code is
// asked once.
func addQuestion(qs []Question, f browser.Field) []Question {
	q := OpenQuestion(f)
	if q.Kind == "security_code" && slices.ContainsFunc(qs, func(o Question) bool { return o.Kind == q.Kind }) {
		return qs
	}
	q.Required = true
	return append(qs, q)
}

func valueText(v executor.Value) string {
	return strings.Join(append(append([]string{v.Text}, v.Options...), v.Files...), "\x00")
}

// plan asks the planner and, for what it leaves open, the server. Values a field did not take are not tried again. A
// value of ours the form refused after the submit goes straight to the user with the form's own message.
func (e *Engine) plan(ctx context.Context, st *browser.State) (executor.Plan, []Question, error) {
	refused := e.refused
	e.refused = nil
	tried := map[string]bool{} // refused fields we had a value for
	var mine []Question
	for first := true; ; first = false {
		plan, qs, err := e.Planner.Plan(ctx, st)
		if err != nil {
			return plan, qs, err
		}
		human := func(id string) bool { f, ok := st.Field(id); return ok && isCheckField(f) } // asked last, as a check
		plan.Values = slices.DeleteFunc(plan.Values, func(v executor.Value) bool { return human(v.FieldID) })
		qs = slices.DeleteFunc(qs, func(q Question) bool { return human(q.FieldID) })
		has := map[string]bool{}
		plan.Values = slices.DeleteFunc(plan.Values, func(v executor.Value) bool {
			f, ok := st.Field(v.FieldID)
			if !ok {
				return false // a toggle button
			}
			k := fieldKey(f)
			switch {
			case first && refused[k] && !e.keep(f, v):
				tried[k] = true
				mine = addQuestion(mine, f)
				return true
			case tried[k], slices.Contains(e.bad[k], valueText(v)):
				return true
			case IsSecurityCode(f) && v.Source != "input": // never a stored one
				return true
			case e.keep(f, v):
				has[f.ID] = true
				return true
			}
			has[f.ID] = true
			return false
		})
		qs = slices.DeleteFunc(qs, func(q Question) bool {
			f, ok := st.Field(q.FieldID)
			return ok && (tried[fieldKey(f)] || e.handed && !f.Invalid && strings.TrimSpace(f.Value) != "" && !refused[fieldKey(f)])
		})
		for _, f := range st.Fields() {
			k := fieldKey(f)
			if has[f.ID] || tried[k] || asks(qs, f.ID) || !refused[k] && (!f.Required && !IsSecurityCode(f) || len(e.bad[k]) == 0) {
				continue
			}
			qs = addQuestion(qs, f)
		}
		if first && e.resolve(ctx, st, qs) {
			continue
		}
		return plan, append(qs, mine...), nil
	}
}

// keep reports a field the user changed while they had the page: their text stays.
func (e *Engine) keep(f browser.Field, v executor.Value) bool {
	was, filled := e.shown[fieldKey(f)]
	now := strings.TrimSpace(f.Value)
	return e.handed && filled && now != "" && !f.Invalid && now != strings.TrimSpace(was) && now != strings.TrimSpace(v.Text) &&
		(f.Kind == "text" || f.Kind == "textarea" || f.Kind == "date" || f.Kind == "select")
}

// resolve lets the server answer the open field questions and reports whether the planner learned something. A
// server that cannot answer right now is no reason to stop: the user gets the questions.
func (e *Engine) resolve(ctx context.Context, st *browser.State, qs []Question) bool {
	rv, ok := e.Coord.(Resolver)
	ln, learns := e.Planner.(Learner)
	if !ok || !learns {
		return false
	}
	var open []Question
	for _, q := range qs {
		if q.Kind == "field" {
			open = append(open, q)
		}
	}
	if len(open) == 0 {
		return false
	}
	url := ""
	if len(st.Frames) > 0 {
		url = st.Frames[0].URL
	}
	found, err := rv.Resolve(ctx, url, open)
	if err != nil {
		e.log().WarnContext(ctx, "resolve failed", "questions", len(open), "err", err)
	}
	learned := 0
	for _, r := range found {
		if r.Index >= 0 && r.Index < len(open) && r.ID != "" && r.Answer != "" {
			ln.Learn(open[r.Index], r)
			learned++
		}
	}
	e.log().InfoContext(ctx, "run step", "step", "resolve", "questions", len(open), "resolved", learned)
	return learned > 0
}

// formButton picks the button that continues the form the plan filled: a submit button inside that form. A
// button of the same name elsewhere (page headers) never counts. When the page has no <form> around its fields
// (e.g. Ashby or Workday), non-cookie, non-autofill buttons on the page are eligible.
func formButton(st *browser.State, plan executor.Plan) (browser.Button, bool, error) {
	form := ""
	for _, v := range plan.Values {
		if f, ok := st.Field(v.FieldID); ok && f.Form != "" {
			form = f.Form
			break
		}
	}
	if form == "" {
		for _, f := range st.Fields() {
			if f.Form != "" {
				form = f.Form
				break
			}
		}
	}
	var candidates []browser.Button
	for _, b := range st.Buttons() {
		if b.Disabled || b.Cookie || b.Autofill || (form != "" && b.Form != form) {
			continue
		}
		if b.Kind == "submit" || (b.Kind == "button" && (finalRx.MatchString(b.Text) || nextRx.MatchString(b.Text))) {
			candidates = append(candidates, b)
		}
	}
	if b, ok := buttonBelow(st, form); ok && len(candidates) == 0 {
		candidates = append(candidates, b)
	}
	if len(candidates) == 0 {
		return browser.Button{}, false, errors.New("no submit or next button inside the form")
	}
	for _, b := range candidates {
		if finalRx.MatchString(b.Text) {
			return b, true, nil
		}
	}
	for _, b := range candidates {
		if nextRx.MatchString(b.Text) {
			return b, false, nil
		}
	}
	return browser.Button{}, false, fmt.Errorf("unclear form button %q: neither send nor next", candidates[0].Text)
}

// buttonBelow is the button that takes a form further from outside its <form> (Prescreen puts it below): the last one of
// the frame that belongs to no form and says so, if the form has no submit button of its own. It may still be disabled.
func buttonBelow(st *browser.State, form string) (below browser.Button, ok bool) {
	if form == "" {
		return below, false
	}
	frame, _, _ := strings.Cut(form, ":")
	for _, b := range st.Buttons() {
		if b.Cookie || b.Autofill || b.Kind == "link" {
			continue
		}
		if b.Form == form && b.Kind == "submit" {
			return browser.Button{}, false
		}
		if b.Form == "" && strings.HasPrefix(b.ID, frame+"-") && !notApplyRx.MatchString(b.Text) && (finalRx.MatchString(b.Text) || nextRx.MatchString(b.Text)) {
			below, ok = b, true
		}
	}
	return below, ok
}

var nextRx = regexp.MustCompile(`(?i)\b(next|continue|review|proceed|volgende|suivant|siguiente|avanti|dalej)\b|\bweiter( |$|\W)|fortfahren|überprüfen|ueberpruefen|vorschau|nächste[rn]? (schritt|seite)|nästa|næste`)

// submit is the only path to the final click: register first, then click, then report.
func (e *Engine) submit(ctx context.Context, p *browser.Page, page int, st *browser.State, btn browser.Button,
	dialogs *browser.Dialogs,
) error {
	if err := e.checkpoint(ctx, p, page, StepSubmit, st, nil, nil, dialogs); err != nil {
		return err
	}
	e.log().InfoContext(ctx, "run step", "step", StepSubmit, "page", page)
	if err := e.Coord.BeginSubmit(ctx); err != nil {
		switch { // nothing was clicked
		case errors.Is(err, ErrNeedsApproval):
			return e.park(ctx, p, ParkApproval)
		case errors.Is(err, ErrParked):
			return ErrParked
		}
		return fmt.Errorf("submit not registered, no click: %w", err)
	}
	eff, err := st.Submit(btn.ID, e.wait()) //nolint:contextcheck // the page carries ctx (bound in Run)
	var ne *browser.NoEffectError
	if errors.As(err, &ne) {
		e.log().WarnContext(ctx, "run parked", "step", "park", "reason_code", "submit")
		_ = e.Coord.Park(ctx, "submit had no effect after one retry", ne.Screenshot)
		return ErrParked
	}
	if err != nil {
		return err // the server turns a submit that never reports into submit_unknown
	}
	stopped := stoppedFields(st, eff)
	after, res, detail := e.settle(p, st, btn, stopped, len(eff.Invalid) > 0)
	e.log().InfoContext(ctx, "run step", "step", StepVerify, "page", page, "result", res,
		"navigated", eff.Navigated, "dom_changed", eff.DOM, "request", eff.Request, "invalid_count", len(eff.Invalid))
	_ = e.checkpoint(ctx, p, page, StepVerify, after, nil, &eff, dialogs)
	switch res {
	case resultRefused:
		for _, f := range st.Fields() { // a one-time code is good for one try
			if v := strings.TrimSpace(f.Value); IsSecurityCode(f) && v != "" {
				e.markBad(fieldKey(f), v)
			}
		}
		if err := e.Coord.Bounced(ctx, detail); err != nil {
			return err
		}
		if e.bounces++; e.bounces >= maxBounces || len(e.refused) == 0 && len(securityCode(after)) == 0 && len(captcha(after)) == 0 {
			return e.park(ctx, p, "the form rejected the submit: "+detail) // nothing anyone could answer
		}
		return errBounced
	case resultUnclear:
		return e.Coord.Unclear(ctx, eff)
	default:
		return e.Coord.Submitted(ctx, res == resultConfirmed, eff)
	}
}

// sentMeanwhile reports whether the application went out while the user had the page: they pressed the button
// themselves, or the CAPTCHA they solved after our click sent the form, which takes a moment. Without a confirmation
// the form must be gone after a submit of ours.
func (e *Engine) sentMeanwhile(p *browser.Page, st *browser.State, check bool) (sent, confirmed bool) {
	if confirmation(st) {
		return true, true
	}
	if e.bounces == 0 || !check && len(st.Fields()) > 0 {
		return false, false
	}
	gone := len(st.Fields()) == 0
	for deadline := e.clock().Add(e.wait()); e.clock().Before(deadline); {
		time.Sleep(250 * time.Millisecond)
		now, err := browser.Extract(p)
		if err != nil {
			continue // the page is changing
		}
		if confirmation(now) {
			return true, true
		}
		gone = len(now.Fields()) == 0
	}
	return gone, false
}

// Cleared looks whether a page still wants what the user was asked for. It returns "" while it does, else a mark of what the
// page shows, which stays the same while nobody types.
func (e *Engine) Cleared(p *browser.Page) (string, error) {
	st, err := browser.Extract(p)
	if err != nil {
		return "", err
	}
	if confirmation(st) {
		return "sent", nil
	}
	if len(captcha(st)) > 0 || len(securityCode(st)) > 0 {
		return "", nil
	}
	mark := pageOf(st)
	for _, f := range st.Fields() {
		mark += "\x00" + f.Value
	}
	return mark, nil
}

// Results of a submit click with an effect.
type result string

const (
	resultConfirmed result = "confirmed" // the page confirms the application
	resultSent      result = "sent"      // the form is gone, without a confirmation text
	resultRefused   result = "refused"   // the form is still there and says what is wrong or wants a code
	resultUnclear   result = "unclear"   // the form is still there and says nothing
)

// settle watches the page after the submit click until it confirms the application or the wait is over. A form that
// marks fields as wrong, asks for a code or shows a CAPTCHA has not taken the application: these checks run before
// the server accepts it. Only what the page shows after the click counts.
func (e *Engine) settle(p *browser.Page, before *browser.State, btn browser.Button, stopped map[string]string, native bool) (*browser.State, result, string) {
	var after *browser.State
	deadline := e.clock().Add(e.wait())
	for first := true; first || e.clock().Before(deadline); first = false {
		st, err := browser.Extract(p)
		if err == nil {
			after = st
			if confirmation(st) {
				return after, resultConfirmed, ""
			}
			if refusal := e.refusal(before, st, btn, stopped); refusal != "" {
				return after, resultRefused, refusal
			}
			if native && formThere(st, btn) {
				return after, resultRefused, "a field it did not name"
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	switch {
	case after == nil:
		return after, resultUnclear, ""
	case formThere(after, btn):
		return after, resultUnclear, ""
	}
	return after, resultSent, ""
}

// refusal says why the form in st did not take the submit, "" if it does not show that. The fields it marks as
// wrong are remembered for the next plan; stopped are those the browser's own validation rejected. A message that
// appeared with the click counts too, for the empty fields it names.
func (e *Engine) refusal(before, st *browser.State, btn browser.Button, stopped map[string]string) string {
	if !formThere(st, btn) {
		return ""
	}
	if len(securityCode(st)) > 0 {
		return "it asks for a code"
	}
	if len(captcha(st)) > 0 {
		return "it asks for a check that you are human"
	}
	refused := map[string]bool{}
	var labels []string
	message := strings.Join(newErrors(before, st), " ")
	for _, f := range st.Fields() {
		if _, ok := stopped[fieldKey(f)]; ok || f.Invalid || strings.TrimSpace(f.Value) == "" && names(message, f) {
			refused[fieldKey(f)] = true
			labels = append(labels, cmp.Or(f.Label, f.Name, f.Kind))
		}
	}
	if len(labels) == 0 {
		return message
	}
	e.refused = refused
	return strings.Join(labels[:min(len(labels), 10)], ", ")
}

// refusalRx finds messages that say something is missing or wrong. They free the form for another submit, so vague
// ones ("please check your mail") do not count: better an unclear submit than a second one.
var refusalRx = regexp.MustCompile(`(?i)\b(error|required|missing|invalid|incorrect|failed|not valid|try again|must (be|not|have|contain|select|enter|upload|accept|agree))\b|` +
	`\bplease (enter|fill|select|choose|upload|attach|provide|complete|correct|accept|agree|tick|specify|add|answer)\b|` +
	`\b(not|n't) (been )?(sent|submitted)\b|\b(fehler\w*|erforderlich|pflichtfeld\w*|fehlt|fehlen|ungültig\w*|fehlgeschlagen|erneut versuchen)\b|` +
	`\bbitte .*(ausfüllen|auswählen|wählen|hochladen|eingeben|angeben|akzeptieren|bestätigen|zustimmen|korrigieren)\b|` +
	`\bnicht (gesendet|übermittelt|abgeschickt)\b`)

// takenRx finds messages that say the application arrived, whatever else they ask for.
var takenRx = regexp.MustCompile(`(?i)\bthank(s| you)\b|\bsuccess(ful(ly)?)?\b|\b(has|have) been (received|submitted|sent)\b|\b(danke|vielen dank|erfolgreich|eingegangen|erhalten)\b`)

// newErrors are the messages of the page that were not there before the click and say something is wrong.
func newErrors(before, after *browser.State) []string {
	old := map[string]bool{}
	for _, f := range before.Frames {
		for _, m := range f.Errors {
			old[m] = true
		}
	}
	var out []string
	for _, f := range after.Frames {
		for _, m := range f.Errors {
			if !old[m] && refusalRx.MatchString(m) && !takenRx.MatchString(m) {
				out = append(out, m)
			}
		}
	}
	return out
}

// names reports whether a message is about the field: it contains one of the words of a short label.
func names(message string, f browser.Field) bool {
	msg := " " + executor.Normalize(message) + " "
	for _, w := range strings.FieldsFunc(executor.Normalize(f.Label), func(r rune) bool { return r == ' ' || r == '/' }) {
		if len(w) >= 4 && len(f.Label) <= 60 && strings.Contains(msg, " "+w+" ") {
			return true
		}
	}
	return false
}

// formThere reports whether the page still shows the form the button belongs to.
func formThere(st *browser.State, btn browser.Button) bool {
	for _, b := range st.Buttons() {
		if !b.Cookie && b.Text == btn.Text && b.Kind == btn.Kind {
			return len(st.Fields()) > 0
		}
	}
	return false
}

// confirmation reports a page that confirms the application in any frame.
func confirmation(st *browser.State) bool {
	for _, f := range st.Frames {
		text := strings.Join(append(f.Headings, f.Text, f.Title), " ")
		if confirmRx.MatchString(text) || strings.Contains(strings.ToLower(f.URL), "confirmation") ||
			strings.Contains(strings.ToLower(f.URL), "thank") {
			return true
		}
	}
	return false
}

// humanCheck returns a CAPTCHA the user has to solve on a filled page. Many check by themselves within seconds, so it
// waits for the token before it asks.
func (e *Engine) humanCheck(p *browser.Page, st *browser.State) []Question {
	qs := captcha(st)
	for deadline := e.clock().Add(e.wait()); len(qs) > 0 && e.clock().Before(deadline); {
		time.Sleep(300 * time.Millisecond)
		now, err := browser.Extract(p)
		if err != nil {
			break
		}
		qs = captcha(now)
	}
	return qs
}

// captcha returns a CAPTCHA that shows the user something to solve and has no token yet. A script that only watches
// in the background is none: it says after the submit whether it wants more.
func captcha(st *browser.State) []Question {
	for _, f := range st.Fields() {
		if isCheckField(f) && strings.TrimSpace(f.Value) == "" {
			return []Question{{Kind: "captcha", FieldID: f.ID, Label: PlainLabel(f.Label)}}
		}
	}
	for _, f := range st.Frames {
		if f.CaptchaToken {
			return nil
		}
	}
	for _, f := range st.Frames {
		for _, c := range f.Captcha {
			if c.Visible {
				return []Question{{Kind: "captcha", Label: cmp.Or(c.Src, c.Cls, "captcha")}}
			}
		}
	}
	if gate(st) {
		return []Question{{Kind: "captcha", Label: "captcha"}}
	}
	return nil
}

var gateRx = regexp.MustCompile(`(?i)(confirm|verify|make sure|check)(ing)? (that )?(you are|you're|if you are) (a )?(not a (ro)?bot|human)|verify(ing)? you are human|checking your browser|(ob|dass) sie (ein mensch|kein (ro)?bot) sind`)

// gate reports a page that lets only people through and shows nothing of the site yet.
func gate(st *browser.State) bool {
	top := st.Frames[0]
	return len(top.Text) < 1500 && len(st.Fields()) <= 1 && gateRx.MatchString(strings.Join(append(top.Headings, top.Title), " | "))
}

// checkFieldRx names a field for the letters of a picture.
var checkFieldRx = regexp.MustCompile(`(?i)captcha|abgebildete[nr]?\b.{0,20}(zeichen|buchstaben|code|text)|(zeichen|buchstaben|code|text) (aus|in|auf) dem bild|(characters|letters|text|code) (shown |you see )?(in|from) the (image|picture)`)

// isCheckField reports a text field that proves a human typed it.
func isCheckField(f browser.Field) bool {
	return f.Kind == "text" && checkFieldRx.MatchString(f.Label+" "+f.Name+" "+f.HTMLID)
}

var securityCodeRx = regexp.MustCompile(`(?i)security[_ -]?code|verification[_ -]?code|confirmation[_ -]?code|` +
	`security[_ -]?input|sicherheitscode|best[aä]tigungscode|verifizierungscode|einmalcode|\botp\b|one[- ]time[- ]?(password|code)|passcode`)

// IsSecurityCode reports whether f is a one-time e-mail or SMS verification code field, which must always go to
// the human and is never answered from the answer bank or profile rules.
func IsSecurityCode(f browser.Field) bool {
	if strings.EqualFold(strings.TrimSpace(f.Autocomplete), "one-time-code") {
		return true
	}
	return securityCodeRx.MatchString(f.Label + " " + f.Name + " " + f.HTMLID + " " + f.Hint)
}

func securityCode(st *browser.State) []Question {
	var qs []Question
	for _, f := range st.Fields() {
		if IsSecurityCode(f) && strings.TrimSpace(f.Value) == "" {
			qs = append(qs, Question{
				Kind:    "security_code",
				FieldID: f.ID,
				Label:   cmp.Or(f.Label, f.Name, "security_code"),
			})
		}
	}
	return qs
}

func (e *Engine) alive() {
	if e.Alive != nil {
		e.Alive()
	}
}

// seen tells the server what the form asks, whenever there is something new. What was typed never leaves with it.
func (e *Engine) seen(ctx context.Context, state FormState, st *browser.State) {
	r, ok := e.Coord.(FormReporter)
	if !ok {
		return
	}
	page, added := "", state != FormRead
	if st != nil {
		page = pageOf(st)
		for _, f := range st.Fields() {
			k := fieldKey(f)
			if f.Kind == "password" || isCheckField(f) || IsSecurityCode(f) || slices.ContainsFunc(e.form, func(o browser.Field) bool { return fieldKey(o) == k }) {
				continue
			}
			f.Value, f.Error, f.Invalid = "", "", false
			f.Options = slices.Clone(f.Options)
			for i := range f.Options {
				f.Options[i].Checked = false
			}
			e.form, added = append(e.form, f), true
		}
	}
	if !added {
		return
	}
	if err := r.FormSeen(ctx, state, page, e.form); err != nil {
		e.log().WarnContext(ctx, "form not reported", "err", err)
	}
}

// askCheck hands a check for humans to the user.
func (e *Engine) askCheck(ctx context.Context, qs []Question) error {
	e.seen(ctx, FormBlocked, nil)
	return e.ask(ctx, qs)
}

func (e *Engine) ask(ctx context.Context, qs []Question) error {
	e.log().InfoContext(ctx, "run step", "step", "ask", "questions", len(qs))
	if err := e.Coord.Ask(ctx, qs); err != nil {
		return err
	}
	e.asked = "field"
	if len(qs) > 0 {
		e.asked = qs[0].Kind
	}
	return ErrAsked
}

func (e *Engine) park(ctx context.Context, p *browser.Page, reason string) error {
	var shot []byte
	if p != nil {
		shot = browser.Shot(p)
	}
	e.log().InfoContext(ctx, "run parked", "step", "park", "reason_code", parkReasonCode(reason))
	if err := e.Coord.Park(ctx, reason, shot); err != nil {
		return err
	}
	return ErrParked
}

// said is the beginning of what a page says.
func said(st *browser.State) string {
	var parts []string
	for _, f := range st.Frames {
		if t := strings.TrimSpace(f.Text); t != "" {
			parts = append(parts, t)
		}
	}
	r := []rune(strings.Join(strings.Fields(strings.Join(parts, " ")), " "))
	return string(r[:min(len(r), 600)])
}

func (e *Engine) checkpoint(ctx context.Context, p *browser.Page, page int, step Step, st *browser.State,
	filled []executor.Filled, eff *browser.Effect, dialogs *browser.Dialogs,
) error {
	e.alive()
	c := Checkpoint{Page: page, Step: step, Filled: filled, Effect: eff, Dialogs: dialogs.Seen(), At: e.clock()}
	if st != nil {
		c.Fields = st.Fields()
		for _, f := range st.Frames {
			c.Errors = append(c.Errors, f.Errors...)
		}
		c.URL = st.Frames[0].URL
		if step == StepVerify && len(c.Fields) == 0 {
			c.Said = said(st)
		}
	}
	c.Screenshot = browser.Shot(p)
	return e.Coord.Checkpoint(ctx, c)
}
