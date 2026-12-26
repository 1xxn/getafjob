package web

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/tracking"
)

// fakeAppStore holds one application of one user, and what the lists around it say.
type fakeAppStore struct {
	userID    uuid.UUID
	app       application.App
	ev        application.Evidence
	shots     map[int64]string
	qs        []application.Question
	notes     *application.NoteData
	settings  *application.Settings // nil: the defaults
	approvals []application.Approval
	waiting   []application.Waiting
	list      []application.PipelineApplication
	reasons   map[uuid.UUID]string
	queue     []application.QueueItem
	changes   []application.Change
	approved  uuid.UUID
	tokenHash []byte
	sent      int
	perMonth  int   // the user's plan; 0: none
	err       error // of reading the settings
}

func (f *fakeAppStore) Create(context.Context, uuid.UUID, int64, application.State, time.Time) (uuid.UUID, error) {
	return f.app.ID, nil
}

func (f *fakeAppStore) Get(_ context.Context, userID, id uuid.UUID) (application.App, error) {
	if userID != f.userID || id != f.app.ID {
		return application.App{}, application.ErrNotFound
	}
	app := f.app
	app.PlaceAt = &app.UpdatedAt
	return app, nil
}

func (f *fakeAppStore) ByJob(_ context.Context, userID uuid.UUID, jobID int64) (application.App, error) {
	if userID != f.userID || jobID != f.app.JobID {
		return application.App{}, application.ErrNotFound
	}
	return f.app, nil
}

func (f *fakeAppStore) SetCvDocument(_ context.Context, userID, appID uuid.UUID, cvID *uuid.UUID, _ time.Time) error {
	if userID != f.userID || appID != f.app.ID {
		return application.ErrNotFound
	}
	f.app.CvDocumentID = cvID
	return nil
}

func (f *fakeAppStore) SetJobCvDocument(_ context.Context, userID uuid.UUID, jobID int64, cvID *uuid.UUID, _ time.Time) (uuid.UUID, error) {
	if userID != f.userID {
		return uuid.Nil, application.ErrNotFound
	}
	f.app.CvDocumentID = cvID
	f.app.JobID = jobID
	return f.app.ID, nil
}

func (f *fakeAppStore) Questions(context.Context, uuid.UUID, uuid.UUID) ([]application.Question, error) {
	return f.qs, nil
}

func (f *fakeAppStore) Evidence(_ context.Context, userID, id uuid.UUID) (application.Evidence, error) {
	if userID != f.userID || id != f.app.ID {
		return application.Evidence{}, application.ErrNotFound
	}
	return f.ev, nil
}

func (f *fakeAppStore) Kept(context.Context, uuid.UUID, uuid.UUID) ([]application.Kept, error) {
	return nil, nil
}

func (f *fakeAppStore) CheckpointScreenshot(_ context.Context, userID, appID uuid.UUID, checkpointID int64) (string, error) {
	if userID != f.userID || appID != f.app.ID {
		return "", application.ErrNotFound
	}
	k, ok := f.shots[checkpointID]
	if !ok || k == "" {
		return "", application.ErrNotFound
	}
	return k, nil
}

func (f *fakeAppStore) Apply(_ context.Context, _ uuid.UUID, app application.App, c application.Change) error {
	f.changes = append(f.changes, c)
	if app.ID == f.app.ID {
		f.app.State = c.To
	}
	return nil
}

func (f *fakeAppStore) Candidate(context.Context, uuid.UUID, int64) (application.Candidate, error) {
	return application.Candidate{}, nil
}

func (f *fakeAppStore) StaleSubmitting(context.Context, time.Time) ([]application.Ref, error) {
	return nil, nil
}

func (f *fakeAppStore) HandoffsDue(context.Context, time.Time) ([]application.Handoff, error) {
	return nil, nil
}

func (f *fakeAppStore) MarkWarned(context.Context, application.Ref, time.Time) (bool, error) {
	return false, nil
}

func (f *fakeAppStore) ExpiredScreenshots(context.Context, time.Time) ([]application.ExpiredScreenshot, error) {
	return nil, nil
}

func (f *fakeAppStore) ClearScreenshot(context.Context, uuid.UUID, int64) error {
	return nil
}

func (f *fakeAppStore) Settings(context.Context, uuid.UUID) (application.Settings, error) {
	if f.err != nil {
		return application.Settings{}, f.err
	}
	if f.settings != nil {
		return *f.settings, nil
	}
	return application.DefaultSettings, nil
}

func (f *fakeAppStore) LookedAt(_ context.Context, _ uuid.UUID) error {
	if f.settings != nil && f.settings.FirstLook > 0 {
		f.settings.FirstLook--
	}
	return nil
}

func (f *fakeAppStore) SaveSettings(_ context.Context, _ uuid.UUID, st application.Settings, _ time.Time) error {
	f.settings = &st
	return nil
}

func (f *fakeAppStore) SaveHomeRunnerToken(_ context.Context, _ uuid.UUID, hash []byte, _ time.Time) error {
	f.tokenHash = hash
	return nil
}

func (f *fakeAppStore) UserByHomeRunnerToken(context.Context, []byte) (uuid.UUID, error) {
	return uuid.Nil, nil
}

func (f *fakeAppStore) RuleInput(context.Context, uuid.UUID, application.App, uuid.UUID, time.Time) (application.RuleInput, error) {
	return application.RuleInput{}, nil
}

func (f *fakeAppStore) Approve(_ context.Context, _ uuid.UUID, app application.App, _ time.Time) error {
	f.approved = app.ID
	return nil
}

func (f *fakeAppStore) Approvals(context.Context, uuid.UUID) ([]application.Approval, error) {
	return f.approvals, nil
}

func (f *fakeAppStore) PlanUsers(context.Context, int, int) ([]uuid.UUID, error) {
	return nil, nil
}

func (f *fakeAppStore) ActiveApplicationsCount(context.Context, uuid.UUID) (int, error) {
	return 0, nil
}

func (f *fakeAppStore) Places(context.Context, uuid.UUID, application.Limits, time.Time) (application.Places, error) {
	free := time.Now().Add(72 * time.Hour)
	return application.Places{PerMonth: f.perMonth, Sent: f.sent, FreeAt: &free}, nil
}

func (f *fakeAppStore) SetSendingStopped(context.Context, uuid.UUID, *time.Time) error { return nil }

func (f *fakeAppStore) SetDeleting(context.Context, uuid.UUID, *time.Time) error { return nil }

func (f *fakeAppStore) SetPlan(context.Context, uuid.UUID, application.Plan, time.Time) error {
	return nil
}

func (f *fakeAppStore) RetryDue(context.Context, time.Time) ([]application.Ref, error) {
	return nil, nil
}

func (f *fakeAppStore) Waiting(context.Context, uuid.UUID) ([]application.Waiting, error) {
	return f.waiting, nil
}

func (f *fakeAppStore) PutBackPlanned(context.Context, uuid.UUID, application.Choice, time.Time) error {
	return nil
}

func (f *fakeAppStore) PlannerPace(context.Context, uuid.UUID) (application.PaceState, error) {
	return application.PaceState{}, nil
}

func (f *fakeAppStore) PlannerCandidates(context.Context, uuid.UUID, application.Choice) ([]application.PlannerCandidate, error) {
	return nil, nil
}

func (f *fakeAppStore) PlannerReach(context.Context, uuid.UUID, int) (int, error) { return 0, nil }

func (f *fakeAppStore) SubmitsSince(context.Context, uuid.UUID, time.Time) (int, error) {
	return f.sent, nil
}

func (f *fakeAppStore) GivePlaces(context.Context, uuid.UUID, application.Limits, time.Time) (int, error) {
	return 0, nil
}

func (f *fakeAppStore) UserApplications(context.Context, uuid.UUID) ([]application.ApplicationSummary, error) {
	return nil, nil
}

func (f *fakeAppStore) UserScreenshots(context.Context, uuid.UUID) ([]string, error) {
	return nil, nil
}

func (f *fakeAppStore) GetNotes(_ context.Context, _, appID uuid.UUID) (application.NoteData, error) {
	if f.notes != nil {
		return *f.notes, nil
	}
	return application.NoteData{ApplicationID: appID}, nil
}

func (f *fakeAppStore) SaveNotes(_ context.Context, _, id uuid.UUID, notes, salary string, interviewAt, followUpAt *time.Time, _ time.Time) error {
	f.notes = &application.NoteData{ApplicationID: id, Notes: notes, SalaryDiscussed: salary, InterviewAt: interviewAt, FollowUpAt: followUpAt}
	return nil
}

func (f *fakeAppStore) PipelineApplications(context.Context, uuid.UUID) ([]application.PipelineApplication, error) {
	return f.list, nil
}

func (f *fakeAppStore) QueueItems(context.Context, uuid.UUID) ([]application.QueueItem, error) {
	return f.queue, nil
}

func (f *fakeAppStore) MoveQueued(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return false, nil
}

func (f *fakeAppStore) PauseQueued(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return false, nil
}

func (f *fakeAppStore) BookmarkJob(context.Context, uuid.UUID, int64, time.Time) (uuid.UUID, error) {
	return f.app.ID, nil
}

func (f *fakeAppStore) NavCounts(context.Context, uuid.UUID) (application.NavCounts, error) {
	return application.NavCounts{}, nil
}

func (f *fakeAppStore) ParkReasons(context.Context, uuid.UUID) (map[uuid.UUID]string, error) {
	return f.reasons, nil
}

func (f *fakeAppStore) Outcomes(context.Context, uuid.UUID) ([]application.Outcome, error) {
	return nil, nil
}

func (f *fakeAppStore) SubmitsPerDay(context.Context, uuid.UUID, time.Time) (map[time.Time]int, error) {
	return nil, nil
}

func (f *fakeAppStore) Briefs(context.Context, uuid.UUID, []uuid.UUID) ([]application.Brief, error) {
	return nil, nil
}

func (f *fakeAppStore) StatesByJob(context.Context, uuid.UUID, []int64) (map[int64]application.State, error) {
	return nil, nil
}

func (f *fakeAppStore) AnswerUsage(context.Context, uuid.UUID) (map[string]int, error) {
	return nil, nil
}

type fakeShots map[string][]byte

func (s fakeShots) Get(_ context.Context, _ uuid.UUID, key string) ([]byte, error) {
	b, ok := s[key]
	if !ok {
		return nil, blob.ErrNotFound
	}
	return b, nil
}

// plainSealer keeps the plaintext; the tests here are about the review, not about sealing.
type plainSealer struct{}

func (plainSealer) Seal(_ context.Context, _ uuid.UUID, _ string, p []byte) ([]byte, error) {
	return append([]byte(nil), p...), nil
}

func (plainSealer) Open(_ context.Context, _ uuid.UUID, _ string, c []byte) ([]byte, error) {
	return append([]byte(nil), c...), nil
}

type fakeItemStore struct {
	items map[string][]profile.StoredItem
}

func (f *fakeItemStore) Items(_ context.Context, _ uuid.UUID, kind string) ([]profile.StoredItem, error) {
	return f.items[kind], nil
}

func (f *fakeItemStore) CountItems(_ context.Context, _ uuid.UUID, kind string) (int, error) {
	return len(f.items[kind]), nil
}

func (f *fakeItemStore) InsertItem(_ context.Context, _ uuid.UUID, kind string, it profile.StoredItem) error {
	f.items[kind] = append(f.items[kind], it)
	return nil
}

func (f *fakeItemStore) UpdateItem(_ context.Context, _ uuid.UUID, kind string, it profile.StoredItem) (bool, error) {
	for i := range f.items[kind] {
		if f.items[kind][i].ID == it.ID {
			f.items[kind][i] = it
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeItemStore) DeleteItem(context.Context, uuid.UUID, string, uuid.UUID) (bool, error) {
	return false, nil
}

type fakeProfileStore struct {
	pref, sealed []byte
	version      int64
}

func (f *fakeProfileStore) Load(context.Context, uuid.UUID) (profile.Stored, error) {
	return profile.Stored{Preferences: f.pref, Sealed: f.sealed, Version: f.version}, nil
}
func (f *fakeProfileStore) SaveProfile(_ context.Context, _ uuid.UUID, sealed []byte, version int64, _ time.Time) (bool, error) {
	if version != f.version {
		return false, nil
	}
	f.sealed, f.version = sealed, f.version+1
	return true, nil
}
func (f *fakeProfileStore) SavePreferences(_ context.Context, _ uuid.UUID, p []byte, _ time.Time) error {
	f.pref = p
	return nil
}

type fakePortalsService struct {
	adminEnabled bool
	accounts     []portals.AccountView
	disconnected []string
	dailyLimits  map[string]int
}

func (f *fakePortalsService) ListAccounts(context.Context, uuid.UUID) ([]portals.AccountView, error) {
	return f.accounts, nil
}
func (f *fakePortalsService) SaveCookies(context.Context, uuid.UUID, string, []byte, int) error {
	return nil
}
func (f *fakePortalsService) Disconnect(_ context.Context, _ uuid.UUID, portal string) error {
	f.disconnected = append(f.disconnected, portal)
	return nil
}
func (f *fakePortalsService) SetDailyLimit(_ context.Context, _ uuid.UUID, portal string, limit int) error {
	if f.dailyLimits == nil {
		f.dailyLimits = make(map[string]int)
	}
	f.dailyLimits[portal] = limit
	return nil
}

type fakeTrackingSvc struct{}

func (t *fakeTrackingSvc) GetMailbox(context.Context, uuid.UUID) (tracking.MailboxAccount, error) {
	return tracking.MailboxAccount{}, nil
}

func (t *fakeTrackingSvc) SaveMailbox(context.Context, uuid.UUID, string, int, bool, string, string, bool) error {
	return nil
}

type fakeDiscoverySvc struct {
	importedURL string
	nextJobID   int64
}

func (d *fakeDiscoverySvc) ImportJob(_ context.Context, _ uuid.UUID, rawURL string) (urlimport.Import, error) {
	d.importedURL = rawURL
	if d.nextJobID == 0 {
		d.nextJobID = 99
	}
	return urlimport.Import{JobID: d.nextJobID, Outcome: discovery.OutcomeNew, Channel: discovery.ChannelCareers}, nil
}

func (d *fakeDiscoverySvc) Coverage(context.Context, int) (discovery.Coverage, error) {
	return discovery.Coverage{}, nil
}

func (d *fakeDiscoverySvc) TriggerCrawl(context.Context) (bool, error) {
	return false, nil
}

func (d *fakeDiscoverySvc) CrawlStatus(context.Context) (urlimport.CrawlStatus, error) {
	return urlimport.CrawlStatus{}, nil
}

func (d *fakeDiscoverySvc) AddBoard(context.Context, string) (discovery.Board, error) {
	return discovery.Board{}, nil
}
