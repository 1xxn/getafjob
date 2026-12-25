// Package foresight reads the application form before a job is chosen. It knows what each form asks, checks per user what
// of it nobody can answer yet, and tells which answer would open the most jobs. What a form asks is the employer's
// published text and shared by all users; what a user cannot answer belongs to them.
package foresight

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// State says what is known of a form.
type State string

// States.
const (
	Read    State = "read"    // the fields are known
	None    State = "none"    // cannot be read ahead
	Blocked State = "blocked" // a bot check stands in front of it: only a person gets through
	Account State = "account" // needs an account with the employer
)

// Field is a field of a form as the runner's planner reads it. It never carries a value.
type Field struct {
	Label     string   `json:"label"`
	Kind      string   `json:"kind"` // text, textarea, select, combobox, radio, checkbox, checkbox_group, file, date
	Options   []string `json:"options,omitempty"`
	Required  bool     `json:"required,omitempty"`
	Hint      string   `json:"hint,omitempty"`
	Section   string   `json:"section,omitempty"`
	Name      string   `json:"name,omitempty"`
	HTMLID    string   `json:"html_id,omitempty"`
	InputType string   `json:"input_type,omitempty"`
	Multiple  bool     `json:"multiple,omitempty"`
	MaxLength int      `json:"max_length,omitempty"`
}

// Form is the known form of a job.
type Form struct {
	JobID  int64
	State  State
	ReadAt time.Time
	Fields []Field
	Hash   string // changes with the fields
	Seen   bool   // reported by a run, not by a reader
}

// Job is what readers and checks need to know about a job.
type Job struct {
	ID                                          int64
	Source, ExternalID, Company, Title          string
	Location, URL, ApplyURL, Description, Known string // Known: the content hash of the posting
	Score                                       int
}

// Question is a field of a form nobody can answer yet, in the terms of the answers module.
type Question struct {
	Label     string   `json:"label"`
	Hint      string   `json:"hint,omitempty"`
	Section   string   `json:"section,omitempty"`
	Input     string   `json:"input,omitempty"`
	Options   []string `json:"options,omitempty"`
	Required  bool     `json:"required,omitempty"`
	MaxLength int      `json:"max_length,omitempty"`
}

// Fit is what a user's check of a form found: the open questions, or the code of the reason why a truthful answer shows
// that the job is not for them.
type Fit struct {
	Open   []Question
	Misfit string
}

// Standing is how a job stands for a user.
type Standing string

// Standings.
const (
	Ready     Standing = "ready"   // every required question has an answer
	Unknown   Standing = "unknown" // the form is not known, or not checked yet
	Waiting   Standing = "waiting" // questions are open
	Misfit    Standing = "misfit"  // left out, see Candidate.Misfit
	ByHand    Standing = "blocked" // only the user gets through
	NeedsSite Standing = "account" // needs an account with the employer
)

// StrongFit is the score from which a job is worth the user's own time: a question, or an application by hand.
const StrongFit = 80

// Candidate is a job the user's agent looks at, or left out.
type Candidate struct {
	JobID                         int64
	Title, Company, Location, URL string
	Score                         int
	Standing                      Standing
	Misfit                        string // reason code: place, country, permit, language, student, level, clearance, contract, travel
	Questions                     int
	FirstSeen                     time.Time
}

// Outlook counts the jobs the agent can choose from. ByHand counts strong fits only.
type Outlook struct {
	Ready, Unknown, Waiting, Misfit, ByHand int
}

// Entry is one value an application would carry.
type Entry struct {
	Label, Value string
	Source       string // where the value comes from (application.EvidenceField.Source)
	Basis        string // what an answer found by the server rests on (answers.Reasons)
}

// Planned is an application the agent starts on its own, in the order they start.
type Planned struct {
	AppID                    uuid.UUID
	JobID                    int64
	Title, Company, Location string
	URL                      string
	Score                    int
	Start                    *time.Time // nil: as soon as a runner is free
	Standing                 Standing
	Questions                int
	FirstSeen                time.Time
	Reasons                  []Reason // why the job fits
}

// Reason is a part of the match result: an i18n key below match.reason. with its values.
type Reason struct {
	Code   string            `json:"code"`
	Points int               `json:"points"`
	Params map[string]string `json:"params,omitempty"`
}

var (
	// ErrRefused reports a site that asked for a person or for fewer requests: nothing is read from it for a while.
	ErrRefused = errors.New("foresight: the site refuses to be read")
	// ErrBusy reports a site others are being asked at the same time: it is read in the next run.
	ErrBusy = errors.New("foresight: the site is busy")
	// ErrCheck reports a form that only a person can send, such as one with a picture code.
	ErrCheck = errors.New("foresight: the form asks for a person")
	// ErrGone reports a posting or form that is not there any more.
	ErrGone = errors.New("foresight: no such form")
	// ErrNotFound reports a job that does not exist or has no known form.
	ErrNotFound = errors.New("foresight: not found")
)

// Reader reads forms without a browser.
type Reader interface {
	// Plan tells how the form of j is read: from which site, or, with an empty site, what is known without asking.
	Plan(j Job) (site string, known State)
	// Fields reads the form of a job Plan named a site for.
	Fields(ctx context.Context, j Job) ([]Field, error)
}

// Checker checks forms against what a user gave.
type Checker interface {
	// Applicant loads what the user gave once, for many forms.
	Applicant(ctx context.Context, userID uuid.UUID) (Applicant, error)
}

// Applicant is what one user gave and allowed.
type Applicant interface {
	// Basis names what the answers rest on: with the same basis the same form gives the same result.
	Basis() string
	Fit(ctx context.Context, j Job, fields []Field) (Fit, error)
	// Preview is what an application to the job would carry.
	Preview(ctx context.Context, j Job, fields []Field) ([]Entry, error)
	// Covers reports which of others an answer to q answers too. An answer that counts for one employer only covers
	// nothing, not even q itself.
	Covers(ctx context.Context, q Question, others []Question) []bool
	// Suggest proposes an answer from the profile or an earlier answer, empty without one.
	Suggest(q Question) string
}

// Sealer encrypts with the user's own key.
type Sealer interface {
	Seal(ctx context.Context, userID uuid.UUID, purpose string, plaintext []byte) ([]byte, error)
	Open(ctx context.Context, userID uuid.UUID, purpose string, ciphertext []byte) ([]byte, error)
}

// Bounds of a stored form.
const (
	maxFields  = 200
	maxOptions = 300
	maxText    = 1000
	maxStored  = 500_000 // bytes of all fields as JSON
)

// Personal data a page may show in a label or a choice, such as the address of the user who is signed in. Forms are shared
// by all users, so it never gets in.
var (
	mailRx  = regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`)
	phoneRx = regexp.MustCompile(`\+\d[\d ()/.-]{7,}\d`)
)

func publicText(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")), " ")
	if len(s) > maxText {
		s = strings.ToValidUTF8(s[:maxText], "")
	}
	return phoneRx.ReplaceAllString(mailRx.ReplaceAllString(s, "<email>"), "<phone>")
}

// clean bounds the fields and drops what is not part of the form.
func clean(fields []Field) []Field {
	out := make([]Field, 0, min(len(fields), maxFields))
	for _, f := range fields {
		f.Label, f.Hint, f.Section = publicText(f.Label), publicText(f.Hint), publicText(f.Section)
		f.Name, f.HTMLID = publicText(f.Name), publicText(f.HTMLID)
		if f.Kind == "" || f.Kind == "password" || f.Label == "" && f.Name == "" || len(out) == maxFields {
			continue
		}
		opts := make([]string, 0, min(len(f.Options), maxOptions))
		for _, o := range f.Options {
			if o = publicText(o); o != "" && len(opts) < maxOptions {
				opts = append(opts, o)
			}
		}
		f.Options = opts
		out = append(out, f)
	}
	return out
}

// hashOf names the content of fields; no fields have no hash.
func hashOf(fields []Field) string {
	if len(fields) == 0 {
		return ""
	}
	b, _ := json.Marshal(fields)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12])
}

// key identifies a field across the pages and runs of one form.
func (f Field) key() string { return f.Kind + "\x1f" + f.Section + "\x1f" + f.Label }

// merge adds the fields of more that are not there yet: a run sees a form page by page.
func merge(have, more []Field) []Field {
	seen := make(map[string]bool, len(have))
	for _, f := range have {
		seen[f.key()] = true
	}
	for _, f := range more {
		if !seen[f.key()] {
			seen[f.key()] = true
			have = append(have, f)
		}
	}
	return have
}
