package operator

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Kinds of a fault.
const (
	FaultPage = "page"
	FaultJob  = "job"
)

// Fault is an error of the service: one row per place and cause, however often it happened.
type Fault struct {
	ID          int64
	Kind        string // FaultPage or FaultJob
	Place       string // route or kind of job
	Cause       string // the error without numbers, addresses and names
	Count       int
	People      int // accounts it happened to
	First, Last time.Time
	Version     string     // of the program when it happened last
	Done        *time.Time // the operator marked it as solved; it opens again when it happens again
	Numbers     []string   // of the last requests, newest first
}

// FaultFilter narrows the list.
type FaultFilter struct {
	Query  string // number of a request, or part of place and cause
	Kind   string
	Open   bool
	Cursor string
	Limit  int
}

// Failure is one error as it happens.
type Failure struct {
	Kind, Place string
	Err         error
	Number      string // shown to the user, see NewNumber
	UserID      uuid.UUID
}

// Results of a mail.
const (
	MailSent    = "sent"
	MailFailed  = "failed"  // the mail server did not take it
	MailRefused = "refused" // the mail server does not deliver to this address
	MailBounced = "bounced" // it came back later
)

// MailEntry is one mail that went out: kind and result, never its text.
type MailEntry struct {
	ID      int64
	UserID  *uuid.UUID
	Address string // read from the account; empty: it went to somebody without one
	Kind    string // such as magic_link; the text is admin.mail.<kind> in the catalogs
	At      time.Time
	Result  string
	Detail  string // code of the mail server, such as 550
}

// MailFilter narrows the list.
type MailFilter struct {
	UserID *uuid.UUID
	Kind   string
	Bad    bool // only those that did not arrive
	Cursor string
	Limit  int
}

// Runner is a program that fills in forms.
type Runner struct {
	ID         string
	Kind       string // server or home
	Version    string
	Places     int // runs at once
	Working    int
	Waiting    int // browsers that wait for a person
	First      time.Time
	Last       time.Time // sign of life
	Silent     bool
	Sent24h    int
	Stopped24h int
}

// RunnerSign is a sign of life. What is empty the runner did not say.
type RunnerSign struct {
	ID, Kind, Version string
	Places            int // runs at once
}

// FaultStore keeps errors, mails and runners.
type FaultStore interface {
	AddFault(ctx context.Context, f Fault, number string, userID *uuid.UUID) error
	Faults(ctx context.Context, f FaultFilter, after *Position, limit int) ([]Fault, error)
	SolveFault(ctx context.Context, id int64, at time.Time, e Entry) error
	// AddMail stores a mail; the account is found by the address, which is not stored.
	AddMail(ctx context.Context, m MailEntry, messageHash []byte) error
	// Bounced marks the mail with this Message-ID; false when it is not ours.
	Bounced(ctx context.Context, messageHash []byte, detail string) (bool, error)
	Mails(ctx context.Context, f MailFilter, before int64, limit int) ([]MailEntry, error)
	SignOfLife(ctx context.Context, r RunnerSign, at time.Time) error
	Runners(ctx context.Context, since, now time.Time) ([]Runner, error)
	// Purge removes numbers and mails before a time, errors nobody has seen since, runners gone since, sign-up traces.
	Purge(ctx context.Context, before time.Time) error
}

// numberLetters leave out what people mix up when they read a number aloud.
const numberLetters = "ACDEFGHJKLMNPQRTUVWXY34679"

// NewNumber makes the number of a failed request: short enough to read over the phone.
func NewNumber() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails
	for i, x := range b {
		b[i] = numberLetters[int(x)%len(numberLetters)]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

// What cause cuts out of an error: it only has to tell causes apart, and must not hold data of a customer.
var (
	quotedText = regexp.MustCompile("\"[^\"]*\"|'[^']*'|`[^`]*`|\u201c[^\u201d]*\u201d")
	webAddress = regexp.MustCompile(`[a-z][a-z0-9+.-]*://[^\s,;)]+`)
	longID     = regexp.MustCompile(`\b[0-9A-Za-z_-]*[0-9][0-9A-Za-z_-]{15,}\b`)
	uuidText   = regexp.MustCompile(`(?i)\b[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\b`)
	number     = regexp.MustCompile(`\d+`)
)

// maxCause bounds the text of a cause, in characters.
const maxCause = 300

func cause(err error) string {
	if err == nil {
		return "unknown"
	}
	t, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	t = webAddress.ReplaceAllString(t, "[link]")
	t = address.ReplaceAllString(t, "[address]")
	t = quotedText.ReplaceAllString(t, "[text]")
	t = uuidText.ReplaceAllString(t, "[id]")
	t = longID.ReplaceAllString(t, "[id]")
	t = strings.ToValidUTF8(number.ReplaceAllString(t, "N"), "")
	if r := []rune(t); len(r) > maxCause {
		t = string(r[:maxCause])
	}
	return t
}

// Fail stores an error under its place and cause.
func (s *Service) Fail(ctx context.Context, f Failure) error {
	now := s.now()
	return s.store.AddFault(ctx, Fault{Kind: f.Kind, Place: f.Place, Cause: cause(f.Err), First: now, Last: now, Version: s.o.Version}, f.Number, known(f.UserID))
}

// Faults returns errors, latest first.
func (s *Service) Faults(ctx context.Context, f FaultFilter) (list []Fault, next string, err error) {
	n := pageSize(f.Limit)
	list, err = s.store.Faults(ctx, f, position(f.Cursor), n+1)
	if err != nil || len(list) <= n {
		return list, "", err
	}
	last := list[n-1]
	return list[:n], Position{last.Last.UTC().Format(time.RFC3339Nano), strconv.FormatInt(last.ID, 10)}.cursor(), nil
}

// CodeSolved is the entry of an error marked as solved.
const CodeSolved = "admin.error_solved"

// Solve marks an error as solved and writes the log. It opens again when it happens again.
func (s *Service) Solve(ctx context.Context, actor uuid.UUID, id int64) error {
	return s.store.SolveFault(ctx, id, s.now(), s.entry(Entry{Actor: known(actor), Code: CodeSolved, Details: map[string]any{"error": id}}))
}

func messageHash(id string) []byte {
	if id = strings.Trim(strings.TrimSpace(id), "<>"); id == "" {
		return nil
	}
	h := sha256.Sum256([]byte(id))
	return h[:]
}

// smtpCode is the answer of a mail server inside an error.
var smtpCode = regexp.MustCompile(`\b([45]\d\d)\b`)

// MailDone stores that a mail went out or why it did not.
func (s *Service) MailDone(ctx context.Context, kind, to, messageID string, err error) error {
	if kind == "" {
		kind = "other"
	}
	m := MailEntry{Kind: kind, Address: to, At: s.now(), Result: MailSent}
	if err != nil {
		m.Result, m.Detail = MailFailed, smtpCode.FindString(err.Error())
		if strings.HasPrefix(m.Detail, "5") && strings.Contains(err.Error(), "recipient") {
			m.Result = MailRefused
		}
	}
	return s.store.AddMail(ctx, m, messageHash(messageID))
}

// Bounced marks a mail that came back; false when it is not one of ours.
func (s *Service) Bounced(ctx context.Context, messageID, detail string) (bool, error) {
	h := messageHash(messageID)
	if h == nil {
		return false, nil
	}
	return s.store.Bounced(ctx, h, detail)
}

// Mails returns what went out, newest first.
func (s *Service) Mails(ctx context.Context, f MailFilter) (list []MailEntry, next string, err error) {
	n := pageSize(f.Limit)
	list, err = s.store.Mails(ctx, f, before(f.Cursor), n+1)
	if err != nil || len(list) <= n {
		return list, "", err
	}
	return list[:n], strconv.FormatInt(list[n-1].ID, 10), nil
}

// Runners ask for work every few seconds; signEvery is how often that is written down, silentAfter how long one may say
// nothing.
const (
	signEvery   = 30 * time.Second
	silentAfter = 5 * time.Minute
	runnersKept = 24 * time.Hour
)

// Sign writes down a sign of life of a runner.
func (s *Service) Sign(ctx context.Context, r RunnerSign) error {
	now := s.now()
	s.mu.Lock()
	last, ok := s.signs[r.ID]
	fresh := ok && last.sign == r && now.Sub(last.at) < signEvery
	if !fresh {
		if s.signs == nil || len(s.signs) > 1000 {
			s.signs = map[string]signed{}
		}
		s.signs[r.ID] = signed{r, now}
	}
	s.mu.Unlock()
	if fresh {
		return nil
	}
	return s.store.SignOfLife(ctx, r, now)
}

type signed struct {
	sign RunnerSign
	at   time.Time
}

// Runners returns the runners of the last day, the one seen last first.
func (s *Service) Runners(ctx context.Context) ([]Runner, error) {
	now := s.now()
	list, err := s.store.Runners(ctx, now.Add(-runnersKept), now)
	for i := range list {
		list[i].Silent = now.Sub(list[i].Last) > silentAfter
	}
	return list, err
}

// kept is how long numbers of requests, mails and hashes of deleted addresses stay.
const kept = 30 * 24 * time.Hour

// Clean removes what is older than its time.
func (s *Service) Clean(ctx context.Context) error { return s.store.Purge(ctx, s.now().Add(-kept)) }
