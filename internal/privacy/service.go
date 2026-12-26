package privacy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/tracking"
)

// Service coordinates data export, account erasure with cryptographic shredding,
// and retention cleanup.
type Service struct {
	identity  IdentityService
	profile   ProfileService
	items     ItemService
	docs      DocumentService
	apps      ApplicationService
	matching  MatchingService
	stations  StationService // nil: no work history in the export
	extras    Extras
	contracts ContractKeeper
	keys      KeyManager
	blobs     BlobStore
	now       func() time.Time
}

// NewService returns a new privacy service.
func NewService(
	identity IdentityService,
	profile ProfileService,
	items ItemService,
	docs DocumentService,
	apps ApplicationService,
	matching MatchingService,
	keys KeyManager,
	blobs BlobStore,
) *Service {
	return &Service{
		identity: identity,
		profile:  profile,
		items:    items,
		docs:     docs,
		apps:     apps,
		matching: matching,
		keys:     keys,
		blobs:    blobs,
		now:      time.Now,
	}
}

// WithClock sets the clock (tests).
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

// WithExtras adds notes, saved searches, the blocklist, notification and inbox settings to the export.
func (s *Service) WithExtras(e Extras) *Service {
	s.extras = e
	return s
}

// WithContracts adds the paid plans to the export and ends them with the account.
func (s *Service) WithContracts(c ContractKeeper) *Service {
	s.contracts = c
	return s
}

// WithStations adds the work history and education to the export.
func (s *Service) WithStations(st StationService) *Service {
	s.stations = st
	return s
}

// Export writes a zip with everything stored about the user: account, profile, work history, answers, texts,
// documents, matches, applications, settings and the audit log. It reads everything before it writes; when a part
// cannot be read it fails instead of handing out an incomplete export.
func (s *Service) Export(ctx context.Context, userID uuid.UUID, w io.Writer) error {
	data, files, err := s.collect(ctx, userID)
	if err != nil {
		return err
	}
	return WriteArchive(w, data, files)
}

// collect gathers the export; the first failed read ends it.
func (s *Service) collect(ctx context.Context, userID uuid.UUID) (ExportData, map[string][]byte, error) {
	data := ExportData{ExportedAt: s.now()}
	fail := func(part string, err error) (ExportData, map[string][]byte, error) {
		return ExportData{}, nil, fmt.Errorf("export %s: %w", part, err)
	}

	u, err := s.identity.UserByID(ctx, userID)
	if err != nil {
		return fail("account", err)
	}
	data.User = UserSummary{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Role: string(u.Role), Locale: string(u.Locale)}
	passkeys, err := s.identity.Passkeys(ctx, userID)
	if err != nil {
		return fail("passkeys", err)
	}
	for _, pk := range passkeys {
		data.Passkeys = append(data.Passkeys, PasskeySummary{Name: pk.Name, CreatedAt: pk.CreatedAt, LastUsedAt: pk.LastUsed})
	}
	sessions, err := s.identity.Sessions(ctx, userID, "")
	if err != nil {
		return fail("sessions", err)
	}
	for _, sess := range sessions {
		data.Sessions = append(data.Sessions, SessionSummary{Device: sess.Device, Method: string(sess.Method), CreatedAt: sess.CreatedAt, LastSeenAt: sess.LastSeen})
	}

	if s.profile != nil {
		snap, err := s.profile.Get(ctx, userID)
		if err != nil {
			return fail("profile", err)
		}
		data.Profile, data.Preferences = snap.Profile, snap.Preferences
	}
	if s.stations != nil {
		works, err := s.stations.WorkExperiences(ctx, userID)
		if err != nil {
			return fail("work history", err)
		}
		edus, err := s.stations.Educations(ctx, userID)
		if err != nil {
			return fail("education", err)
		}
		data.WorkExperiences, data.Educations = works, edus
	}

	if s.items != nil {
		answers, err := s.items.Answers(ctx, userID)
		if err != nil {
			return fail("answers", err)
		}
		for _, a := range answers {
			data.Answers = append(data.Answers, AnswerSummary{Question: a.Question, Answer: a.Answer})
		}
		texts, err := s.items.TextBlocks(ctx, userID)
		if err != nil {
			return fail("texts", err)
		}
		for _, t := range texts {
			data.Texts = append(data.Texts, TextSummary{Name: t.Name, Language: t.Language, Body: t.Body})
		}
	}

	files := make(map[string][]byte)
	if s.docs != nil {
		docs, err := s.docs.List(ctx, userID)
		if err != nil {
			return fail("documents", err)
		}
		for _, d := range docs {
			data.Documents = append(data.Documents, DocumentSummary{ID: d.ID, Kind: d.Kind, Name: d.Name, Mime: d.Mime,
				Size: d.Size, CreatedAt: d.CreatedAt})
			_, content, err := s.docs.Read(ctx, userID, d.ID)
			if err != nil {
				return fail("document "+d.ID.String(), err)
			}
			name := d.Name
			if _, exists := files[name]; exists {
				name = fmt.Sprintf("%s_%s", d.ID.String()[:8], d.Name)
			}
			files[name] = content
		}
	}

	if s.matching != nil {
		matches, err := s.matching.UserMatches(ctx, userID)
		if err != nil {
			return fail("matches", err)
		}
		for _, m := range matches {
			data.Matches = append(data.Matches, MatchSummary{JobID: m.JobID, Title: m.Title, Company: m.Company,
				Location: m.Location, Workplace: m.Workplace, Score: m.Score, Decision: string(m.Decision),
				Reasons: m.Reasons, ComputedAt: m.ComputedAt})
		}
	}

	if s.apps != nil {
		apps, err := s.apps.UserApplications(ctx, userID)
		if err != nil {
			return fail("applications", err)
		}
		for _, a := range apps {
			var evs []EventSummary
			for _, e := range a.Events {
				evs = append(evs, EventSummary{Event: string(e.Event), From: string(e.From), To: string(e.To),
					Actor: string(e.Actor), At: e.At, Data: e.Detail})
			}
			sum := ApplicationSummary{ID: a.ID, JobID: a.JobID,
				State: string(a.State), Company: a.Company, Title: a.Title, Location: a.Location, URL: a.URL,
				CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt, Events: evs}
			ev, err := s.apps.Evidence(ctx, userID, a.ID)
			if err != nil {
				return fail("filled forms", err)
			}
			for _, f := range ev.Fields {
				sum.Filled = append(sum.Filled, FieldSummary{Label: f.Label, Value: f.Value, Source: f.Source})
			}
			if s.extras.Notes != nil {
				n, err := s.extras.Notes.GetNotes(ctx, userID, a.ID)
				switch {
				case err == nil:
					sum.Notes = &NoteSummary{Notes: n.Notes, SalaryDiscussed: n.SalaryDiscussed, InterviewAt: n.InterviewAt,
						FollowUpAt: n.FollowUpAt, UpdatedAt: n.UpdatedAt}
				case !errors.Is(err, application.ErrNotFound):
					return fail("notes", err)
				}
			}
			if s.extras.Made != nil {
				sent, err := s.extras.Made.Sent(ctx, userID, a.ID)
				switch {
				case err == nil:
					sum.Sent = &sent
				case !errors.Is(err, documents.ErrNotFound):
					return fail("documents of applications", err)
				}
			}
			data.Applications = append(data.Applications, sum)
		}
		st, err := s.apps.Settings(ctx, userID)
		if err != nil {
			return fail("settings", err)
		}
		data.Settings.AutonomyLevel = string(st.Level)
		data.Settings.DailyLimit = st.DailyLimit
		data.Settings.RunnerChoice = string(st.RunnerChoice)
		data.Settings.EasyApplyEnabled = st.EasyApplyEnabled
	}

	if err := s.collectExtras(ctx, userID, &data); err != nil {
		return ExportData{}, nil, err
	}

	if s.extras.Support != nil {
		list, attached, err := s.extras.Support.Conversations(ctx, userID)
		if err != nil {
			return fail("support", err)
		}
		data.Support = list
		maps.Copy(files, attached)
	}

	if s.contracts != nil {
		if data.Contracts, err = s.contracts.Contracts(ctx, userID); err != nil {
			return fail("contracts", err)
		}
	}
	events, err := s.identity.AuditEvents(ctx, userID)
	if err != nil {
		return fail("audit log", err)
	}
	for _, e := range events {
		data.AuditEvents = append(data.AuditEvents, AuditSummary{Actor: e.Actor, Code: e.Code, Params: e.Params, CreatedAt: e.At})
	}
	return data, files, nil
}

// collectExtras adds saved searches, the blocklist, notification and inbox settings. Secrets (the ntfy token, the
// mailbox password) stay out.
func (s *Service) collectExtras(ctx context.Context, userID uuid.UUID, data *ExportData) error {
	e := s.extras
	if e.Made != nil {
		letters, err := e.Made.Edits(ctx, userID)
		if err != nil {
			return fmt.Errorf("export letters: %w", err)
		}
		data.Letters = letters
	}
	if e.Searches != nil {
		list, err := e.Searches.List(ctx, userID)
		if err != nil {
			return fmt.Errorf("export saved searches: %w", err)
		}
		for _, x := range list {
			data.SavedSearches = append(data.SavedSearches, SearchSummary{Name: x.Name, Query: x.Query, Alert: x.Alert})
		}
	}
	if e.Blocklist != nil {
		list, err := e.Blocklist.Blocklist(ctx, userID)
		if err != nil {
			return fmt.Errorf("export blocklist: %w", err)
		}
		for _, x := range list {
			data.Blocklist = append(data.Blocklist, BlocklistSummary{Kind: x.Kind, Pattern: x.Pattern, CreatedAt: x.CreatedAt})
		}
	}
	if e.Notify != nil {
		p, err := e.Notify.GetPreferences(ctx, userID)
		if err != nil {
			return fmt.Errorf("export notification settings: %w", err)
		}
		p.NtfyToken = ""
		data.Notifications = p
	}
	if e.Mailbox != nil {
		mb, err := e.Mailbox.GetMailbox(ctx, userID)
		switch {
		case err == nil:
			data.Mailbox = &MailboxSummary{Host: mb.Host, Port: mb.Port, Username: mb.Username, Enabled: mb.Enabled,
				LastCheckedAt: mb.LastCheckedAt}
		case !errors.Is(err, tracking.ErrNotFound):
			return fmt.Errorf("export inbox tracking: %w", err)
		}
		if data.MailAddress, err = e.Mailbox.ExportAddress(ctx, userID); err != nil {
			return fmt.Errorf("export mail address: %w", err)
		}
		mails, err := e.Mailbox.Messages(ctx, userID)
		if err != nil {
			return fmt.Errorf("export mails: %w", err)
		}
		for _, x := range mails {
			data.Mails = append(data.Mails, MailSummary{ApplicationID: x.Application, Sent: x.Out, From: x.From, To: x.To,
				Subject: x.Subject, Text: x.Text, Files: x.Files, At: x.At, Kind: string(x.Kind), Folder: x.Folder})
		}
	}
	if e.MailLog != nil {
		var err error
		if data.MailLog, err = e.MailLog(ctx, userID); err != nil {
			return fmt.Errorf("export the log of mails: %w", err)
		}
	}
	if e.Wishes != nil {
		var err error
		if data.Wishes, err = e.Wishes.Wishes(ctx, userID); err != nil {
			return fmt.Errorf("export wishes: %w", err)
		}
	}
	if e.Sites != nil {
		list, err := e.Sites.List(ctx, userID)
		if err != nil {
			return fmt.Errorf("export accounts with employers: %w", err)
		}
		for _, x := range list {
			data.SiteAccounts = append(data.SiteAccounts, SiteAccountSummary{Site: x.Host, Login: x.Login, Password: x.Password, CreatedAt: x.CreatedAt})
		}
	}
	if e.Computers != nil {
		list, err := e.Computers.List(ctx, userID)
		if err != nil {
			return fmt.Errorf("export computers: %w", err)
		}
		for _, x := range list {
			data.Computers = append(data.Computers, ComputerSummary{Name: x.Name, System: x.System, Connected: x.Created, LastSeen: x.SeenAt})
		}
	}
	return nil
}

// DeleteAccount permanently deletes the user's data from PostgreSQL, deletes all
// documents and screenshots from the blob store, and cryptographically shreds
// the per-user data key.
func (s *Service) DeleteAccount(ctx context.Context, userID uuid.UUID) error {
	var errs []error
	u, uerr := s.identity.UserByID(ctx, userID)
	kept := false

	// From here on nothing goes out for them, also while the rest takes its time.
	if s.apps != nil {
		if err := s.apps.Deleting(ctx, userID, true); err != nil && !errors.Is(err, application.ErrNotFound) {
			return fmt.Errorf("stop applications: %w", err)
		}
	}

	// First the contract: without it nothing is deleted, or the user would go on paying.
	if s.contracts != nil {
		var err error
		if kept, err = s.contracts.Close(ctx, userID); err != nil {
			err = fmt.Errorf("end contract: %w", err)
			if s.apps != nil {
				err = errors.Join(err, s.apps.Deleting(context.WithoutCancel(ctx), userID, false))
			}
			return err
		}
	}

	// 1. Delete documents from blob store
	if s.docs != nil && s.blobs != nil {
		docs, err := s.docs.List(ctx, userID)
		if err == nil {
			for _, d := range docs {
				if err := s.blobs.Delete(ctx, userID, "documents/"+d.ID.String()); err != nil {
					errs = append(errs, fmt.Errorf("delete doc blob %s: %w", d.ID, err))
				}
			}
		}
	}

	// 2. Delete run screenshots from blob store
	if s.apps != nil && s.blobs != nil {
		shots, err := s.apps.UserScreenshots(ctx, userID)
		if err == nil {
			for _, key := range shots {
				if err := s.blobs.Delete(ctx, userID, key); err != nil {
					errs = append(errs, fmt.Errorf("delete screenshot %s: %w", key, err))
				}
			}
		}
	}

	if s.extras.Mailbox != nil {
		if err := s.extras.Mailbox.PurgeFiles(ctx, userID); err != nil {
			errs = append(errs, fmt.Errorf("delete mails: %w", err))
		}
	}

	if s.extras.Support != nil {
		if err := s.extras.Support.PurgeFiles(ctx, userID); err != nil {
			errs = append(errs, fmt.Errorf("delete files of support: %w", err))
		}
	}

	// 3. Crypto-shredding: zero and delete user data key from user_keys table
	if s.keys != nil {
		if _, err := s.keys.Forget(ctx, userID); err != nil {
			errs = append(errs, fmt.Errorf("crypto-shred key: %w", err))
		}
	}

	// 4. Delete user record in PostgreSQL (cascades to all tenant tables)
	if err := s.identity.DeleteUser(ctx, userID); err != nil {
		if !errors.Is(err, identity.ErrNotFound) {
			errs = append(errs, fmt.Errorf("delete user row: %w", err))
		}
		uerr = err
	}

	if err := errors.Join(errs...); err != nil || uerr != nil {
		return err
	}
	// The account is gone whether the mail arrives or not; the log of mails shows one that failed.
	_ = s.identity.SendDeleted(ctx, u, kept)
	return nil
}

// Cleanup performs periodic data retention tasks: expired auth tokens/challenges,
// unaccepted invitations, and run screenshots past 90 days retention.
func (s *Service) Cleanup(ctx context.Context) error {
	var errs []error
	if s.identity != nil {
		if err := s.identity.Cleanup(ctx); err != nil {
			errs = append(errs, fmt.Errorf("identity cleanup: %w", err))
		}
	}
	if s.apps != nil && s.blobs != nil {
		if _, err := s.apps.PurgeExpiredScreenshots(ctx, s.blobs); err != nil {
			errs = append(errs, fmt.Errorf("screenshots cleanup: %w", err))
		}
	}
	return errors.Join(errs...)
}
