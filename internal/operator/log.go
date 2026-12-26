package operator

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Where an entry comes from.
const (
	FromConsole = "console"
	FromCommand = "command" // the command line on the server
	FromSystem  = "system"  // the service itself, such as an alert that was mailed
)

// Entry is one action of an operator. It outlives both accounts: who acted stays by name and address, whom it was about
// only as an ID.
type Entry struct {
	ID         int64
	At         time.Time
	Source     string     // FromConsole when Actor is set, else FromCommand
	Actor      *uuid.UUID // nil: the command line or the system
	ActorName  string     // read from the account when empty
	ActorEmail string
	Code       string // such as admin.user_disabled; the text is admin.log.<code> in the catalogs
	Subject    *uuid.UUID
	// SubjectName is the address of the subject as long as the account exists; never stored.
	SubjectName string
	Details     map[string]any // no personal data: addresses in it are cut out
}

// EntryFilter narrows the log. Cursor is what the page before returned as next.
type EntryFilter struct {
	Query          string // in the actor, the subject's address or ID and the code
	Code           string
	Actor, Subject *uuid.UUID
	From, To       time.Time
	Cursor         string
	Limit          int // 0: 25, at most 100
}

// LogStore keeps the log. The database role of the service can add to it and read it, nothing else.
type LogStore interface {
	AddEntry(ctx context.Context, e Entry) error
	Entries(ctx context.Context, f EntryFilter, before int64, limit int) ([]Entry, error)
}

// address matches an e-mail address inside a text.
var address = regexp.MustCompile(`[^\s@"'<>,;]+@[^\s@"'<>,;]+`)

// clean cuts addresses out of details, so that the log holds no personal data of a customer after their deletion.
func clean(v any) any {
	switch x := v.(type) {
	case string:
		return address.ReplaceAllString(x, "[address]")
	case []string:
		out := make([]string, len(x))
		for i, t := range x {
			out[i] = address.ReplaceAllString(t, "[address]")
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, y := range x {
			out[k] = clean(y)
		}
		return out
	}
	return v
}

// commandLine is who acted when nobody was signed in.
const commandLine = "command line"

// entry completes an entry before it is stored.
func (s *Service) entry(e Entry) Entry {
	if e.At.IsZero() {
		e.At = s.now()
	}
	if e.Source == "" {
		if e.Source = FromCommand; e.Actor != nil {
			e.Source = FromConsole
		}
	}
	if e.Source == FromCommand && e.ActorName == "" {
		e.ActorName = commandLine
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details = clean(e.Details).(map[string]any)
	return e
}

// Record writes an entry.
func (s *Service) Record(ctx context.Context, e Entry) error {
	return s.store.AddEntry(ctx, s.entry(e))
}

// Entries returns a page of the log, newest first, and the cursor of the next one (empty: the last page).
func (s *Service) Entries(ctx context.Context, f EntryFilter) (list []Entry, next string, err error) {
	n := pageSize(f.Limit)
	list, err = s.store.Entries(ctx, f, before(f.Cursor), n+1)
	if err != nil || len(list) <= n {
		return list, "", err
	}
	return list[:n], strconv.FormatInt(list[n-1].ID, 10), nil
}

// before reads the cursor of a list by falling IDs; without one it begins at the newest.
func before(cursor string) int64 {
	if n, err := strconv.ParseInt(cursor, 10, 64); err == nil && n > 0 {
		return n
	}
	return math.MaxInt64
}

// exportStep is how many entries an export reads at once.
const exportStep = 1000

// ExportEntries writes the log as CSV, newest first.
func (s *Service) ExportEntries(ctx context.Context, f EntryFilter, w io.Writer) error {
	c := csv.NewWriter(w)
	if err := c.Write([]string{"id", "at", "source", "actor", "actor_name", "actor_email", "code", "subject", "subject_email", "details"}); err != nil {
		return err
	}
	id := func(u *uuid.UUID) string {
		if u == nil {
			return ""
		}
		return u.String()
	}
	for from := before(f.Cursor); ; {
		list, err := s.store.Entries(ctx, f, from, exportStep)
		if err != nil {
			return err
		}
		for _, e := range list {
			d, err := json.Marshal(e.Details)
			if err != nil {
				return err
			}
			if err := c.Write([]string{strconv.FormatInt(e.ID, 10), e.At.UTC().Format(time.RFC3339), e.Source, id(e.Actor), cell(e.ActorName),
				cell(e.ActorEmail), e.Code, id(e.Subject), cell(e.SubjectName), string(d)}); err != nil {
				return err
			}
			from = e.ID
		}
		if len(list) < exportStep {
			break
		}
	}
	c.Flush()
	return c.Error()
}

// cell keeps a spreadsheet from taking a name for a formula.
func cell(t string) string {
	if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
		return "'" + t
	}
	return t
}
