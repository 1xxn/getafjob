package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/web/views"
)

// outcomes are the user's applications that went out, with what came of them.
func (s *Server) outcomes(ctx context.Context, u *identity.User) ([]application.Outcome, error) {
	if s.Apps == nil {
		return nil, nil
	}
	return s.Apps.Outcomes(ctx, u.ID)
}

// reportPage is one week in numbers: ?week=2026-12-21 names its Monday, this week without it.
func (s *Server) reportPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	list, err := s.outcomes(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	this := weekStart(ctx, time.Now())
	first := this
	if len(list) > 0 {
		first = weekStart(ctx, list[len(list)-1].Sent)
	}
	from := this
	if t, err := time.Parse(time.DateOnly, r.URL.Query().Get("week")); err == nil && !t.After(this) && !t.Before(first) {
		from = weekStart(ctx, t.Add(12*time.Hour))
	}
	d := report(ctx, list, from)
	d.Name = u.DisplayName
	if prev := from.AddDate(0, 0, -7); !prev.Before(first) {
		d.Prev = weekURL(prev)
	}
	if next := from.AddDate(0, 0, 7); next.Before(this) {
		d.Next = weekURL(next)
	} else if from.Before(this) {
		d.Next = "/report"
	}
	if d.Sent == 0 && from.Equal(this) {
		if d.Why, err = s.nothingSent(ctx, u); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, views.ReportPage(d))
}

func weekURL(monday time.Time) string { return "/report?week=" + monday.Format(time.DateOnly) }

// nothingSent says why nothing went out and what gets it going.
func (s *Server) nothingSent(ctx context.Context, u *identity.User) (*views.Why, error) {
	sc, err := s.scene(ctx, u)
	if err != nil {
		return nil, err
	}
	w := &views.Why{Text: idle(ctx, sc, nil), Go: views.Link{Text: T(ctx, "report.why.agent"), Href: "/"}}
	switch {
	case !sc.setUp():
		w.Go = views.Link{Text: T(ctx, "ask.setup.go"), Href: "/setup"}
	case sc.run.Mode == "off":
		w.Text = T(ctx, "report.why.off")
		w.Go = views.Link{Text: T(ctx, "ask.start.go"), Href: "/setup/apply"}
	case sc.waits() > 0:
		w.Text, w.Go = T(ctx, "report.why.waits", "n", sc.waits()), views.Link{Text: T(ctx, "report.why.see"), Href: "/applications"}
	case sc.fits.Total == 0 && sc.first == nil:
		w.Go = views.Link{Text: T(ctx, "agent.search_change"), Href: "/me"}
	}
	return w, nil
}

// inWeek reports whether something happened in the week that starts on monday, for the reader's clock.
func inWeek(ctx context.Context, at, monday time.Time) bool {
	return !at.IsZero() && weekStart(ctx, at).Equal(monday)
}

// report counts one week: what went out, and which companies answered in it.
func report(ctx context.Context, list []application.Outcome, from time.Time) views.ReportData {
	to := from.AddDate(0, 0, 7)
	var d views.ReportData
	perDay := map[string]int{}
	before, confirmed, invited, declined := 0, 0, 0, 0
	for _, o := range list {
		switch {
		case inWeek(ctx, o.Sent, from):
			d.Sent++
			perDay[o.Sent.In(views.Zone(ctx)).Format(time.DateOnly)]++
		case inWeek(ctx, o.Sent, from.AddDate(0, 0, -7)):
			before++
		}
		if inWeek(ctx, o.Confirmed, from) {
			confirmed++
		}
		at := o.Answered()
		if !inWeek(ctx, at, from) {
			continue
		}
		row := views.AppRow{ID: o.ID.String(), Title: o.Title, Company: o.Company, Key: "rejected", At: at}
		if at.Equal(o.Invited) {
			invited++
			row.Key, row.Good = "interview", true
		} else {
			declined++
		}
		row.Text = T(ctx, "report.did."+row.Key)
		d.News = append(d.News, row)
	}
	for i := range 7 {
		day := from.AddDate(0, 0, i)
		n := perDay[day.Format(time.DateOnly)]
		d.Max = max(d.Max, n)
		noon := day.Add(12 * time.Hour)
		d.Days = append(d.Days, views.ReportDay{Label: T(ctx, "time.day."+strconv.Itoa(int(day.Weekday()))), Full: views.Weekday(ctx, noon) + ", " + views.Date(ctx, noon), N: n})
	}
	slices.SortStableFunc(d.News, func(a, b views.AppRow) int { return b.At.Compare(a.At) })
	d.Numbers = []views.ReportNumber{{Key: "sent", N: d.Sent}, {Key: "confirmed", N: confirmed}, {Key: "invited", N: invited}, {Key: "declined", N: declined}}
	switch {
	case d.Sent == 0:
		d.Headline = T(ctx, "report.head_none")
	case invited > 0:
		d.Headline = T(ctx, "report.head_invited", "n", d.Sent, "invited", invited)
	default:
		d.Headline = T(ctx, "report.head", "n", d.Sent)
	}
	switch diff := d.Sent - before; {
	case before == 0 || diff == 0 || d.Sent == 0:
	case diff > 0:
		d.Before = T(ctx, "report.more", "n", diff)
	default:
		d.Before = T(ctx, "report.less", "n", -diff)
	}
	d.Week = T(ctx, "report.week", "from", views.Date(ctx, from.Add(12*time.Hour)), "to", views.Date(ctx, to.Add(-12*time.Hour)))
	d.Saved, d.SavedHow = saved(ctx, d.Sent), T(ctx, "report.saved_how", "min", notify.FormMinutes)
	return d
}

// saved is the time the forms would have taken by hand.
func saved(ctx context.Context, sent int) string {
	minutes := sent * notify.FormMinutes
	if minutes < 60 {
		return T(ctx, "report.saved_min", "min", minutes)
	}
	return T(ctx, "report.saved_hours", "h", minutes/60, "min", minutes%60)
}

const (
	resultWeeks = 12 // shown in the chart
	// enoughSent is how many applications a comparison needs in all, and enoughPart in each of its parts: with fewer a
	// difference is luck.
	enoughSent, enoughPart = 40, 10
)

// resultsPage is everything so far: how many went out, what companies answered, and what does better than the rest.
func (s *Server) resultsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	list, err := s.outcomes(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	var titles []string
	if s.Profile != nil {
		snap, err := s.Profile.Get(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		titles = snap.Preferences.Titles
	}
	d := results(ctx, list, titles, time.Now())
	d.Name = u.DisplayName
	if len(list) == 0 {
		if d.Why, err = s.nothingSent(ctx, u); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, views.ResultsPage(d))
}

func results(ctx context.Context, list []application.Outcome, titles []string, now time.Time) views.ResultsData {
	d := views.ResultsData{Headline: T(ctx, "results.head_none"), Sent: len(list)}
	if len(list) == 0 {
		return d
	}
	var confirmed, answered, invited int
	for _, o := range list {
		if !o.Confirmed.IsZero() {
			confirmed++
		}
		if !o.Answered().IsZero() {
			answered++
		}
		if !o.Invited.IsZero() {
			invited++
		}
	}
	d.Headline = T(ctx, "results.head", "n", len(list))
	if invited > 0 {
		d.Headline = T(ctx, "results.head_invited", "n", len(list), "invited", invited)
	}
	d.Lead = T(ctx, "results.since", "date", views.Date(ctx, list[len(list)-1].Sent))
	for _, x := range []struct {
		key string
		n   int
	}{{"sent", len(list)}, {"confirmed", confirmed}, {"answered", answered}, {"invited", invited}} {
		d.Stages = append(d.Stages, views.ResultStage{Key: x.key, N: x.n, Share: x.n * 100 / len(list)})
	}
	if days, ok := application.AnswerDays(list); ok {
		d.Days = T(ctx, "results.days", "n", days)
	}
	d.Saved, d.SavedHow = saved(ctx, len(list)), T(ctx, "report.saved_how", "min", notify.FormMinutes)
	d.Weeks, d.MaxWeek = resultsPerWeek(ctx, list, now)
	d.Splits = splits(ctx, list, titles)
	if len(d.Splits) == 0 {
		d.TooFew = T(ctx, "results.too_few", "n", enoughSent)
	}
	return d
}

func resultsPerWeek(ctx context.Context, list []application.Outcome, now time.Time) (out []views.ResultWeek, most int) {
	this, first := weekStart(ctx, now), weekStart(ctx, list[len(list)-1].Sent)
	if start := this.AddDate(0, 0, -7*(resultWeeks-1)); first.Before(start) {
		first = start
	}
	for monday := first; !monday.After(this); monday = monday.AddDate(0, 0, 7) {
		w := views.ResultWeek{Label: views.DayMonth(ctx, monday.Add(12*time.Hour)), Href: weekURL(monday)}
		for _, o := range list {
			if inWeek(ctx, o.Sent, monday) {
				w.Sent++
			}
			if inWeek(ctx, o.Invited, monday) {
				w.Invited++
			}
		}
		most = max(most, w.Sent)
		out = append(out, w)
	}
	return out, most
}

// splits compare parts of the applications by how many invitations came of them. Only comparisons with enough
// applications in every part show.
func splits(ctx context.Context, list []application.Outcome, titles []string) []views.ResultSplit {
	if len(list) < enoughSent {
		return nil
	}
	ways := []struct {
		key  string
		part func(application.Outcome) string // the label of its part, "" leaves the application out
	}{
		{"title", func(o application.Outcome) string {
			for _, t := range titles {
				if namesTitle(o.Title, t) {
					return t
				}
			}
			return T(ctx, "results.other_titles")
		}},
		{"fit", func(o application.Outcome) string { return views.JobRow{Score: o.Score}.Fit(ctx) }},
		{"speed", func(o application.Outcome) string {
			if o.Appeared.IsZero() {
				return ""
			}
			if o.Sent.Sub(o.Appeared) <= 48*time.Hour {
				return T(ctx, "results.fast")
			}
			return T(ctx, "results.slow")
		}},
		{"place", func(o application.Outcome) string {
			if o.Workplace == "" {
				return ""
			}
			return T(ctx, "workplace."+o.Workplace)
		}},
	}
	var out []views.ResultSplit
	for _, way := range ways {
		parts := map[string]*views.ResultPart{}
		for _, o := range list {
			label := way.part(o)
			if label == "" {
				continue
			}
			p := parts[label]
			if p == nil {
				p = &views.ResultPart{Label: label}
				parts[label] = p
			}
			p.Sent++
			if !o.Invited.IsZero() {
				p.Invited++
			}
		}
		split := views.ResultSplit{Key: way.key}
		for _, p := range parts {
			if p.Sent >= enoughPart {
				split.Parts = append(split.Parts, *p)
			}
		}
		if len(split.Parts) < 2 {
			continue
		}
		slices.SortFunc(split.Parts, func(a, b views.ResultPart) int {
			if x, y := a.Invited*b.Sent, b.Invited*a.Sent; x != y {
				return y - x
			}
			return strings.Compare(a.Label, b.Label)
		})
		out = append(out, split)
	}
	return out
}

// namesTitle reports that a posting has every word of a wanted title.
func namesTitle(posting, wanted string) bool {
	posting = strings.ToLower(posting)
	words := strings.Fields(strings.ToLower(wanted))
	return len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(posting, w) })
}
