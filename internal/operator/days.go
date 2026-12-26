package operator

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// Figures kept per day (metrics_daily.metric). Counted ones add up over days, the others are the state at the day's end.
const (
	FigureVisits      = "visits"     // start page opened by visitors
	FigureTried       = "tried"      // CVs of visitors
	FigureSignUps     = "sign_ups"   // new accounts
	FigureDeleted     = "deleted"    // accounts gone
	FigureActivated   = "activated"  // agents switched on for the first time
	FigureFirstSent   = "first_sent" // accounts whose first application went out
	FigureSent        = "sent"
	FigureConfirmed   = "confirmed"
	FigureInvited     = "invited"
	FigureDeclined    = "declined"
	FigureStopped     = "stopped"
	FigureOrdered     = "ordered"  // new contracts
	FigureCanceled    = "canceled" // contracts ended or given notice
	FigureWithdrawn   = "withdrawn"
	FigureRefunded    = "refunded"     // cents
	FigureAccounts    = "accounts"     // state
	FigureAgents      = "agents"       // state
	FigurePaying      = "paying"       // state
	FigureRevenue     = "revenue"      // state: cents a month of all running contracts
	FigureAlone       = "alone"        // sent without a question or approval
	FigureFast        = "fast"         // sent within 24 hours after the job was found
	FigureToSent      = "to_sent"      // median minutes from finding a job to sending
	FigureToFirst     = "to_first"     // median minutes from the account to the first application
	FigureFirstAnswer = "first_answer" // support: median minutes to the first answer
	FigureJobsNew     = "jobs_new"     // the search: jobs found
	FigureJobsOpen    = "jobs_open"    // state: open jobs
	FigureJobsDelay   = "jobs_delay"   // median minutes from publishing a job to finding it
	FigureSourcesOK   = "sources_ok"   // state: percent of the sources read regularly that could be read last time
)

// Day are the figures of one day. Known tells a figure that was not measured from a zero.
type Day struct {
	Day     time.Time
	Figures map[string]int
}

// Known reports whether a figure was measured on that day.
func (d Day) Known(figure string) bool { _, ok := d.Figures[figure]; return ok }

// Quality is one of the figures that show whether getafjob is better than others (audit, competition.md section 6).
type Quality struct {
	Code     string
	Value    float64
	Of       int  // how many cases it is measured on
	Measured bool // false: there is no data for it yet
	Goal     float64
	AtMost   bool // the goal is an upper limit
}

// Figures per application system; the label is its name, for stops followed by "|" and the code of the cause.
const (
	systemPrefix    = "system_"
	systemReached   = "system_reached"
	systemFilled    = "system_filled"
	systemSent      = "system_sent"
	systemConfirmed = "system_confirmed"
	systemUnclear   = "system_unclear"
	systemStopped   = "system_stopped"
)

// Figure is one stored value.
type Figure struct {
	Day           time.Time
	Metric, Label string
	Value         int
}

// Stopped is how many applications of a system stopped for a reason, as the runner wrote it.
type Stopped struct {
	System, Reason string
	Count          int
}

// DayStore keeps the figures.
type DayStore interface {
	// Measure counts the figures of the span; states as they are now only when now is in it.
	Measure(ctx context.Context, from, to, now time.Time) ([]Figure, []Stopped, error)
	// SaveDay writes the figures of a day anew; SaveFigures only those given.
	SaveDay(ctx context.Context, day time.Time, list []Figure) error
	SaveFigures(ctx context.Context, day time.Time, list []Figure) error
	// AddCounts adds to the counted figures of a day.
	AddCounts(ctx context.Context, day time.Time, counts map[string]int) error
	// Figures returns the values of the days from from to to whose metric begins with prefix, by day.
	Figures(ctx context.Context, from, to time.Time, prefix string) ([]Figure, error)
	// Began is when the first account was made, and LastDay the last day that was measured; zero: none.
	Began(ctx context.Context) (began, last time.Time, err error)
	Quality(ctx context.Context, since, now time.Time) (QualityBasis, error)
}

// FigureSource measures figures of another package for a span, such as the time to the first answer of support.
type FigureSource func(ctx context.Context, from, to time.Time) (map[string]int, error)

// AddFigures adds a source. Call it while wiring, before the first count.
func (s *Service) AddFigures(src FigureSource) { s.figures = append(s.figures, src) }

// day is the calendar day of a time in the zone of the service, as a date without a zone.
func (s *Service) day(at time.Time) time.Time {
	y, m, d := at.In(s.o.Zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// span is when a day begins and ends in the zone of the service.
func (s *Service) span(day time.Time) (from, to time.Time) {
	y, m, d := day.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, s.o.Zone), time.Date(y, m, d+1, 0, 0, 0, 0, s.o.Zone)
}

// Days returns the figures per day, oldest first, without gaps. Today is as old as the last count (a few minutes).
func (s *Service) Days(ctx context.Context, from, to time.Time) ([]Day, error) {
	first, last := s.day(from), s.day(to)
	list, err := s.store.Figures(ctx, first, last, "")
	if err != nil {
		return nil, err
	}
	by := map[time.Time]map[string]int{}
	for _, f := range list {
		if f.Label != "" || strings.HasPrefix(f.Metric, qualityPrefix) {
			continue
		}
		if by[f.Day] == nil {
			by[f.Day] = map[string]int{}
		}
		by[f.Day][f.Metric] = f.Value
	}
	var out []Day
	for d := first; !d.After(last) && len(out) < maxDays; d = d.AddDate(0, 0, 1) {
		out = append(out, Day{Day: d, Figures: by[d]})
	}
	return out, nil
}

// maxDays bounds a span of days: ten years.
const maxDays = 3660

// CountDays measures today and yesterday, and on the first run every day since the first account. Days of the past can
// only be measured as far as their data is still there: deleted accounts and what the state was then are missing.
func (s *Service) CountDays(ctx context.Context) error {
	now := s.now()
	today := s.day(now)
	began, last, err := s.store.Began(ctx)
	if err != nil {
		return err
	}
	from := today.AddDate(0, 0, -1)
	if last.IsZero() && !began.IsZero() {
		from = s.day(began)
	} else if !last.IsZero() && last.Before(from) {
		from = last
	}
	var errs []error
	for d := from; !d.After(today); d = d.AddDate(0, 0, 1) {
		if err := s.countDay(ctx, d, now); err != nil {
			if ctx.Err() != nil {
				return err
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, s.countQuality(ctx, now), s.store.EndGifts(ctx, now), s.store.FindHelp(ctx, now))...)
}

func (s *Service) countDay(ctx context.Context, day, now time.Time) error {
	from, to := s.span(day)
	list, stopped, err := s.store.Measure(ctx, from, to, now)
	if err != nil {
		return err
	}
	all, causes := 0, map[string]int{}
	for _, x := range stopped {
		if code := s.stop(x.Reason); slices.Contains(failures, code) {
			causes[x.System+"|"+code] += x.Count
			all += x.Count
		}
	}
	list = append(list, Figure{Metric: FigureStopped, Value: all})
	for label, n := range causes {
		list = append(list, Figure{Metric: systemStopped, Label: label, Value: n})
	}
	var errs []error
	for _, src := range s.figures {
		m, err := src(ctx, from, to)
		errs = append(errs, err)
		for k, v := range m {
			list = append(list, Figure{Metric: k, Value: v})
		}
	}
	return errors.Join(append(errs, s.store.SaveDay(ctx, day, list))...)
}

// QualityBasis is what the ten figures are computed from.
type QualityBasis struct {
	Forms, FormsClear   int // forms of fitting jobs, and those without an open question
	Read, Reachable     int // forms that could be read, of those looked at
	Sent, Confirmed     int // sent at least a day ago, and those confirmed since
	Invited             int
	Found, Fast, ToSent int // applications of the agent with a known posting time, those within 24 hours, median minutes
	Twice, Crowded      int // the same job sent twice; companies with more than two applications of a person in 30 days
	First, ToFirst      int // accounts with a first application, median minutes to it
	Withdrawn, Slow     int // withdrawals, and those paid back later than after two days
	Judged, Kept        int // jobs the agent chose that a user approved or threw out themselves, and those they approved
}

// qualityPrefix begins the names under which the basis is stored: it is counted with the figures of the day, because
// it reads a month of everything.
const qualityPrefix = "quality_"

func (b *QualityBasis) parts() map[string]*int {
	return map[string]*int{"forms": &b.Forms, "forms_clear": &b.FormsClear, "read": &b.Read, "reachable": &b.Reachable, "sent": &b.Sent,
		"confirmed": &b.Confirmed, "invited": &b.Invited, "found": &b.Found, "fast": &b.Fast, "to_sent": &b.ToSent, "twice": &b.Twice,
		"crowded": &b.Crowded, "first": &b.First, "to_first": &b.ToFirst, "withdrawn": &b.Withdrawn, "slow": &b.Slow, "judged": &b.Judged, "kept": &b.Kept}
}

// countQuality stores the basis over the last 30 days.
func (s *Service) countQuality(ctx context.Context, now time.Time) error {
	b, err := s.store.Quality(ctx, now.AddDate(0, 0, -30), now)
	if err != nil {
		return err
	}
	var list []Figure
	for name, v := range b.parts() {
		list = append(list, Figure{Metric: qualityPrefix + name, Value: *v})
	}
	return s.store.SaveFigures(ctx, s.day(now), list)
}

// Quality returns the figures of audit section 6 over the last 30 days, also those without data. They are as old as the
// last count (a few minutes).
func (s *Service) Quality(ctx context.Context) ([]Quality, error) {
	now := s.now()
	list, err := s.store.Figures(ctx, s.day(now).AddDate(0, 0, -1), s.day(now), qualityPrefix)
	if err != nil {
		return nil, err
	}
	var b QualityBasis
	parts := b.parts()
	for _, f := range list { // by day, so today's wins
		if v := parts[strings.TrimPrefix(f.Metric, qualityPrefix)]; v != nil {
			*v = f.Value
		}
	}
	share := func(n, of int) float64 {
		if of == 0 {
			return 0
		}
		return 100 * float64(n) / float64(of)
	}
	out := []Quality{
		{Code: "forms_wrong", Goal: 1, AtMost: true}, // only a person who compares form and profile can tell
		{Code: "forms_clear", Value: share(b.FormsClear, b.Forms), Of: b.Forms, Goal: 80},
		{Code: "forms_reached", Value: share(b.Read, b.Reachable), Of: b.Reachable, Goal: 95},
		{Code: "confirmed", Value: share(b.Confirmed, b.Sent), Of: b.Sent, Goal: 95},
		{Code: "minutes_to_sent", Value: float64(b.ToSent), Of: b.Found, Goal: 120, AtMost: true},
		{Code: "within_a_day", Value: share(b.Fast, b.Found), Of: b.Found, Goal: 90},
		{Code: "matches_fitting", Value: share(b.Kept, b.Judged), Of: b.Judged, Goal: 92}, // the users are the judges
		{Code: "sent_twice", Value: float64(b.Twice), Of: b.Sent, AtMost: true},
		{Code: "company_crowded", Value: float64(b.Crowded), Of: b.Sent, AtMost: true},
		{Code: "invited", Value: share(b.Invited, b.Sent), Of: b.Sent, Goal: 5},
		{Code: "minutes_to_first", Value: float64(b.ToFirst), Of: b.First, Goal: 10, AtMost: true},
		{Code: "refund_late", Value: float64(b.Slow), Of: b.Withdrawn, AtMost: true},
		{Code: "disputes", Goal: 0.5, AtMost: true}, // the payment provider does not tell us yet
	}
	for i := range out {
		out[i].Measured = out[i].Of > 0
	}
	days, err := s.Days(ctx, now.AddDate(0, 0, -30), now)
	if err != nil {
		return nil, err
	}
	answer := Quality{Code: "first_answer", Goal: 8 * 60, AtMost: true}
	for _, d := range days {
		if d.Known(FigureFirstAnswer) {
			answer.Value += float64(d.Figures[FigureFirstAnswer])
			answer.Of++
		}
	}
	if answer.Of > 0 {
		answer.Measured, answer.Value = true, answer.Value/float64(answer.Of)
	}
	return append(out, answer), nil
}

// counter collects counted figures between two writes.
type counter struct {
	mu sync.Mutex
	n  map[string]int
}

// Count adds one to a counted figure of today. It costs nothing: FlushCounts writes them now and then.
func (s *Service) Count(figure string) {
	s.counts.mu.Lock()
	defer s.counts.mu.Unlock()
	if s.counts.n == nil {
		s.counts.n = map[string]int{}
	}
	s.counts.n[figure]++
}

// FlushCounts writes what was counted since the last time; what cannot be written waits for the next time.
func (s *Service) FlushCounts(ctx context.Context) error {
	s.counts.mu.Lock()
	n := s.counts.n
	s.counts.n = nil
	s.counts.mu.Unlock()
	if len(n) == 0 {
		return nil
	}
	err := s.store.AddCounts(ctx, s.day(s.now()), n)
	if err != nil {
		s.counts.mu.Lock()
		defer s.counts.mu.Unlock()
		if s.counts.n == nil {
			s.counts.n = map[string]int{}
		}
		for k, v := range n {
			s.counts.n[k] += v
		}
	}
	return err
}
