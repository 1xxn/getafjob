package web

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
	"github.com/1xxn/getafjob/internal/web/views"
)

// SystemFacts describe the running installation.
type SystemFacts struct {
	Postgres        string
	Migration       int64
	EgressProxy     bool
	EgressReachable *bool // nil: not checked (no proxy configured)
	Mail            bool
	Inbox           bool // the service receives mails itself: the part "mail" has to run
	PublicURL       string
	Backups         []BackupKind // empty: none recorded
}

// SystemService reports SystemFacts.
type SystemService interface {
	Facts(ctx context.Context) (SystemFacts, error)
}

// BackupKind is one part of the backups: when it worked last, and what went wrong since.
type BackupKind struct {
	Kind  string // dump, base, wal, keys, files or check
	Last  time.Time
	Bytes int64
	Error string
}

func (s *Server) operationRoutes() []operatorRoute {
	list := []operatorRoute{
		{pattern: "GET /admin/operation", handle: s.consoleOperation},
		{pattern: "GET /admin/operation/errors", handle: s.consoleErrors},
		{pattern: "POST /admin/operation/errors/{id}/solved", code: operator.CodeSolved, own: true, handle: s.errorSolved},
		{pattern: "GET /admin/operation/mails", handle: s.consoleMails},
		{pattern: "POST /admin/operation/maintenance", code: "admin.maintenance_changed", fresh: true, handle: s.adminMaintenance},
		{pattern: "POST /admin/operation/sending", code: "admin.sending_changed", fresh: true, handle: s.sendingSwitch},
	}
	if s.Ops != nil {
		list = append(list, operatorRoute{pattern: "POST /admin/operation/work/{id}/retry", code: "admin.job_retried", handle: s.workRetry},
			operatorRoute{pattern: "POST /admin/operation/plan", code: "admin.job_started", limited: true, handle: s.planNow})
	}
	return list
}

// consoleOperation answers whether everything runs: the parts, the work, the runners, what failed, and the server.
func (s *Server) consoleOperation(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, now := r.Context(), time.Now()
	bi := buildinfo.Get()
	d := views.OperationData{Name: u.DisplayName, Now: now, Version: bi.Version, Commit: bi.Commit, HasWork: s.Ops != nil}
	var err error
	if d.Runners, err = s.Operator.Runners(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if s.System != nil {
		f, err := s.System.Facts(ctx)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Server = views.ServerFacts{Postgres: f.Postgres, Migration: f.Migration, URL: f.PublicURL, Proxy: f.EgressProxy, ProxyAnswers: f.EgressReachable, Mail: f.Mail, Inbox: f.Inbox}
		for _, x := range f.Backups {
			d.Server.Backups = append(d.Server.Backups, views.BackupKind(x))
		}
	}
	if s.Ops != nil {
		if err := s.operationWork(ctx, now, &d); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	if s.Maintenance != nil {
		st, err := s.Maintenance.State(ctx)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Maintenance = &st
	}
	s.render(w, r, http.StatusOK, views.Operation(d))
}

// operationWork reads the work in the background: by purpose, what failed, which parts run and what the runners can do.
func (s *Server) operationWork(ctx context.Context, now time.Time, d *views.OperationData) error {
	parts, err := s.Ops.Parts(ctx)
	if err != nil {
		return err
	}
	d.Parts = parts
	work, err := s.Ops.Work(ctx, now)
	if err != nil {
		return err
	}
	for _, x := range work {
		p := views.WorkPurpose(x.Kind)
		i := slices.IndexFunc(d.Work, func(y views.WorkRow) bool { return y.Purpose == p })
		if i < 0 {
			d.Work = append(d.Work, views.WorkRow{Purpose: p})
			i = len(d.Work) - 1
		}
		y := &d.Work[i]
		y.Waiting, y.Running, y.Failed, y.Done = y.Waiting+x.Waiting, y.Running+x.Running, y.Failed+x.Failed, y.Done+x.Done
		if !x.Oldest.IsZero() && (y.Oldest.IsZero() || x.Oldest.Before(y.Oldest)) {
			y.Oldest = x.Oldest
		}
	}
	failures, err := s.Ops.Failures(ctx, 12)
	if err != nil {
		return err
	}
	for _, x := range failures {
		d.Failures = append(d.Failures, views.WorkFailure(x))
	}
	l, err := s.Ops.Load(ctx, now)
	d.Load = views.RunLoad(l)
	return err
}

// adminMaintenance turns the maintenance mode on (with an optional note for visitors) or off.
func (s *Server) adminMaintenance(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Maintenance == nil {
		s.notFound(w, r, u)
		return
	}
	on := r.PostFormValue("on") == "1"
	message := maintenance.CleanMessage(r.PostFormValue("message"))
	if err := s.Maintenance.Set(r.Context(), on, message); err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "on", on)
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}

// sendingSwitch holds back all applications, or lets them go again.
func (s *Server) sendingSwitch(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Maintenance == nil {
		s.notFound(w, r, u)
		return
	}
	hold := r.PostFormValue("hold") == "1"
	do, key := s.Maintenance.Release, "flash.console.sending_on"
	if hold {
		do, key = s.Maintenance.Hold, "flash.console.sending_off"
	}
	if err := do(r.Context()); err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "hold", hold)
	s.flashed(w, r, key, "/admin/operation")
}

func (s *Server) workRetry(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathNumber(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	key := "flash.console.retried"
	if err := s.Ops.Retry(r.Context(), id); err != nil { // it may have finished meanwhile
		s.Logger.WarnContext(r.Context(), "work not started again", "job", id, "err", err)
		logNothing(r)
		key = "flash.console.retried_failed"
	}
	logDetail(r, "job", id)
	s.flashed(w, r, key, "/admin/operation#failed")
}

// planNow chooses the next applications of everybody at once.
func (s *Server) planNow(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if err := s.Ops.PlanNow(r.Context()); err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "do", "plan")
	s.flashed(w, r, "flash.console.planned", "/admin/operation")
}

// consoleErrors lists errors of the service, once per place and cause.
func (s *Server) consoleErrors(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	d := views.ErrorsData{Name: u.DisplayName, List: list(r, "state", "q")}
	var err error
	d.Rows, d.List.Next, err = s.Operator.Faults(ctx, operator.FaultFilter{Query: d.List.Get("q"), Open: d.List.Get("state") == "" && d.List.Get("q") == "", Cursor: r.URL.Query().Get("after")})
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.Errors(d))
}

func (s *Server) errorSolved(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathNumber(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	if err := s.Operator.Solve(r.Context(), u.ID, id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flashed(w, r, "flash.console.solved", "/admin/operation/errors")
}

// consoleMails lists the mails that went out: kind and result, never what they say.
func (s *Server) consoleMails(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	d := views.MailsData{Name: u.DisplayName, List: list(r, "bad")}
	bad := d.List.Get("bad") == "1"
	var err error
	d.Rows, d.List.Next, err = s.Operator.Mails(ctx, operator.MailFilter{Bad: bad, Cursor: r.URL.Query().Get("after")})
	if err == nil {
		d.LastBad, _, err = s.Operator.Mails(ctx, operator.MailFilter{Bad: true, Limit: 25})
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.Mails(d))
}
