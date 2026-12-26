package operator

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// System is an application system (greenhouse, personio ...) in a span of time: how far applications got.
type System struct {
	Name      string
	Reached   int        // the form was opened
	Filled    int        // everything filled in
	Sent      int        // the form took it
	Confirmed int        // the company confirmed it
	Stopped   int        // it ended without being sent
	Unclear   int        // sent, but no answer from the form
	Why       []Cause    // of the stopped ones, most frequent first
	Course    []Progress // per day, oldest first
}

// Progress is a day of a system.
type Progress struct {
	Day           time.Time
	Sent, Stopped int
}

// Cause is why applications stopped.
type Cause struct {
	Code  string
	Count int
}

// ApplicationRow is one application without contents.
type ApplicationRow struct {
	ID      uuid.UUID
	UserID  uuid.UUID
	Company string
	Title   string
	System  string
	State   string
	Reason  string // code of the last stop
	Step    string // where in the form
	At      time.Time
}

// Application is one application without contents: states, times, system and codes.
type Application struct {
	ApplicationRow
	JobID   int64
	JobURL  string
	Created time.Time
	Sent    *time.Time
	Picked  bool // by the customer, not by the agent
	Events  []ApplicationEvent
	Runs    []Run
}

// ApplicationEvent is a change of state.
type ApplicationEvent struct {
	At            time.Time
	From, To      string
	Actor, Reason string
}

// Run is one try in the browser.
type Run struct {
	ID       uuid.UUID
	Runner   string
	System   string
	Host     string
	Outcome  string
	Started  time.Time
	Finished *time.Time
	Steps    int
	LastStep string
}

// ApplicationFilter narrows the list of failed applications.
type ApplicationFilter struct {
	System string
	Reason string
	UserID *uuid.UUID
	Failed bool // only those that stopped or are unclear
	Cursor string
	Limit  int
}

// ApplicationStore reads applications. Reasons come as the runner wrote them; the service turns them into codes.
type ApplicationStore interface {
	Applications(ctx context.Context, f ApplicationFilter, after *Position, limit int) ([]ApplicationRow, error)
	Application(ctx context.Context, id uuid.UUID) (Application, error)
}

// Stops that count as a failure of getafjob, as application.Stop names them. The others wait for the customer or were
// meant.
var failures = []string{"technical", "form", "refused", "external"}

// stop turns the reason of a stop into its code. Reasons are free text and may name what the form asked, so nothing
// but the code leaves this package.
func (s *Service) stop(reason string) string {
	if reason == "" || s.o.Stop == nil {
		return ""
	}
	return s.o.Stop(reason)
}

// Systems returns how applications fared by system, the one with most stops first. It adds up the figures per day, so
// today is as old as the last count (a few minutes).
func (s *Service) Systems(ctx context.Context, from, to time.Time) ([]System, error) {
	list, err := s.store.Figures(ctx, s.day(from), s.day(to), systemPrefix)
	if err != nil {
		return nil, err
	}
	by, why := map[string]*System{}, map[string]map[string]int{}
	for _, f := range list {
		name, cause, _ := strings.Cut(f.Label, "|")
		x := by[name]
		if x == nil {
			x = &System{Name: name}
			by[name], why[name] = x, map[string]int{}
		}
		if n := len(x.Course); n == 0 || !x.Course[n-1].Day.Equal(f.Day) {
			x.Course = append(x.Course, Progress{Day: f.Day})
		}
		today := &x.Course[len(x.Course)-1]
		switch f.Metric {
		case systemReached:
			x.Reached += f.Value
		case systemFilled:
			x.Filled += f.Value
		case systemSent:
			x.Sent += f.Value
			today.Sent += f.Value
		case systemConfirmed:
			x.Confirmed += f.Value
		case systemUnclear:
			x.Unclear += f.Value
		case systemStopped:
			x.Stopped += f.Value
			today.Stopped += f.Value
			why[name][cause] += f.Value
		}
	}
	out := make([]System, 0, len(by))
	for name, x := range by {
		for c, n := range why[name] {
			x.Why = append(x.Why, Cause{c, n})
		}
		slices.SortFunc(x.Why, func(a, b Cause) int { return cmp.Or(b.Count-a.Count, cmp.Compare(a.Code, b.Code)) })
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b System) int {
		return cmp.Or(b.Stopped-a.Stopped, b.Sent-a.Sent, cmp.Compare(a.Name, b.Name))
	})
	return out, nil
}

// searchSteps bounds how many pages Applications reads to fill one whose filter only the code can check.
const searchSteps = 10

// Applications returns applications, the last changed first. With Failed only those that stopped for a reason of ours or
// of the form, or are unclear.
func (s *Service) Applications(ctx context.Context, f ApplicationFilter) (rows []ApplicationRow, next string, err error) {
	n, after := pageSize(f.Limit), position(f.Cursor)
	for range searchSteps {
		list, err := s.store.Applications(ctx, f, after, pageMax)
		if err != nil {
			return nil, "", err
		}
		for _, x := range list {
			p := x.position()
			after = &p
			x.Reason = s.stop(x.Reason)
			if f.Reason != "" && x.Reason != f.Reason || f.Failed && x.State != "submit_unknown" && !slices.Contains(failures, x.Reason) {
				continue
			}
			if rows = append(rows, x); len(rows) > n {
				return rows[:n], rows[n-1].position().cursor(), nil
			}
		}
		if len(list) < pageMax {
			return rows, "", nil
		}
	}
	return rows, after.cursor(), nil
}

func (r ApplicationRow) position() Position {
	return Position{r.At.UTC().Format(time.RFC3339Nano), r.ID.String()}
}

// Application returns one application without contents; ErrNotFound.
func (s *Service) Application(ctx context.Context, id uuid.UUID) (Application, error) {
	a, err := s.store.Application(ctx, id)
	a.Reason = s.stop(a.Reason)
	for i := range a.Events {
		a.Events[i].Reason = s.stop(a.Events[i].Reason)
	}
	return a, err
}
