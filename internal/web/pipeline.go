package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

// appPhases are the columns of the application board and the filters of the list (ADR 0036).
var appPhases = []string{"planned", "in_progress", "sent", "interview", "offer", "closed"}

// appPhase is where an application stands; saved jobs (discovered, matched) have none: they belong to Jobs.
func appPhase(st application.State, reasonKey string) string {
	switch st {
	case application.Queued:
		return "planned"
	case application.Running, application.Submitting, application.NeedsInput, application.Failed,
		application.SubmitUnknown:
		return "in_progress"
	case application.Parked:
		if notSent[reasonKey] {
			return "closed"
		}
		return "in_progress"
	case application.Submitted, application.Confirmed:
		return "sent"
	case application.Interview:
		return "interview"
	case application.Offer:
		return "offer"
	case application.Rejected, application.Withdrawn, application.Skipped:
		return "closed"
	default:
		return ""
	}
}

// notSent are the park reasons of applications getafjob did not send on purpose.
var notSent = map[string]bool{"dash.park.excluded": true, "dash.park.duplicate": true, "dash.park.company": true,
	"dash.park.email": true, "dash.park.external": true}

// plStages are the moves the user makes from "sent" on, and the event of each.
var plStages = []struct {
	Key string
	Ev  application.Event
}{
	{"sent", application.EvSubmitted}, {"interview", application.EvInterview}, {"offer", application.EvOffer},
	{"rejected", application.EvReject}, {"withdrawn", application.EvWithdraw},
}

// appLine says where an application stands beyond its phase: what it asks of the user (with the link to answer
// on Start), or a short state such as paused, being sent, confirmed or not sent.
func appLine(ctx context.Context, id uuid.UUID, st application.State, reasonKey string) (need, needHref, line string) {
	if kind, ok := needsKind(st, reasonKey); ok && kind != views.NeedRunning {
		return views.T(ctx, "start.kind."+string(kind)), "/?app=" + id.String(), ""
	}
	switch {
	case st == application.Running || st == application.Submitting:
		return "", "", views.T(ctx, "start.line."+string(st))
	case st == application.Failed || (st == application.Parked && reasonKey != "dash.park.user" && !notSent[reasonKey]):
		return "", "", views.T(ctx, "apps.line.unfinished")
	case st == application.Queued || (st == application.Parked && !notSent[reasonKey]):
		return "", "", views.T(ctx, "apps.line.paused")
	case st == application.Confirmed:
		return "", "", views.T(ctx, "apps.state.confirmed")
	case st == application.Rejected:
		return "", "", views.T(ctx, "apps.move.rejected")
	case st == application.Withdrawn:
		return "", "", views.T(ctx, "apps.move.withdrawn")
	case st == application.Skipped || st == application.Parked:
		return "", "", views.T(ctx, "apps.line.not_sent")
	}
	return "", "", ""
}

// stagePhase is the column a move ends in.
func stagePhase(stage string) string {
	if stage == "rejected" || stage == "withdrawn" {
		return "closed"
	}
	return stage
}

// plMoves lists the moves an application may make; the state machine decides.
func plMoves(st application.State) []string {
	var out []string
	for _, s := range plStages {
		if stagePhase(s.Key) == appPhase(st, "") && s.Key != "rejected" && s.Key != "withdrawn" {
			continue
		}
		if _, err := application.Next(st, s.Ev); err == nil {
			out = append(out, s.Key)
		}
	}
	return out
}

// applicationsBoard shows every application by phase; the list view is the other way to see them.
func (s *Server) applicationsBoard(w http.ResponseWriter, r *http.Request, u *identity.User) {
	d, err := s.buildBoard(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if partial(r) {
		s.render(w, r, http.StatusOK, views.AppsBoard(d))
		return
	}
	s.render(w, r, http.StatusOK, views.ApplicationsBoardPage(d))
}

// pipelineRedirect sends the old pipeline and tracker to Applications; the table became the list.
func pipelineRedirect(w http.ResponseWriter, r *http.Request) {
	to := "/applications"
	if r.URL.Query().Get("view") == "table" {
		to += "?view=list"
	}
	http.Redirect(w, r, to, http.StatusMovedPermanently)
}

// pipelineMove moves a card to another stage; a move the state machine refuses changes nothing.
func (s *Server) pipelineMove(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	appID, err := uuid.Parse(r.PostFormValue("id"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	stage, status := r.PostFormValue("stage"), ""
	for _, st := range plStages {
		if st.Key != stage {
			continue
		}
		if _, err := s.Apps.Fire(r.Context(), u.ID, appID, st.Ev, application.ActorUser, map[string]any{"source": "pipeline"}); err == nil {
			status = views.T(r.Context(), "pl.moved_to", "stage", views.T(r.Context(), "apps.move."+st.Key))
		} else {
			status = views.T(r.Context(), "pl.not_moved")
		}
	}
	if !partial(r) {
		http.Redirect(w, r, "/applications", http.StatusSeeOther)
		return
	}
	d, err := s.buildBoard(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Status = status
	s.render(w, r, http.StatusOK, views.AppsBoard(d))
}

// pipelineCard renders one card for the drawer.
func (s *Server) pipelineCard(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if c, ok := s.pipelineCardData(w, r, u); ok {
		s.render(w, r, http.StatusOK, views.PipelineCardDetail(c, ""))
	}
}

// pipelineICS hands out the interview as a calendar entry.
func (s *Server) pipelineICS(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	c, ok := s.pipelineCardData(w, r, u)
	if !ok {
		return
	}
	if c.InterviewAt == nil {
		s.notFound(w, r, u)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="interview.ics"`)
	_, _ = w.Write([]byte(interviewICS(c, time.Now())))
}

// interviewICS writes one VEVENT of an hour (RFC 5545).
func interviewICS(c views.PLCard, now time.Time) string {
	const f = "20060102T150405Z"
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//getafjob//pipeline//EN", "BEGIN:VEVENT",
		"UID:" + c.ID + "@getafjob", "DTSTAMP:" + now.UTC().Format(f), "DTSTART:" + c.InterviewAt.UTC().Format(f),
		"DURATION:PT1H", "SUMMARY:" + icsText("Interview: "+c.Title+", "+c.Company), "END:VEVENT", "END:VCALENDAR"}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// icsText escapes a text value: backslash, semicolon, comma and line breaks.
func icsText(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`).Replace(s)
}

func (s *Server) pipelineCardData(w http.ResponseWriter, r *http.Request, u *identity.User) (views.PLCard, bool) {
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return views.PLCard{}, false
	}
	apps, err := s.Apps.Pipeline(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return views.PLCard{}, false
	}
	for _, a := range apps {
		if a.ID == appID {
			c := s.plCard(r.Context(), u.ID, a)
			c.Phase = appPhase(a.State, "")
			return c, true
		}
	}
	s.notFound(w, r, u)
	return views.PLCard{}, false
}

func (s *Server) buildBoard(ctx context.Context, u *identity.User) (views.PipelineData, error) {
	d := views.PipelineData{Name: u.DisplayName}
	for _, p := range appPhases {
		d.Columns = append(d.Columns, views.PLColumn{Key: p})
	}
	if s.Apps == nil {
		return d, nil
	}
	add := func(c views.PLCard) {
		for i := range d.Columns {
			if d.Columns[i].Key == c.Phase {
				d.Columns[i].Cards = append(d.Columns[i].Cards, c)
				d.Total++
			}
		}
	}
	queue := s.queueRows(ctx, u.ID)
	for i, q := range queue { // planned, in the order they start
		add(views.PLCard{ID: q.AppID, JobID: q.JobID, Title: q.Title, Company: q.Company, Phase: "planned",
			Paused: q.Paused, First: i == 0, Last: i == len(queue)-1})
	}
	apps, reasons, err := s.Apps.List(ctx, u.ID)
	if err != nil {
		return d, err
	}
	for _, a := range apps {
		reasonKey := ""
		if a.State == application.Parked {
			reasonKey = parkReasonKey(reasons[a.ID])
		}
		phase := appPhase(a.State, reasonKey)
		if phase == "" || phase == "planned" {
			continue
		}
		c := s.plCard(ctx, u.ID, a)
		c.Phase = phase
		c.Need, c.NeedHref, c.Line = appLine(ctx, a.ID, a.State, reasonKey)
		c.Tracked = phase == "sent" || phase == "interview" || phase == "offer" ||
			a.State == application.Rejected || a.State == application.Withdrawn
		if !c.Tracked {
			c.Moves = nil
		}
		add(c)
	}
	return d, nil
}

func (s *Server) plCard(ctx context.Context, userID uuid.UUID, a application.PipelineApplication) views.PLCard {
	c := views.PLCard{ID: a.ID.String(), JobID: a.JobID, Title: a.Title, Company: a.Company, Location: a.Location,
		State: string(a.State), Moves: plMoves(a.State), Score: a.Score, Salary: a.SalaryDiscussed,
		Notes: a.Notes, InterviewAt: a.InterviewAt, FollowUpAt: a.FollowUpAt, URL: webLink(a.URL), Updated: a.UpdatedAt}
	if s.Tracking != nil {
		if sugs, err := s.Tracking.SuggestionsForApplication(ctx, userID, a.ID); err == nil {
			for _, sg := range sugs {
				if sg.Status == tracking.SuggestionPending {
					c.Mail, c.MailID = "tracker.email."+string(sg.Category), sg.ID.String()
					c.MailFrom, c.MailSubject = sg.MessageFrom, sg.MessageSubject
					break
				}
			}
		}
	}
	return c
}
