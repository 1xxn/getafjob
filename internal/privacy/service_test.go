package privacy_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/privacy"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/tracking"
)

type fakeIdentity struct {
	user     identity.User
	passkeys []identity.PasskeyInfo
	sessions []identity.SessionInfo
	events   []identity.AuditEntry
	deleted  uuid.UUID
	cleaned  bool
	told     []string // mails after a deletion
}

func (f *fakeIdentity) SendDeleted(_ context.Context, u identity.User, contracts bool) error {
	f.told = append(f.told, fmt.Sprint(u.Email, " ", contracts))
	return errors.New("no mail today")
}

func (f *fakeIdentity) UserByID(_ context.Context, id uuid.UUID) (identity.User, error) {
	if f.user.ID == id {
		return f.user, nil
	}
	return identity.User{}, identity.ErrNotFound
}

func (f *fakeIdentity) Passkeys(_ context.Context, _ uuid.UUID) ([]identity.PasskeyInfo, error) {
	return f.passkeys, nil
}

func (f *fakeIdentity) Sessions(_ context.Context, _ uuid.UUID, _ string) ([]identity.SessionInfo, error) {
	return f.sessions, nil
}

func (f *fakeIdentity) AuditEvents(_ context.Context, _ uuid.UUID) ([]identity.AuditEntry, error) {
	return f.events, nil
}

func (f *fakeIdentity) DeleteUser(_ context.Context, id uuid.UUID) error {
	f.deleted = id
	return nil
}

func (f *fakeIdentity) Cleanup(_ context.Context) error {
	f.cleaned = true
	return nil
}

type fakeProfile struct {
	snap profile.Snapshot
}

func (f *fakeProfile) Get(_ context.Context, _ uuid.UUID) (profile.Snapshot, error) {
	return f.snap, nil
}

type fakeStations struct {
	works []profile.WorkExperience
	err   error
}

func (f *fakeStations) WorkExperiences(_ context.Context, _ uuid.UUID) ([]profile.WorkExperience, error) {
	return f.works, f.err
}

func (f *fakeStations) Educations(_ context.Context, _ uuid.UUID) ([]profile.EducationStation, error) {
	return []profile.EducationStation{{Institution: "TU Musterstadt", Degree: "M.Sc."}}, f.err
}

type fakeExtras struct{ appID uuid.UUID }

func (f fakeExtras) Sent(_ context.Context, _, appID uuid.UUID) (documents.Sent, error) {
	if appID != f.appID {
		return documents.Sent{}, documents.ErrNotFound
	}
	return documents.Sent{Letter: &documents.Letter{Language: "en", Subject: "Application", Body: "Dear hiring team"}}, nil
}

func (f fakeExtras) Edits(context.Context, uuid.UUID) (map[int64]documents.Letter, error) {
	return map[int64]documents.Letter{7: {Language: "en", Body: "My own words"}}, nil
}

func (f fakeExtras) GetNotes(_ context.Context, _, appID uuid.UUID) (application.NoteData, error) {
	if appID != f.appID {
		return application.NoteData{}, application.ErrNotFound
	}
	return application.NoteData{Notes: "Call back on Friday", SalaryDiscussed: "75k"}, nil
}

func (fakeExtras) List(context.Context, uuid.UUID) ([]matching.SavedSearch, error) {
	return []matching.SavedSearch{{Name: "Kubernetes remote", Query: "q=kubernetes", Alert: true}}, nil
}

func (fakeExtras) Blocklist(context.Context, uuid.UUID) ([]matching.BlocklistItem, error) {
	return []matching.BlocklistItem{{Kind: "company", Pattern: "Spamcorp"}}, nil
}

func (fakeExtras) GetPreferences(_ context.Context, userID uuid.UUID) (notify.Preferences, error) {
	return notify.Preferences{UserID: userID, NtfyEnabled: true, NtfyTopic: "max-jobs", NtfyToken: "tk_secret"}, nil
}

func (fakeExtras) GetMailbox(context.Context, uuid.UUID) (tracking.MailboxAccount, error) {
	return tracking.MailboxAccount{Host: "imap.example.org", Port: 993, Username: "max@example.org",
		EncryptedPassword: []byte("sealed-password"), Enabled: true}, nil
}

func (fakeExtras) Messages(context.Context, uuid.UUID) ([]tracking.Message, error) {
	return []tracking.Message{{From: "hr@acme.example.org", Subject: "Interview", Kind: tracking.CategoryInvitation}}, nil
}

func (fakeExtras) ExportAddress(context.Context, uuid.UUID) (string, error) {
	return "max.mustermann.k7qp@post.example", nil
}

func (fakeExtras) PurgeFiles(context.Context, uuid.UUID) error { return nil }

type fakeItems struct {
	answers []profile.Answer
	texts   []profile.TextBlock
}

func (f *fakeItems) Answers(_ context.Context, _ uuid.UUID) ([]profile.Answer, error) {
	return f.answers, nil
}

func (f *fakeItems) TextBlocks(_ context.Context, _ uuid.UUID) ([]profile.TextBlock, error) {
	return f.texts, nil
}

type fakeDocs struct {
	docs  []profile.Document
	files map[uuid.UUID][]byte
}

func (f *fakeDocs) List(_ context.Context, _ uuid.UUID) ([]profile.Document, error) {
	return f.docs, nil
}

func (f *fakeDocs) Read(_ context.Context, _ uuid.UUID, id uuid.UUID) (profile.Document, []byte, error) {
	for _, d := range f.docs {
		if d.ID == id {
			return d, f.files[id], nil
		}
	}
	return profile.Document{}, nil, profile.ErrNotFound
}

type fakeApps struct {
	apps        []application.ApplicationSummary
	screenshots []string
	settings    application.Settings
	purged      bool
	deleting    []bool
}

func (f *fakeApps) Deleting(_ context.Context, _ uuid.UUID, on bool) error {
	f.deleting = append(f.deleting, on)
	return nil
}

func (f *fakeApps) UserApplications(_ context.Context, _ uuid.UUID) ([]application.ApplicationSummary, error) {
	return f.apps, nil
}

func (f *fakeApps) Evidence(context.Context, uuid.UUID, uuid.UUID) (application.Evidence, error) {
	return application.Evidence{Fields: []application.EvidenceField{{Label: "First name", Value: "Max", Source: "profile.personal.first_name"}}}, nil
}

func (f *fakeApps) UserScreenshots(_ context.Context, _ uuid.UUID) ([]string, error) {
	return f.screenshots, nil
}

func (f *fakeApps) Settings(_ context.Context, _ uuid.UUID) (application.Settings, error) {
	return f.settings, nil
}

func (f *fakeApps) PurgeExpiredScreenshots(_ context.Context, _ application.ScreenshotDeleter) (int, error) {
	f.purged = true
	return 2, nil
}

type fakeMatching struct {
	matches []matching.MatchSummary
}

func (f *fakeMatching) UserMatches(_ context.Context, _ uuid.UUID) ([]matching.MatchSummary, error) {
	return f.matches, nil
}

type fakeKeys struct {
	forgotten uuid.UUID
}

func (f *fakeKeys) Forget(_ context.Context, id uuid.UUID) (bool, error) {
	f.forgotten = id
	return true, nil
}

type fakeBlobs struct {
	deleted []string
}

func (f *fakeBlobs) Delete(_ context.Context, _ uuid.UUID, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

func TestExportGeneratesValidZip(t *testing.T) {
	ctx := context.Background()
	userID := uuid.MustParse("0192f3a4-5b6c-7d8e-9f01-000000000001")
	docID := uuid.MustParse("0192f3a4-5b6c-7d8e-9f01-000000000002")

	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	fIds := &fakeIdentity{
		user: identity.User{
			ID:          userID,
			Email:       "test@example.com",
			DisplayName: "Max Mustermann",
			Role:        identity.RoleUser,
			Locale:      "en",
		},
		passkeys: []identity.PasskeyInfo{
			{Name: "YubiKey 5", CreatedAt: now.Add(-10 * time.Hour)},
		},
		events: []identity.AuditEntry{
			{At: now.Add(-48 * time.Hour), AuditEvent: identity.AuditEvent{Actor: "user", Code: "identity.signed_in"}},
		},
	}
	fProf := &fakeProfile{
		snap: profile.Snapshot{
			Profile: profile.Profile{
				Personal: profile.Personal{
					FirstName: "Max",
					LastName:  "Mustermann",
					Email:     "test@example.com",
				},
			},
		},
	}
	fItems := &fakeItems{
		answers: []profile.Answer{
			{Question: "Why work here?", Answer: "Great mission."},
		},
		texts: []profile.TextBlock{
			{Name: "Intro", Language: "en", Body: "Hello world."},
		},
	}
	fDocs := &fakeDocs{
		docs: []profile.Document{
			{ID: docID, Name: "cv_2026.pdf", Kind: "cv", Size: 12, CreatedAt: now},
		},
		files: map[uuid.UUID][]byte{
			docID: []byte("%PDF-1.4 test"),
		},
	}
	fApps := &fakeApps{
		apps: []application.ApplicationSummary{
			{
				ID:      uuid.New(),
				Company: "Acme Corp",
				Title:   "Go Engineer",
				State:   application.State("submitted"),
			},
		},
		settings: application.Settings{
			Level:      application.LevelAutonomous,
			DailyLimit: 5,
		},
	}
	fMatch := &fakeMatching{
		matches: []matching.MatchSummary{
			{JobID: 123, Title: "Go Engineer", Company: "Acme Corp", Score: 85, Decision: matching.Match},
		},
	}
	fKeys := &fakeKeys{}
	fBlobs := &fakeBlobs{}

	fStations := &fakeStations{works: []profile.WorkExperience{{Company: "Musterfirma GmbH", Title: "Lead Engineer"}}}
	extras := fakeExtras{appID: fApps.apps[0].ID}
	svc := privacy.NewService(fIds, fProf, fItems, fDocs, fApps, fMatch, fKeys, fBlobs).WithStations(fStations).
		WithExtras(privacy.Extras{MailLog: func(context.Context, uuid.UUID) ([]privacy.MailLogSummary, error) {
			return []privacy.MailLogSummary{{Kind: "magic_link", Result: "sent"}}, nil
		}, Notes: extras, Made: extras, Searches: extras, Blocklist: extras, Notify: extras, Mailbox: extras}).
		WithClock(func() time.Time { return now })

	var buf bytes.Buffer
	if err := svc.Export(ctx, userID, &buf); err != nil {
		t.Fatalf("export error: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip reader error: %v", err)
	}

	entries := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}
		entries[f.Name] = string(b)
	}

	for _, expected := range []string{"profile.json", "applications.json", "matches.json", "settings.json", "audit_events.json", "documents/cv_2026.pdf"} {
		if _, ok := entries[expected]; !ok {
			t.Errorf("missing zip entry: %s", expected)
		}
	}

	if !strings.Contains(entries["profile.json"], "Max Mustermann") {
		t.Errorf("profile.json missing display name: %s", entries["profile.json"])
	}
	if !strings.Contains(entries["applications.json"], "Acme Corp") {
		t.Errorf("applications.json missing company: %s", entries["applications.json"])
	}
	if entries["documents/cv_2026.pdf"] != "%PDF-1.4 test" {
		t.Errorf("document content mismatch: %q", entries["documents/cv_2026.pdf"])
	}
	if !strings.Contains(entries["profile.json"], "Musterfirma GmbH") || !strings.Contains(entries["profile.json"], "TU Musterstadt") {
		t.Errorf("profile.json missing work history or education: %s", entries["profile.json"])
	}
	if !strings.Contains(entries["settings.json"], "magic_link") {
		t.Error("the export lacks the log of mails")
	}
	all := entries["profile.json"] + entries["applications.json"] + entries["settings.json"]
	for _, want := range []string{"Call back on Friday", "Dear hiring team", "My own words", "Kubernetes remote", "Spamcorp", "max-jobs", "imap.example.org", "hr@acme.example.org"} {
		if !strings.Contains(all, want) {
			t.Errorf("export misses %q", want)
		}
	}
	for _, secret := range []string{"tk_secret", "sealed-password"} {
		if strings.Contains(all, secret) {
			t.Errorf("export holds the secret %q", secret)
		}
	}
	if want := now.Add(-48 * time.Hour).UTC().Format(time.RFC3339); !strings.Contains(entries["audit_events.json"], want) {
		t.Errorf("audit event without its own time %s: %s", want, entries["audit_events.json"])
	}

	// A part that cannot be read fails the export instead of leaving it out.
	fStations.err = errors.New("cannot open")
	buf.Reset()
	if err := svc.Export(ctx, userID, &buf); err == nil || buf.Len() != 0 {
		t.Fatalf("export with an unreadable part: err %v, %d bytes written", err, buf.Len())
	}
}

func TestDeleteAccountPurgesBlobsAndKeys(t *testing.T) {
	ctx := context.Background()
	userID := uuid.MustParse("0192f3a4-5b6c-7d8e-9f01-000000000001")
	docID := uuid.MustParse("0192f3a4-5b6c-7d8e-9f01-000000000002")

	fIds := &fakeIdentity{
		user: identity.User{ID: userID, Email: "max@example.org"},
	}
	fDocs := &fakeDocs{
		docs: []profile.Document{
			{ID: docID, Name: "resume.pdf"},
		},
	}
	fApps := &fakeApps{
		screenshots: []string{"runs/run1/shots/1.png", "runs/run1/shots/2.png"},
	}
	fKeys := &fakeKeys{}
	fBlobs := &fakeBlobs{}

	svc := privacy.NewService(fIds, nil, nil, fDocs, fApps, nil, fKeys, fBlobs).WithContracts(contract{})

	if err := svc.DeleteAccount(ctx, userID); err != nil {
		t.Fatalf("delete account error: %v", err)
	}
	if !slices.Equal(fIds.told, []string{"max@example.org true"}) {
		t.Errorf("told %q", fIds.told)
	}

	if fKeys.forgotten != userID {
		t.Errorf("expected crypto key forgotten for %s, got %s", userID, fKeys.forgotten)
	}
	if fIds.deleted != userID {
		t.Errorf("expected user deleted for %s, got %s", userID, fIds.deleted)
	}
	if len(fBlobs.deleted) != 3 { // 1 document + 2 screenshots
		t.Errorf("expected 3 deleted blobs, got %d: %v", len(fBlobs.deleted), fBlobs.deleted)
	}
}

type contract struct{ err error }

func (c contract) Contracts(context.Context, uuid.UUID) (any, error) { return nil, nil }
func (c contract) Close(context.Context, uuid.UUID) (bool, error)    { return c.err == nil, c.err }

// While an account is being deleted nothing goes out for it; when the contract cannot be ended, nothing is deleted and
// the account goes on as before.
func TestDeletionStopsApplications(t *testing.T) {
	u := uuid.New()
	for name, c := range map[string]struct {
		contract contract
		want     []bool
		deleted  uuid.UUID
	}{
		"deleted":          {contract{}, []bool{true}, u},
		"contract goes on": {contract{errors.New("provider down")}, []bool{true, false}, uuid.Nil},
	} {
		ids, apps := &fakeIdentity{}, &fakeApps{}
		err := privacy.NewService(ids, nil, nil, nil, apps, nil, nil, nil).WithContracts(c.contract).DeleteAccount(t.Context(), u)
		if (err != nil) != (c.contract.err != nil) || !slices.Equal(apps.deleting, c.want) || ids.deleted != c.deleted || (ids.told != nil) {
			t.Errorf("%s: %v, stopped %v, deleted %s", name, err, apps.deleting, ids.deleted)
		}
	}
}

func TestCleanupRunsAllPruning(t *testing.T) {
	ctx := context.Background()
	fIds := &fakeIdentity{}
	fApps := &fakeApps{}
	fBlobs := &fakeBlobs{}

	svc := privacy.NewService(fIds, nil, nil, nil, fApps, nil, nil, fBlobs)

	if err := svc.Cleanup(ctx); err != nil {
		t.Fatalf("cleanup error: %v", err)
	}

	if !fIds.cleaned {
		t.Errorf("identity cleanup not called")
	}
	if !fApps.purged {
		t.Errorf("screenshots cleanup not called")
	}
}
