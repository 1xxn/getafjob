package application

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Level is the mode of a user's autopilot.
type Level string

// Levels.
const (
	// LevelSuggest is off: getafjob finds and ranks jobs, the user starts each application (default).
	LevelSuggest Level = "suggest"
	// LevelApprove finds jobs, fills in the applications and lets the user check each one before it goes out.
	LevelApprove Level = "approve"
	// LevelAutonomous finds, fills in and sends; only what the rule does not clear goes to the user first.
	LevelAutonomous Level = "autonomous"
)

// MandateVersion names the text of the mandate the user agrees to; change it with the text.
const MandateVersion = "2026-12-25"

// RunnerChoice is where a user wants their applications to be executed (ADR 0007, #40).
type RunnerChoice string

// Runner choices.
const (
	RunnerServer     RunnerChoice = "server"
	RunnerHomeRunner RunnerChoice = "home_runner"
	RunnerExtension  RunnerChoice = "extension"
)

// Settings are a user's autonomy settings.
type Settings struct {
	Level                    Level
	MinScore                 int          // the match score a job needs before the autopilot applies
	DailyLimit               int          // applications per 24 hours the autopilot sends at most
	RunnerChoice             RunnerChoice // server, home_runner, or extension
	EasyApplyEnabled         bool         // opt-in to Easy Apply for portals (#43)
	EasyApplyTermsAcceptedAt *time.Time   // when the user accepted terms of use and ban risk
	// Mandate is when the user allowed getafjob to act for them in a form: accept the consents an application
	// requires (never marketing) and confirm that their data is true. Without it these questions go to the user.
	Mandate *time.Time
	// Paused is when the user paused the autopilot; it then starts nothing the user did not ask for. Nil: running.
	// PausedUntil ends the pause on its own; a pause that is over reads as none. Nil: until the user resumes it.
	Paused, PausedUntil *time.Time
	// Assist is when the user allowed the language model to answer questions from their profile. Nil: nothing goes to it.
	Assist *time.Time
	// Accounts: getafjob may create an account with an employer's site where a form wants one, and sign in to it later.
	// Without it such applications wait (StopAccount).
	Accounts bool
	// FirstLook is how many applications the user still wants to look at before getafjob sends on its own
	// (LevelAutonomous). Every one they sent or left out counts it down.
	FirstLook int
	// Saved: the user chose their settings once (not stored); false while the defaults apply, so the first
	// application asks (#667).
	Saved bool
}

// DefaultSettings apply until the user saves their own.
// MinScore 60 is where a job counts as a good fit (#618).
var DefaultSettings = Settings{Level: LevelSuggest, MinScore: 60, DailyLimit: 10, RunnerChoice: RunnerServer}

// Limits of the settings.
const (
	MaxDailyLimit = 500
	MaxFirstLook  = 100
)

// ErrInvalidSettings reports settings outside their limits.
var ErrInvalidSettings = errors.New("invalid autonomy settings")

// Validate checks the settings.
func (s Settings) Validate() error {
	switch {
	case s.Level != LevelSuggest && s.Level != LevelApprove && s.Level != LevelAutonomous:
		return fmt.Errorf("%w: unknown autonomy level", ErrInvalidSettings)
	case s.MinScore < 0 || s.MinScore > 100:
		return fmt.Errorf("%w: min score out of range", ErrInvalidSettings)
	case s.DailyLimit < 0 || s.DailyLimit > MaxDailyLimit:
		return fmt.Errorf("%w: daily limit out of range", ErrInvalidSettings)
	case s.FirstLook < 0 || s.FirstLook > MaxFirstLook:
		return fmt.Errorf("%w: first look out of range", ErrInvalidSettings)
	case s.RunnerChoice != "" && s.RunnerChoice != RunnerServer && s.RunnerChoice != RunnerHomeRunner && s.RunnerChoice != RunnerExtension:
		return fmt.Errorf("%w: unknown runner choice", ErrInvalidSettings)
	case s.EasyApplyEnabled && s.EasyApplyTermsAcceptedAt == nil:
		return fmt.Errorf("%w: easy apply requires accepting terms and ban risk", ErrInvalidSettings)
	}
	return nil
}

// NewHomeRunnerToken generates a random home runner token and its SHA-256 hash.
func NewHomeRunnerToken() (plain string, hash []byte, err error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	plain = "gaj_hr_" + hex.EncodeToString(b)
	h := sha256.Sum256([]byte(plain))
	return plain, h[:], nil
}

// HashHomeRunnerToken hashes a plain home runner token for database lookup.
func HashHomeRunnerToken(plain string) []byte {
	h := sha256.Sum256([]byte(plain))
	return h[:]
}

// On reports whether the autopilot is set to apply on its own, paused or not.
func (s Settings) On() bool { return s.Level == LevelApprove || s.Level == LevelAutonomous }

// AutoQueue reports whether matching jobs may be queued on the user's behalf now (the planner).
func (s Settings) AutoQueue() bool { return s.On() && s.Paused == nil && s.DailyLimit > 0 }

// Trouble: when at least TroubleMin submits through one application system failed within TroubleWindow and they are
// more than half of all, applications there go to the user until it works again (over all users).
const (
	TroubleMin    = 3
	TroubleWindow = 24 * time.Hour
)

// QuotaWindow is the window of the daily limit.
const QuotaWindow = 24 * time.Hour

// QuestionField is the kind of a question about a form field; only those are answered in the web form.
const QuestionField = "field"

// QuestionApproval is the kind (and label) of the question a run asks when the submit needs the user's approval.
const QuestionApproval = "approval"

// Reason names a part of the rule that is not green.
type Reason string

// Reasons, in the order the rule checks them.
const (
	ReasonLevel        Reason = "level"         // the user's level does not allow autonomous submits
	ReasonFirstLook    Reason = "first_look"    // one of the first applications, which the user wants to see
	ReasonScore        Reason = "score"         // the match score is below the user's threshold
	ReasonExcluded     Reason = "excluded"      // the user's filters reject the job
	ReasonDuplicate    Reason = "duplicate"     // the same job is applied for through another source
	ReasonCompanyLimit Reason = "company_limit" // the company limit is used up
	ReasonProvenance   Reason = "provenance"    // a filled field has no valid source
	ReasonFreeText     Reason = "free_text"     // free text that is not a text block, an answer or an approved draft
	ReasonOpenQuestion Reason = "open_question" // a required field is still empty
	ReasonFormErrors   Reason = "form_errors"   // the form shows errors
	ReasonQuota        Reason = "quota"         // the daily limit is used up
	ReasonTrouble      Reason = "trouble"       // submits through this application system keep failing right now
	ReasonOrigin       Reason = "origin"        // a form page is on a host the job does not name
)

// SubmitField is a field the run filled, as the rule sees it.
type SubmitField struct {
	Kind   string // the field's kind (text, textarea, richtext, select, ...)
	Source string // the provenance of the value
}

// RuleInput is everything the rule looks at before a submit.
type RuleInput struct {
	Settings  Settings
	Wanted    bool // the user chose this job themselves
	Score     int  // the match score of the job
	Matched   bool // a match exists for the job
	Candidate Candidate
	// Filled are the fields the run filled on all form pages.
	Filled []SubmitField
	// OpenFields counts required fields on the final page that are still empty.
	OpenFields int
	// FormErrors counts error messages and invalid fields on the final page.
	FormErrors int
	// Submits counts the user's submits within QuotaWindow.
	Submits int
	// Resolved are the values the server found for this application ("resolved#<id>"); no other may be used.
	Resolved map[string]bool
	// Adapter is the application system of the run; AdapterSubmits and AdapterFailed count its finished submits
	// within TroubleWindow.
	Adapter        string
	AdapterSubmits int
	AdapterFailed  int
	// FormOrigins are the origins of the form pages the run filled or submits on; ForeignOrigins those of them the
	// job does not name (the run followed links to another site).
	FormOrigins    []string
	ForeignOrigins []string
}

// sourceRx is the provenance of a value (ADR 0013): a profile field, an answer, a text block, a document, a value the
// server found for the question, or input the user typed during the run without keeping it in the answer bank. It
// mirrors the executor's check; the server does not trust the runner's report.
var sourceRx = regexp.MustCompile(`^(profile\.[a-z][a-z0-9_.]{0,60}|(answer|textblock)#(` + idRx + `)|(document|resolved)#` + uuidRx + `|input)$`)

// ResolvedSource starts the provenance of a value the server found (answer_resolutions).
const ResolvedSource = "resolved#"

const (
	uuidRx = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
	idRx   = uuidRx + `|[0-9]{1,18}`
)

// freeText reports field kinds that take free text.
func freeText(kind string) bool { return kind == "textarea" || kind == "richtext" }

// userText reports sources of free text the user wrote or allowed: a text block, an answer, input typed during the
// run, or a value the server found under the user's settings.
func userText(source string) bool {
	return strings.HasPrefix(source, "textblock#") || strings.HasPrefix(source, "answer#") ||
		strings.HasPrefix(source, ResolvedSource) || source == "input"
}

// Rule returns what speaks against sending without a look by the user; nothing means send. A job the user chose
// themselves needs no fit, no quota and, unless they check every application, no second yes: starting it was the yes.
// What the form shows (sources, open fields, errors, a foreign site) counts for every application.
func Rule(in RuleInput, now time.Time) []Reason {
	var out []Reason
	add := func(r Reason) {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	if in.Settings.Level == LevelApprove || (in.Settings.Level != LevelAutonomous && !in.Wanted) {
		add(ReasonLevel)
	}
	if in.Settings.Level == LevelAutonomous && in.Settings.FirstLook > 0 {
		add(ReasonFirstLook)
	}
	if !in.Wanted && (!in.Matched || in.Score < in.Settings.MinScore) {
		add(ReasonScore)
	}
	switch err := Guard(in.Candidate, now); {
	case errors.Is(err, ErrExcluded):
		add(ReasonExcluded)
	case errors.Is(err, ErrDuplicate):
		add(ReasonDuplicate)
	case errors.Is(err, ErrCompanyWindow):
		add(ReasonCompanyLimit)
	}
	for _, f := range in.Filled {
		if id, ok := strings.CutPrefix(f.Source, ResolvedSource); !sourceRx.MatchString(f.Source) || ok && !in.Resolved[id] {
			add(ReasonProvenance)
			continue
		}
		if freeText(f.Kind) && !userText(f.Source) {
			add(ReasonFreeText)
		}
	}
	if in.OpenFields > 0 {
		add(ReasonOpenQuestion)
	}
	if in.FormErrors > 0 {
		add(ReasonFormErrors)
	}
	if !in.Wanted && in.Submits >= in.Settings.DailyLimit {
		add(ReasonQuota)
	}
	if in.AdapterFailed >= TroubleMin && 2*in.AdapterFailed > in.AdapterSubmits {
		add(ReasonTrouble)
	}
	if len(in.ForeignOrigins) > 0 {
		add(ReasonOrigin)
	}
	return out
}

// ApprovalError reports a submit that needs the user's approval first, with the reasons the rule gave.
type ApprovalError struct{ Reasons []Reason }

func (e *ApprovalError) Error() string {
	rs := make([]string, len(e.Reasons))
	for i, r := range e.Reasons {
		rs[i] = string(r)
	}
	return "the submit needs the user's approval: " + strings.Join(rs, ", ")
}

// ErrNeedsApproval matches every ApprovalError.
var ErrNeedsApproval = errors.New("the submit needs the user's approval")

// Is makes errors.Is(err, ErrNeedsApproval) work.
func (e *ApprovalError) Is(target error) bool { return target == ErrNeedsApproval }

// Approvable reports states in which the user can approve an application: it has not been sent and is still
// waiting or can be queued again.
func (s State) Approvable() bool {
	switch s {
	case Matched, Queued, Running, NeedsInput, Parked, Failed:
		return true
	default:
		return false
	}
}
