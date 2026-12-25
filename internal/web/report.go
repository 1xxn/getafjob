package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/web/views"
)

// reportPage is one week in numbers: ?week=2026-12-21 names its Monday, this week without it.
func (s *Server) reportPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	this := weekStart(ctx, time.Now())
	from := this
	if t, err := time.Parse(time.DateOnly, r.URL.Query().Get("week")); err == nil && !t.After(this) && this.Sub(t) <= 28*24*time.Hour {
		from = weekStart(ctx, t.Add(12*time.Hour))
	}
	var o application.Overview
	if s.Apps != nil {
		var err error
		if o, err = s.Apps.Overview(ctx, u.ID); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	d := report(ctx, o, from)
	d.Name = u.DisplayName
	if prev := from.AddDate(0, 0, -7); !prev.Before(o.Since) || prev.AddDate(0, 0, 6).After(o.Since) && s.Apps != nil {
		d.Prev = "/report?week=" + prev.Format(time.DateOnly)
	}
	if from.Before(this) {
		d.Next = "/report"
		if next := from.AddDate(0, 0, 7); next.Before(this) {
			d.Next += "?week=" + next.Format(time.DateOnly)
		}
	}
	s.render(w, r, http.StatusOK, views.ReportPage(d))
}

// report counts one week: what went out, and which applications got their last answer in it.
func report(ctx context.Context, o application.Overview, from time.Time) views.ReportData {
	to := from.AddDate(0, 0, 7)
	var d views.ReportData
	sent := 0
	for i := range 7 {
		day := from.AddDate(0, 0, i)
		n := o.SubmitsByDay[day]
		sent += n
		d.Max = max(d.Max, n)
		noon := day.Add(12 * time.Hour)
		d.Days = append(d.Days, views.ReportDay{Label: T(ctx, "time.day."+strconv.Itoa(int(day.Weekday()))), Full: views.Weekday(ctx, noon) + ", " + views.Date(ctx, noon), N: n})
	}
	var confirmed, invited, declined int
	for _, a := range o.Apps {
		if at := a.UpdatedAt.In(views.Zone(ctx)); at.Format(time.DateOnly) < from.Format(time.DateOnly) || at.Format(time.DateOnly) >= to.Format(time.DateOnly) {
			continue
		}
		switch a.State {
		case application.Confirmed:
			confirmed++
			continue
		case application.Interview, application.Offer:
			invited++
		case application.Rejected:
			declined++
		default:
			continue
		}
		st := standOf(a, o.ParkReasons[a.ID], false)
		_, key := st.status()
		d.News = append(d.News, views.AppRow{ID: a.ID.String(), Title: a.Title, Company: a.Company, Key: key, Text: st.words(ctx), Good: a.State != application.Rejected, At: a.UpdatedAt})
	}
	slices.SortStableFunc(d.News, func(a, b views.AppRow) int { return b.At.Compare(a.At) })
	d.Numbers = []views.ReportNumber{{Key: "sent", N: sent}, {Key: "confirmed", N: confirmed + invited}, {Key: "invited", N: invited}, {Key: "declined", N: declined}}
	switch {
	case sent == 0:
		d.Headline = T(ctx, "report.head_none")
	case invited > 0:
		d.Headline = T(ctx, "report.head_invited", "n", sent, "invited", invited)
	default:
		d.Headline = T(ctx, "report.head", "n", sent)
	}
	d.Week = T(ctx, "report.week", "from", views.Date(ctx, from.Add(12*time.Hour)), "to", views.Date(ctx, to.Add(-12*time.Hour)))
	minutes := sent * notify.FormMinutes
	d.Saved = T(ctx, "report.saved_hours", "h", minutes/60, "min", minutes%60)
	if minutes < 60 {
		d.Saved = T(ctx, "report.saved_min", "min", minutes)
	}
	d.SavedHow = T(ctx, "report.saved_how", "min", notify.FormMinutes)
	return d
}
