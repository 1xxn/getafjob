package gateway

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/runner/ats"
	"github.com/1xxn/getafjob/internal/runner/engine"
)

// FormField is a field of an application form as the page shows it, never with a value.
type FormField struct {
	Label     string
	Kind      string
	Options   []string
	Required  bool
	Hint      string
	Section   string
	Name      string
	HTMLID    string
	InputType string
	Multiple  bool
	MaxLength int
}

// FormSink keeps what runs see of the form of a job, for everyone whose job it is. State is read, none, blocked or
// account (engine.FormState); fields are all fields seen so far in the run.
type FormSink interface {
	FormSeen(ctx context.Context, jobID int64, state string, fields []FormField) error
}

// maxFormFields bounds what a run may report of one form.
const maxFormFields = 400

// ReportForm keeps what a run saw of the application form.
func (s *Server) ReportForm(ctx context.Context, req *runnerv1.ReportFormRequest) (*runnerv1.ReportFormResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	state := engine.FormState(req.GetState())
	switch state {
	case engine.FormRead, engine.FormNone, engine.FormBlocked, engine.FormAccount:
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "unknown form state")
	}
	if len(req.GetFields()) > maxFormFields {
		return nil, connect.NewError(connect.CodeInvalidArgument, "too many fields")
	}
	res := &runnerv1.ReportFormResponse{}
	if s.Forms == nil {
		return res, nil
	}
	job, err := s.jobOf(ctx, ref)
	if err != nil {
		return nil, err
	}
	fields := make([]FormField, len(req.GetFields()))
	for i, f := range req.GetFields() {
		opts := make([]string, 0, min(len(f.GetOptions()), maxOptions))
		for _, o := range f.GetOptions()[:min(len(f.GetOptions()), maxOptions)] {
			opts = append(opts, clip(o, 200))
		}
		fields[i] = FormField{Label: clip(f.GetLabel(), 1000), Kind: clip(f.GetKind(), 20), Options: opts, Required: f.GetRequired(),
			Hint: clip(f.GetHint(), 300), Section: clip(f.GetSection(), 150), Name: clip(f.GetName(), 200), HTMLID: clip(f.GetHtmlId(), 200),
			InputType: clip(f.GetInputType(), 20), Multiple: f.GetMultiple(), MaxLength: int(max(f.GetMaxLength(), 0))}
	}
	return res, s.Forms.FormSeen(ctx, job, string(state), fields)
}

func (s *Server) jobOf(ctx context.Context, ref application.RunRef) (int64, error) {
	if v, ok := s.runSteps.Load(ref.RunID); ok && v.(runStepState).job != 0 {
		return v.(runStepState).job, nil
	}
	app, err := s.Apps.Get(ctx, ref.UserID, ref.AppID)
	return app.JobID, err
}

// SiteAccounts keeps the users' accounts with employers' sites (portals.Sites).
type SiteAccounts interface {
	Account(ctx context.Context, userID uuid.UUID, site, login string) (portals.SiteAccount, error)
	Works(ctx context.Context, userID uuid.UUID, site string) error
}

// SiteAccount gives a run the account for the site that asks for one, a new one if there is none. Only the site of the
// job gets one, and only for a user who allowed it.
func (s *Server) SiteAccount(ctx context.Context, req *runnerv1.SiteAccountRequest) (*runnerv1.SiteAccountResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	refuse := func(why string) error { return connect.NewError(connect.CodePermissionDenied, why) }
	site := ats.AccountSite(req.GetPage())
	if s.Accounts == nil || site == "" {
		return nil, refuse("no accounts here")
	}
	st, err := s.Apps.Settings(ctx, ref.UserID)
	if err != nil {
		return nil, err
	}
	if !st.Accounts {
		return nil, refuse("the user does not allow accounts")
	}
	app, err := s.Apps.Get(ctx, ref.UserID, ref.AppID)
	if err != nil {
		return nil, err
	}
	if !s.Apps.OwnOrigin(ctx, app.JobID, req.GetPage()) {
		return nil, refuse("the page does not belong to the job")
	}
	if req.GetWorks() {
		return &runnerv1.SiteAccountResponse{Known: true}, s.Accounts.Works(ctx, ref.UserID, site)
	}
	run, err := s.Data.RunData(ctx, ref.UserID, app.JobID)
	if err != nil {
		return nil, err
	}
	a, err := s.Accounts.Account(ctx, ref.UserID, site, run.GetProfile()["personal.email"])
	if errors.Is(err, portals.ErrNoSiteAccount) {
		return nil, refuse("no address for an account")
	}
	if err != nil {
		return nil, err
	}
	s.Logger.InfoContext(ctx, "site account handed to the run", "run", ref.RunID, "site", site, "known", a.WorksAt != nil)
	return &runnerv1.SiteAccountResponse{Login: a.Login, Password: a.Password, Known: a.WorksAt != nil}, nil
}
