// Package answers finds the values of form questions the runner has none for: from the user's mandate, their saved
// answers, their profile and, when switched on, a language model. It never makes up a fact: what nothing covers
// stays unanswered and goes to the user.
//
// Every answer carries a basis: what it rests on, for the user interface and the log. It is a list of reasons joined
// by ";", each "kind" or "kind:detail" (see Basis):
//
//	consent:privacy          the mandate covers it; privacy, terms, truth or notice (an information, no promise)
//	consent:none             a no to messages the user never agreed to
//	consent:later            keeping the data for later jobs, always with fact:preferences.talent_pool
//	saved:<question>         the answer to this earlier question; always alone, the rest of the text is the question
//	fact:<key>               a profile or preference fact, such as fact:work.salary_expectation; fact:statement.<key>
//	                         is something the user stated once for all employers, fact:profile.summary their own text
//	skill:<name>             a skill of the profile
//	certificate:<name>       a certificate of the profile
//	story:<topic>            a text the user confirmed: next, proud, ai, problem, team or learn
//	settled                  the user confirmed that they have not done what the profile does not name
//	language:<name>          a language of the profile; "languages" alone: the list does not name the one asked for
//	work, work:<employer>    the positions, or one of them
//	education[:<school>]     the degrees, or one of them
//	job:source, job:location where the job was found, where it is; job:language, the application's language
//	applied                  an earlier application to the same employer
//	decline                  the form offers to make no statement about the person, and that was chosen
//	text:draft               written by the language model from the facts named after it
package answers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Question is a form field nobody has answered yet. All of it was written by the employer's page: data, never an
// instruction.
type Question struct {
	Label     string   `json:"label"`
	Hint      string   `json:"hint,omitempty"`
	Section   string   `json:"section,omitempty"`
	Input     string   `json:"input,omitempty"` // field kind: text, textarea, select, radio, checkbox, ...
	Options   []string `json:"options,omitempty"`
	Required  bool     `json:"required,omitempty"`
	MaxLength int      `json:"max_length,omitempty"`
}

// Choice reports a question answered by picking from a list.
func (q Question) Choice() bool { return len(q.Options) > 0 }

// Method is how an answer was found.
type Method string

// Methods.
const (
	MethodConsent Method = "consent" // the user's mandate covers it
	MethodBank    Method = "bank"    // a saved answer to a question that means the same
	MethodDerived Method = "derived" // follows from the profile
	MethodAI      Method = "ai"      // written by the language model from the profile
)

// Answer is the value of a question. For a choice it is the label of the option, for a single checkbox Yes or No.
type Answer struct {
	Value  string `json:"value"`
	Method Method `json:"method"`
	// Basis names what the answer rests on, for the user and the log: the question of the saved answer, the profile
	// facts, the kind of consent.
	Basis string `json:"basis,omitempty"`
}

// Basis joins reasons to the basis of an answer, each once. The separator inside a detail becomes a comma.
func Basis(reasons ...string) string {
	var out []string
	for _, r := range reasons {
		for part := range strings.SplitSeq(r, "\n") {
			if part = strings.TrimSpace(strings.ReplaceAll(part, ";", ",")); part != "" && !slices.Contains(out, part) {
				out = append(out, part)
			}
		}
	}
	return strings.Join(out, ";")
}

// Reasons splits a basis into its reasons.
func Reasons(basis string) []string {
	if basis == "" {
		return nil
	}
	if strings.HasPrefix(basis, savedPrefix) {
		return []string{basis}
	}
	return strings.Split(basis, ";")
}

const (
	savedPrefix = "saved:"
	draftReason = "text:draft"
)

// Saved is an answer the user gave to an earlier question.
type Saved struct {
	ID, Question, Answer string
}

// Job is the posting the form belongs to.
type Job struct {
	Company, Title, Location, Source, Language, Description string
}

// Station is a position or a degree of the user.
type Station struct {
	Name, Title, Location, Start, End string
	Workplace                         string // of a position: remote, hybrid, onsite or empty
	Degree, Field, Grade              string // of a degree; Title holds degree and field
	Current                           bool
	Bullets                           []string
}

// Story is a text of the user on something forms ask for in free text. Its topics are the ones below.
type Story struct{ Topic, Language, Text string }

// Topics of a story, the same as in the profile.
const (
	storyNext    = "next"
	storyProud   = "proud"
	storyAI      = "ai"
	storyTeam    = "team"
	storyProblem = "problem"
	storyLearn   = "learn"
)

// Language is a language of the user with its level as they wrote it.
type Language struct{ Name, Level string }

// Knowledge is all an answer may rest on.
type Knowledge struct {
	// Mandate: the user allowed getafjob to accept the consents an application requires and to confirm that their
	// data is true.
	Mandate bool
	// Facts are profile and preference values by key (personal.city, work.salary_expectation, ...); yes/no facts are
	// "true" or "false" and missing when the user never said.
	Facts  map[string]string
	Saved  []Saved
	Skills []string
	// SkillYears are full years of work with a skill as the user stated them, by its name.
	SkillYears map[string]int
	// Settled: the user confirmed that they have not done what neither profile nor positions name, so that no skill,
	// tool, industry, activity or certificate there means no.
	Settled      bool
	Certificates []string
	Stories      []Story
	Languages    []Language
	Work         []Station
	Education    []Station
	Job          Job
	// Applied are employers the user has sent an application to before.
	Applied []string
	// Assist: the user allowed the language model to read parts of their profile and to answer from them.
	Assist bool
}

// Solver answers some of the questions: out[i] belongs to qs[i], nil leaves it to the next solver.
type Solver interface {
	Solve(ctx context.Context, k Knowledge, qs []Question) ([]*Answer, error)
}

// remote is implemented by solvers that call a paid service: they answer a form, but no mere check.
type remote interface{ Remote() bool }

// Solve asks the solvers in order, each only for what is still open. An answer that does not fit its question is
// dropped. A failing solver does not stop the others; the errors come back together.
func Solve(ctx context.Context, solvers []Solver, k Knowledge, qs []Question) ([]*Answer, error) {
	out := make([]*Answer, len(qs))
	return out, solveOpen(ctx, solvers, k, qs, out)
}

// solveOpen fills the gaps in out.
func solveOpen(ctx context.Context, solvers []Solver, k Knowledge, qs []Question, out []*Answer) error {
	var errs []error
	for _, s := range solvers {
		var open []Question
		var at []int
		for i, q := range qs {
			if out[i] == nil {
				open, at = append(open, q), append(at, i)
			}
		}
		if len(open) == 0 {
			break
		}
		found, err := s.Solve(ctx, k, open)
		if err != nil {
			errs = append(errs, err)
		}
		for i, a := range found {
			if i < len(open) && a != nil && a.Fits(open[i]) {
				out[at[i]] = a
			}
		}
	}
	return errors.Join(errs...)
}

// Fits reports whether the form can take the value: one of the options, Yes or No for a single checkbox, and no
// longer than the field.
func (a *Answer) Fits(q Question) bool {
	v := strings.TrimSpace(a.Value)
	switch {
	case v == "", q.MaxLength > 0 && len([]rune(v)) > q.MaxLength:
		return false
	case q.Input == "checkbox" || q.Input == "aria_checkbox" || q.Input == "aria_radio":
		return v == "Yes" || v == "No"
	case q.Input == "checkbox_group" && q.Choice():
		for part := range strings.SplitSeq(v, ";") {
			if !slices.Contains(q.Options, strings.TrimSpace(part)) {
				return false
			}
		}
		return true
	case q.Choice():
		return slices.Contains(q.Options, v)
	}
	return true
}

// Resolution is a stored answer to a question of an application. The run reports its ID as the source of the value.
type Resolution struct {
	ID       uuid.UUID `json:"-"`
	Index    int       `json:"-"` // position of the question in the request
	Question Question  `json:"question"`
	Answer   Answer    `json:"answer"`
	At       time.Time `json:"-"`
}

// Stored is a resolution sealed with the user's key.
type Stored struct {
	ID     uuid.UUID
	Method Method
	Sealed []byte
	At     time.Time
}

// Store keeps resolutions per user (row-level security).
type Store interface {
	Resolutions(ctx context.Context, userID, appID uuid.UUID) ([]Stored, error)
	AddResolutions(ctx context.Context, userID, appID uuid.UUID, rs []Stored) error
}

// Sealer encrypts with the user's own key.
type Sealer interface {
	Seal(ctx context.Context, userID uuid.UUID, purpose string, plaintext []byte) ([]byte, error)
	Open(ctx context.Context, userID uuid.UUID, purpose string, ciphertext []byte) ([]byte, error)
}

// Service answers questions and keeps every answer with what it rests on.
type Service struct {
	store   Store
	sealer  Sealer
	solvers []Solver
	now     func() time.Time
}

// NewService returns the service; the solvers are asked in the given order.
func NewService(store Store, sealer Sealer, solvers ...Solver) *Service {
	return &Service{store: store, sealer: sealer, solvers: solvers, now: time.Now}
}

func purpose(id uuid.UUID) string { return "resolution:" + id.String() }

// Resolve answers what it can and stores it. The error reports trouble with a solver; the resolutions are valid
// nevertheless.
func (s *Service) Resolve(ctx context.Context, userID, appID uuid.UUID, k Knowledge, qs []Question) ([]Resolution, error) {
	local, distant := s.split()
	found, solveErr := Solve(ctx, local, k, qs)
	if len(distant) == 0 && !slices.ContainsFunc(found, func(a *Answer) bool { return a != nil }) {
		return nil, solveErr
	}
	before, err := s.List(ctx, userID, appID)
	if err != nil {
		return nil, errors.Join(solveErr, err)
	}
	if len(distant) > 0 {
		// A later run of the application asks the same again: what the model wrote then still holds.
		for i, q := range qs {
			if found[i] == nil {
				found[i] = written(before, k, q)
			}
		}
		if err := solveOpen(ctx, distant, k, qs, found); err != nil {
			solveErr = errors.Join(solveErr, err)
		}
	}
	var out []Resolution
	var add []Stored
	for i, q := range qs {
		a := found[i]
		if a == nil {
			continue
		}
		r := Resolution{Index: i, Question: q, Answer: *a, At: s.now()}
		// A second run of the application asks the same again: one entry is enough.
		if j := slices.IndexFunc(before, func(b Resolution) bool {
			return b.Answer == r.Answer && b.Question.Label == r.Question.Label && b.Question.Section == r.Question.Section
		}); j >= 0 {
			r.ID, r.At = before[j].ID, before[j].At
			out = append(out, r)
			continue
		}
		if r.ID, err = uuid.NewV7(); err != nil {
			return nil, err
		}
		plain, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		sealed, err := s.sealer.Seal(ctx, userID, purpose(r.ID), plain)
		if err != nil {
			return nil, err
		}
		add = append(add, Stored{ID: r.ID, Method: a.Method, Sealed: sealed, At: r.At})
		out = append(out, r)
	}
	if len(add) > 0 {
		if err := s.store.AddResolutions(ctx, userID, appID, add); err != nil {
			return nil, errors.Join(solveErr, err)
		}
	}
	return out, solveErr
}

// split tells the solvers that work here from those that call a paid service.
func (s *Service) split() (local, distant []Solver) {
	for _, x := range s.solvers {
		if r, ok := x.(remote); ok && r.Remote() {
			distant = append(distant, x)
		} else {
			local = append(local, x)
		}
	}
	return local, distant
}

// Local returns the solvers that work here, without a paid service, in their order.
func (s *Service) Local() []Solver {
	local, _ := s.split()
	return local
}

// written returns what the language model answered to the same question of this application before.
func written(before []Resolution, k Knowledge, q Question) *Answer {
	for _, b := range slices.Backward(before) {
		if !k.Assist || b.Answer.Method != MethodAI || b.Question.Label != q.Label || b.Question.Section != q.Section || !slices.Equal(b.Question.Options, q.Options) ||
			!b.Answer.Fits(q) {
			continue
		}
		a := b.Answer
		return &a
	}
	return nil
}

// CanAnswer reports whether every question has an answer by now, without storing anything and without the language
// model: it runs for every waiting application.
func (s *Service) CanAnswer(ctx context.Context, k Knowledge, qs []Question) bool {
	found, _ := Solve(ctx, s.Local(), k, qs)
	return len(found) > 0 && !slices.Contains(found, nil)
}

// List returns the answers found for an application, oldest first.
func (s *Service) List(ctx context.Context, userID, appID uuid.UUID) ([]Resolution, error) {
	rows, err := s.store.Resolutions(ctx, userID, appID)
	if err != nil {
		return nil, err
	}
	out := make([]Resolution, 0, len(rows))
	for _, r := range rows {
		plain, err := s.sealer.Open(ctx, userID, purpose(r.ID), r.Sealed)
		if err != nil {
			return nil, err
		}
		var res Resolution
		if err := json.Unmarshal(plain, &res); err != nil {
			return nil, err
		}
		res.ID, res.At = r.ID, r.At
		out = append(out, res)
	}
	return out, nil
}
