// Package pgstore implements discovery.Store on PostgreSQL (sqlc queries in q). The job index is global and holds no
// personal data, so it runs in the system context.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// Store is the PostgreSQL job index.
type Store struct{ pool *pgxpool.Pool }

var (
	_ discovery.Store       = (*Store)(nil)
	_ discovery.Boards      = (*Store)(nil)
	_ discovery.BoardChecks = (*Store)(nil)
	_ discovery.BoardStates = (*Store)(nil)
)

// New returns a store on pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) system(ctx context.Context, fn func(*q.Queries) error) error {
	return db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error { return fn(q.New(tx)) })
}

// StartRun records the start of a crawl.
func (s *Store) StartRun(ctx context.Context, sources []string, at time.Time) (id int64, err error) {
	return s.startRun(ctx, sources, at, false)
}

// StartWatch starts the run of a watch pass.
func (s *Store) StartWatch(ctx context.Context, sources []string, at time.Time) (id int64, err error) {
	return s.startRun(ctx, sources, at, true)
}

func (s *Store) startRun(ctx context.Context, sources []string, at time.Time, watch bool) (id int64, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		id, err = qs.StartRun(ctx, q.StartRunParams{StartedAt: at, Sources: sources, Watch: watch})
		return err
	})
	return id, err
}

// FinishRun stores the crawl's statistics and per-source errors.
func (s *Store) FinishRun(ctx context.Context, runID int64, st discovery.Stats, errs map[string]string, at time.Time) error {
	stats, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if errs == nil {
		errs = map[string]string{}
	}
	e, err := json.Marshal(errs)
	if err != nil {
		return err
	}
	return s.system(ctx, func(qs *q.Queries) error {
		return qs.FinishRun(ctx, q.FinishRunParams{ID: runID, FinishedAt: &at, Stats: stats, Errors: e})
	})
}

// Upsert inserts, updates, reopens or merges one posting and records a snapshot of every change.
func (s *Store) Upsert(ctx context.Context, runID int64, p discovery.Posting, at time.Time) (change discovery.Change, dup bool, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		_, change, dup, err = upsert(ctx, qs, runID, p, at)
		return err
	})
	return change, dup, err
}

// UpsertPosting records one posting directly (e.g. from single URL ingestion) and returns its ID; a duplicate of a
// job in the index returns that job.
func (s *Store) UpsertPosting(ctx context.Context, p discovery.Posting, at time.Time) (id int64, change discovery.Change, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		id, change, _, err = upsert(ctx, qs, 0, p, at)
		return err
	})
	return id, change, err
}

// AddPosting stores p unless its source has an open job under the same ID: a page sent from the browser (#686)
// never changes a job the index holds, it only marks it seen.
func (s *Store) AddPosting(ctx context.Context, p discovery.Posting, at time.Time) (id int64, change discovery.Change, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		job, err := qs.JobByFingerprint(ctx, discovery.Fingerprint(p.Source, p.ExternalID))
		switch {
		case err == nil && job.Status == "open":
			id, change = job.ID, discovery.ChangeUnchanged
			_, err = qs.TouchOpenJobs(ctx, q.TouchOpenJobsParams{At: at, Fingerprints: []string{discovery.Fingerprint(p.Source, p.ExternalID)}})
			return err
		case err != nil && !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		id, change, _, err = upsert(ctx, qs, 0, p, at)
		return err
	})
	return id, change, err
}

func upsert(ctx context.Context, qs *q.Queries, runID int64, p discovery.Posting, at time.Time) (int64, discovery.Change, bool, error) {
	fp := discovery.Fingerprint(p.Source, p.ExternalID)
	mk := discovery.MatchKey(p.Company, p.Title)
	hash := discovery.ContentHash(p.Title, p.Location, p.Description)
	if err := qs.LockMatchKey(ctx, mk); err != nil {
		return 0, "", false, err
	}

	job, err := qs.JobByFingerprint(ctx, fp)
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, err
	}
	if found && p.Description == "" {
		hash = discovery.ContentHash(p.Title, p.Location, job.Description) // details not loaded this time
	}

	if !found {
		other, err := sameJob(ctx, qs, p, mk)
		if err != nil {
			return 0, "", false, err
		}
		switch {
		case other != nil && discovery.IsAggregator(p.Source):
			return other.ID, discovery.ChangeUnchanged, true, nil
		case other != nil && discovery.IsAggregator(other.Source):
			// The company board replaces the job-board entry (direct link, complete data).
			alt := other.AltUrls
			if other.Url != "" && other.Url != p.URL && !slices.Contains(alt, other.Url) {
				alt = append(alt, other.Url)
			}
			if err := qs.UpdateJob(ctx, updateParams(other.ID, fp, mk, hash, p, alt, true, at)); err != nil {
				return 0, "", false, err
			}
			return other.ID, discovery.ChangeMerged, false, snapshot(ctx, qs, other.ID, runID, discovery.ChangeMerged, p, hash, nil, at)
		}
		var salMin, salMax *int32
		if p.SalaryMin > 0 {
			v := int32(min(max(p.SalaryMin, 0), 10_000_000))
			salMin = &v
		}
		if p.SalaryMax > 0 {
			v := int32(min(max(p.SalaryMax, 0), 10_000_000))
			salMax = &v
		}
		salCurr := "EUR"
		if p.SalaryCurrency != "" {
			salCurr = p.SalaryCurrency
		}
		id, err := qs.InsertJob(ctx, q.InsertJobParams{
			Fingerprint: fp, MatchKey: mk, Source: p.Source, ExternalID: p.ExternalID, Company: p.Company,
			Title: p.Title, Location: p.Location, Workplace: string(p.Workplace), Url: p.URL, ApplyUrl: p.ApplyURL,
			Description: p.Description, Posted: date(p.Posted), ContentHash: hash, FirstSeen: at,
			SalaryMin: salMin, SalaryMax: salMax, SalaryCurrency: &salCurr, PostedAt: stamp(p.PostedAt),
		})
		if err != nil {
			return 0, "", false, err
		}
		return id, discovery.ChangeNew, false, snapshot(ctx, qs, id, runID, discovery.ChangeNew, p, hash, nil, at)
	}

	change := discovery.ChangeUnchanged
	diff := map[string]any{}
	if job.Title != p.Title {
		diff["title"] = []string{job.Title, p.Title}
	}
	if job.Location != p.Location {
		diff["location"] = []string{job.Location, p.Location}
	}
	if job.ContentHash != hash {
		diff["content"] = "changed"
	}
	if len(diff) > 0 {
		change = discovery.ChangeUpdated
	}
	if job.Status == "closed" {
		change = discovery.ChangeReopened
	}
	if err := qs.UpdateJob(ctx, updateParams(job.ID, fp, mk, hash, p, job.AltUrls, false, at)); err != nil {
		return 0, "", false, err
	}
	if change == discovery.ChangeUnchanged {
		return job.ID, change, false, nil
	}
	return job.ID, change, false, snapshot(ctx, qs, job.ID, runID, change, p, hash, diff, at)
}

// sameJob finds the open job another source already lists under the same match key. A job board that lists a job
// twice (reposted under a new ID) counts as well when the location is the same; a company board may list one title
// in several places.
func sameJob(ctx context.Context, qs *q.Queries, p discovery.Posting, mk string) (*q.OpenJobsByMatchKeyRow, error) {
	if discovery.CompanyKey(p.Company) == "" {
		return nil, nil // without a company every "Software Engineer" would match
	}
	rows, err := qs.OpenJobsByMatchKey(ctx, mk)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Source != p.Source && compatibleLocation(rows[i].Location, p.Location) {
			return &rows[i], nil
		}
	}
	if discovery.IsAggregator(p.Source) {
		for i := range rows {
			if rows[i].Location == p.Location {
				return &rows[i], nil
			}
		}
	}
	return nil, nil
}

func compatibleLocation(a, b string) bool {
	fa, fb := discovery.Fold(a), discovery.Fold(b)
	if fa == "" || fb == "" || fa == fb || strings.Contains(fa, fb) || strings.Contains(fb, fa) {
		return true
	}
	ca, cb := primaryCity(fa), primaryCity(fb)
	return ca != "" && ca == cb
}

func primaryCity(folded string) string {
	if i := strings.IndexAny(folded, ",;/|("); i >= 0 {
		folded = folded[:i]
	}
	return strings.TrimSpace(folded)
}

func updateParams(id int64, fp, mk, hash string, p discovery.Posting, alt []string, merge bool, at time.Time) q.UpdateJobParams {
	if alt == nil {
		alt = []string{}
	}
	var salMin, salMax *int32
	if p.SalaryMin > 0 {
		v := int32(min(max(p.SalaryMin, 0), 10_000_000))
		salMin = &v
	}
	if p.SalaryMax > 0 {
		v := int32(min(max(p.SalaryMax, 0), 10_000_000))
		salMax = &v
	}
	salCurr := "EUR"
	if p.SalaryCurrency != "" {
		salCurr = p.SalaryCurrency
	}
	return q.UpdateJobParams{
		ID: id, Fingerprint: fp, MatchKey: mk, Source: p.Source, ExternalID: p.ExternalID, Company: p.Company,
		Title: p.Title, Location: p.Location, Workplace: string(p.Workplace), Url: p.URL, Merge: merge,
		ApplyUrl: p.ApplyURL, AltUrls: alt, Description: p.Description, Posted: date(p.Posted), ContentHash: hash,
		SalaryMin: salMin, SalaryMax: salMax, SalaryCurrency: salCurr,
		LastSeen: at,
	}
}

func snapshot(ctx context.Context, qs *q.Queries, jobID, runID int64, c discovery.Change, p discovery.Posting, hash string, diff map[string]any, at time.Time) error {
	if diff == nil {
		diff = map[string]any{}
	}
	b, err := json.Marshal(diff)
	if err != nil {
		return err
	}
	var runPtr *int64
	if runID > 0 {
		runPtr = &runID
	}
	return qs.InsertSnapshot(ctx, q.InsertSnapshotParams{
		JobID: jobID, CrawlRun: runPtr, Change: string(c), Title: p.Title, Location: p.Location,
		ContentHash: hash, Diff: b, CreatedAt: at,
	})
}

func date(s string) pgtype.Date {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: t, Valid: true}
}

// stamp is a source's publication time; nil when it gave none or one more than a day ahead (a wrong clock).
func stamp(t time.Time) *time.Time {
	if t.IsZero() || time.Until(t) > 24*time.Hour {
		return nil
	}
	return &t
}

// OpenJobs lists the open jobs of the given sources.
func (s *Store) OpenJobs(ctx context.Context, sources []string) ([]discovery.OpenJob, error) {
	var out []discovery.OpenJob
	err := s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.OpenJobsOfSources(ctx, sources)
		if err != nil {
			return err
		}
		out = make([]discovery.OpenJob, len(rows))
		for i, r := range rows {
			out[i] = discovery.OpenJob{ID: r.ID, Fingerprint: r.Fingerprint, Source: r.Source, LastSeen: r.LastSeen}
		}
		return nil
	})
	return out, err
}

// StaleImports returns open jobs added by URL that were not seen since seenBefore, longest unseen first.
func (s *Store) StaleImports(ctx context.Context, seenBefore time.Time, limit int) ([]discovery.ImportedJob, error) {
	var out []discovery.ImportedJob
	err := s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.StaleImportedJobs(ctx, q.StaleImportedJobsParams{SeenBefore: seenBefore, MaxRows: int32(min(limit, 1000))}) //nolint:gosec // bounded above
		for _, r := range rows {
			out = append(out, discovery.ImportedJob{ID: r.ID, Fingerprint: r.Fingerprint, URL: r.Url, LastSeen: r.LastSeen})
		}
		return err
	})
	return out, err
}

// Seen marks open jobs as seen and returns the fingerprints it found.
func (s *Store) Seen(ctx context.Context, fingerprints []string, at time.Time) (map[string]bool, error) {
	out := map[string]bool{}
	if len(fingerprints) == 0 {
		return out, nil
	}
	err := s.system(ctx, func(qs *q.Queries) error {
		fps, err := qs.TouchOpenJobs(ctx, q.TouchOpenJobsParams{At: at, Fingerprints: fingerprints})
		for _, fp := range fps {
			out[fp] = true
		}
		return err
	})
	return out, err
}

// Described returns the fingerprints of stored jobs that have a description.
func (s *Store) Described(ctx context.Context, fingerprints []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(fingerprints) == 0 {
		return out, nil
	}
	err := s.system(ctx, func(qs *q.Queries) error {
		fps, err := qs.DescribedJobs(ctx, fingerprints)
		for _, fp := range fps {
			out[fp] = true
		}
		return err
	})
	return out, err
}

// Close marks jobs as closed and records a snapshot for each.
func (s *Store) Close(ctx context.Context, runID int64, ids []int64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return s.system(ctx, func(qs *q.Queries) error {
		for _, id := range ids {
			r, err := qs.CloseJob(ctx, q.CloseJobParams{ID: id, ClosedAt: &at})
			if errors.Is(err, pgx.ErrNoRows) {
				continue // closed meanwhile
			}
			if err != nil {
				return err
			}
			if err := qs.InsertSnapshot(ctx, q.InsertSnapshotParams{
				JobID: id, CrawlRun: &runID, Change: string(discovery.ChangeClosed), Title: r.Title,
				Location: r.Location, ContentHash: r.ContentHash, Diff: []byte("{}"), CreatedAt: at,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// ImportBoards upserts boards in one transaction.
func (s *Store) ImportBoards(ctx context.Context, boards []discovery.Board) (inserted, updated int, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		inserted, updated = 0, 0
		for _, b := range boards {
			cfg := b.Config
			if len(cfg) == 0 {
				cfg = []byte("{}")
			}
			isNew, err := qs.UpsertBoard(ctx, q.UpsertBoardParams{Ats: b.ATS, Slug: b.Slug, Company: b.Company, Config: cfg})
			if err != nil {
				return err
			}
			if isNew {
				inserted++
			} else {
				updated++
			}
		}
		return nil
	})
	return inserted, updated, err
}

// EnabledBoards lists the boards to crawl.
func (s *Store) EnabledBoards(ctx context.Context) ([]discovery.Board, error) {
	var out []discovery.Board
	err := s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.EnabledBoards(ctx)
		for _, r := range rows {
			out = append(out, discovery.Board{ID: r.ID, ATS: r.Ats, Slug: r.Slug, Company: r.Company, Config: r.Config,
				Validators: discovery.Validators{ETag: r.Etag, LastModified: r.LastModified},
				Registry:   discovery.RegistryEntry{State: discovery.ITState(r.ItState)}})
		}
		return err
	})
	return out, err
}

// registryBoard is a board as the crawl reads it from the registry.
func registryBoard(id int64, ats, slug, company string, cfg []byte, etag, lm, state string, itJobs int32, failures int16,
	memo []byte,
) discovery.Board {
	return discovery.Board{ID: id, ATS: ats, Slug: slug, Company: company, Config: cfg, Memo: memo,
		Validators: discovery.Validators{ETag: etag, LastModified: lm},
		Registry:   discovery.RegistryEntry{State: discovery.ITState(state), ITJobs: int(itJobs), Failures: int(failures)}}
}

// CrawlBoards lists the boards a crawl at now reads: every enabled board with IT jobs, then the due others.
func (s *Store) CrawlBoards(ctx context.Context, now time.Time) ([]discovery.Board, error) {
	var out []discovery.Board
	err := s.system(ctx, func(qs *q.Queries) error {
		it, err := qs.ITBoards(ctx)
		if err != nil {
			return err
		}
		for _, r := range it {
			out = append(out, registryBoard(r.ID, r.Ats, r.Slug, r.Company, r.Config, r.Etag, r.LastModified, r.ItState, r.ItJobs, r.Failures,
				r.Memo))
		}
		due, err := dueBoards(ctx, qs, now, discovery.AllSystems)
		out = append(out, due...)
		return err
	})
	return out, err
}

// DueBoards lists the due boards outside the IT state that a backlog read at now reads (discovery.Backlog).
func (s *Store) DueBoards(ctx context.Context, now time.Time, part discovery.Part) ([]discovery.Board, error) {
	var out []discovery.Board
	err := s.system(ctx, func(qs *q.Queries) error {
		var err error
		out, err = dueBoards(ctx, qs, now, part)
		return err
	})
	return out, err
}

func dueBoards(ctx context.Context, qs *q.Queries, now time.Time, part discovery.Part) ([]discovery.Board, error) {
	rows, err := qs.DueBoards(ctx, q.DueBoardsParams{Now: &now, MaxPerSystem: discovery.MaxChecksPerSystem,
		Slow: discovery.SlowSystems, SlowMax: discovery.MaxChecksSlowSystem, MaxRows: discovery.MaxBoardChecks,
		Part: string(part)})
	out := make([]discovery.Board, 0, len(rows))
	for _, r := range rows {
		out = append(out, registryBoard(r.ID, r.Ats, r.Slug, r.Company, r.Config, r.Etag, r.LastModified, r.ItState, r.ItJobs, r.Failures,
			r.Memo))
	}
	return out, err
}

// WatchBoards lists the n boards a watch pass at now reads (discovery.Watchlist).
func (s *Store) WatchBoards(ctx context.Context, now time.Time, n int) ([]discovery.Board, error) {
	var out []discovery.Board
	err := s.system(ctx, func(qs *q.Queries) error {
		n = min(max(n, 0), math.MaxInt32)
		rows, err := qs.WatchBoards(ctx, q.WatchBoardsParams{DueBefore: now.Add(-discovery.WatchEvery),
			BusySince: now.Add(-discovery.BusyFor), BusyLeadSeconds: discovery.BusyLead.Seconds(),
			MaxRows: int32(n), PerLane: discovery.MaxWatchPerLane}) //nolint:gosec // bounded
		for _, r := range rows {
			out = append(out, discovery.Board{ID: r.ID, ATS: r.Ats, Slug: r.Slug, Company: r.Company, Config: r.Config,
				Validators: discovery.Validators{ETag: r.Etag, LastModified: r.LastModified}, Memo: r.Memo,
				Registry: discovery.RegistryEntry{State: discovery.ITListed}})
		}
		return err
	})
	return out, err
}

// SaveWatched records what a watch pass at at saw of the boards (discovery.Watchlist).
func (s *Store) SaveWatched(ctx context.Context, states []discovery.BoardState, at time.Time) error {
	return s.system(ctx, func(qs *q.Queries) error {
		for _, st := range states {
			if err := qs.SaveWatched(ctx, q.SaveWatchedParams{ID: st.ID, At: &at, FoundNew: st.New, Failed: st.Error != "",
				Etag: st.Validators.ETag, LastModified: st.Validators.LastModified, Memo: memo(st.Memo)}); err != nil {
				return err
			}
		}
		return countReads(ctx, qs, states, at)
	})
}

// daysKept is how long the figures per day of a source stay.
const daysKept = 60

// countReads adds the reads of a pass to the figures per day; a source that was put off was not read.
func countReads(ctx context.Context, qs *q.Queries, states []discovery.BoardState, at time.Time) error {
	p := q.CountBoardReadsParams{Day: day(at)}
	for _, st := range states {
		if !discovery.Deferred(st.Error) {
			p.Ids, p.Errors = append(p.Ids, st.ID), append(p.Errors, st.Error)
		}
	}
	if len(p.Ids) == 0 {
		return nil
	}
	if err := qs.CountBoardReads(ctx, p); err != nil {
		return err
	}
	return qs.ForgetBoardDays(ctx, day(at.AddDate(0, 0, -daysKept)))
}

func day(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

// Skipped marks remembered non-IT jobs as seen at and returns the fingerprints it found.
func (s *Store) Skipped(ctx context.Context, fingerprints []string, at time.Time) (map[string]bool, error) {
	out := map[string]bool{}
	if len(fingerprints) == 0 {
		return out, nil
	}
	err := s.system(ctx, func(qs *q.Queries) error {
		fps, err := qs.TouchSkipped(ctx, q.TouchSkippedParams{At: at, Fingerprints: fingerprints})
		for _, fp := range fps {
			out[fp] = true
		}
		return err
	})
	return out, err
}

// Skip remembers non-IT jobs and forgets those not seen for discovery.SkipMemory.
func (s *Store) Skip(ctx context.Context, fingerprints []string, at time.Time) error {
	return s.system(ctx, func(qs *q.Queries) error {
		if len(fingerprints) > 0 {
			if err := qs.InsertSkipped(ctx, q.InsertSkippedParams{Fingerprints: fingerprints, At: at}); err != nil {
				return err
			}
		}
		return qs.ForgetSkipped(ctx, at.Add(-discovery.SkipMemory))
	})
}

// BoardCandidates returns open job-board hits of companies without a check that still holds.
func (s *Store) BoardCandidates(ctx context.Context, now time.Time, maxRows int) ([]discovery.Hit, error) {
	var out []discovery.Hit
	err := s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.BoardCandidates(ctx, q.BoardCandidatesParams{
			Aggregators: discovery.Aggregators(), Now: now, MaxRows: int32(min(maxRows, 1<<20)), //nolint:gosec // bounded
		})
		for _, r := range rows {
			out = append(out, discovery.Hit{Company: r.Company, Title: r.Title, URL: r.Url, ApplyURL: r.ApplyUrl, MatchKey: r.MatchKey})
		}
		return err
	})
	return out, err
}

// RecordBoardChecks stores the outcomes and adds confirmed boards that are not known yet (slugs compared without
// case).
func (s *Store) RecordBoardChecks(ctx context.Context, checks []discovery.BoardCheck, at time.Time) (added int, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		added = 0
		for _, c := range checks {
			var boardID *int64
			if b := c.Board; b != nil {
				id, isNew, err := discoveredBoard(ctx, qs, *b)
				if err != nil {
					return err
				}
				boardID = &id
				if isNew {
					added++
				}
			}
			if err := qs.RecordBoardCheck(ctx, q.RecordBoardCheckParams{
				CompanyKey: c.CompanyKey, CheckedAt: at, RecheckAt: at.Add(c.Result.RecheckAfter()),
				Result: string(c.Result), BoardID: boardID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return added, err
}

func discoveredBoard(ctx context.Context, qs *q.Queries, b discovery.Board) (id int64, isNew bool, err error) {
	id, err = qs.BoardBySlug(ctx, q.BoardBySlugParams{Ats: b.ATS, Slug: b.Slug})
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, false, err
	}
	cfg := b.Config
	if len(cfg) == 0 {
		cfg = []byte("{}")
	}
	id, err = qs.InsertDiscoveredBoard(ctx, q.InsertDiscoveredBoardParams{Ats: b.ATS, Slug: b.Slug, Company: b.Company, Config: cfg})
	return id, err == nil, err
}

// SaveBoardStates records when each board was crawled, its error code, its registry state and, after a good fetch,
// its validators.
func (s *Store) SaveBoardStates(ctx context.Context, states []discovery.BoardState, at time.Time) error {
	return s.system(ctx, func(qs *q.Queries) error {
		for _, st := range states {
			r := st.Registry
			if r.State == "" {
				r.State = discovery.ITUnknown
			}
			if err := qs.SaveBoardState(ctx, q.SaveBoardStateParams{
				ID: st.ID, At: &at, LastError: st.Error, Company: st.Company,
				Etag: st.Validators.ETag, LastModified: st.Validators.LastModified,
				ItState: string(r.State), ItJobs: int32(min(r.ITJobs, math.MaxInt32)), //nolint:gosec // bounded
				Failures: int16(min(r.Failures, math.MaxInt16)), NextCheckAt: r.NextCheck, //nolint:gosec // bounded
				FoundNew: st.New, Memo: memo(st.Memo), Deferred: discovery.Deferred(st.Error),
			}); err != nil {
				return err
			}
		}
		return countReads(ctx, qs, states, at)
	})
}

// maxMemo bounds a stored memo; a larger one is not kept.
const maxMemo = 16 << 10

// memo is the memo to store: nil (keep the stored one) when there is none or it is too large.
func memo(b []byte) []byte {
	if len(b) == 0 || len(b) > maxMemo {
		return nil
	}
	return b
}

// LatestJobID returns the newest job of the index (0: none).
func (s *Store) LatestJobID(ctx context.Context) (id int64, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		id, err = qs.LatestJobID(ctx)
		return err
	})
	return id, err
}

// LatestCrawlStart returns when the newest full crawl started, finished or not; false before the first one.
func (s *Store) LatestCrawlStart(ctx context.Context) (time.Time, bool, error) {
	var at time.Time
	err := s.system(ctx, func(qs *q.Queries) error {
		t, err := qs.LatestCrawlStart(ctx)
		at = t
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return at, err == nil, err
}

// LatestCrawlRun returns the most recent completed crawl run.
func (s *Store) LatestCrawlRun(ctx context.Context) (*discovery.CrawlRun, error) {
	var out *discovery.CrawlRun
	err := s.system(ctx, func(qs *q.Queries) error {
		row, err := qs.LatestCrawlRun(ctx)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		var stats discovery.Stats
		if len(row.Stats) > 0 {
			_ = json.Unmarshal(row.Stats, &stats)
		}
		var errs map[string]string
		if len(row.Errors) > 0 {
			_ = json.Unmarshal(row.Errors, &errs)
		}
		out = &discovery.CrawlRun{
			ID:         row.ID,
			StartedAt:  row.StartedAt,
			FinishedAt: row.FinishedAt,
			Sources:    row.Sources,
			Stats:      stats,
			Errors:     errs,
		}
		return nil
	})
	return out, err
}

// ActiveCrawlRun returns an ongoing crawl run started after since.
func (s *Store) ActiveCrawlRun(ctx context.Context, since time.Time) (*discovery.ActiveRun, error) {
	var out *discovery.ActiveRun
	err := s.system(ctx, func(qs *q.Queries) error {
		row, err := qs.ActiveCrawlRun(ctx, since)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		out = &discovery.ActiveRun{ID: row.ID, StartedAt: row.StartedAt, Sources: row.Sources}
		if len(row.Progress) > 0 {
			_ = json.Unmarshal(row.Progress, &out.Progress)
		}
		return nil
	})
	return out, err
}

// SaveRunProgress records how far a run is (#755).
func (s *Store) SaveRunProgress(ctx context.Context, p discovery.Progress) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.system(ctx, func(qs *q.Queries) error {
		return qs.SaveRunProgress(ctx, q.SaveRunProgressParams{ID: p.Run, Progress: b})
	})
}
