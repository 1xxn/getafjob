package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/matching/embed"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/profile"
	profilestore "github.com/1xxn/getafjob/internal/profile/adapters/pgstore"
)

// MatchArgs matches open jobs for one user, or for all users when UserID is nil (after a crawl); with AfterJob only
// the jobs after it (the new ones of a watch pass, ADR 0039). The fitting jobs after AfterJob, or after NewAfter (the
// newest job before a crawl), are announced (#717).
type MatchArgs struct {
	UserID   uuid.UUID `json:"user_id,omitzero"`
	AfterJob int64     `json:"after_job,omitempty"`
	NewAfter int64     `json:"new_after,omitempty"`
}

// Kind implements river.JobArgs.
func (MatchArgs) Kind() string { return "match" }

// InsertOpts: at most one run over all users and the same jobs waits or runs. Runs for one user are never merged,
// so a profile change during a run is not lost.
func (a MatchArgs) InsertOpts() river.InsertOpts {
	if a.UserID != uuid.Nil {
		return river.InsertOpts{MaxAttempts: 3}
	}
	return river.InsertOpts{MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true,
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

type matchWorker struct {
	river.WorkerDefaults[MatchArgs]
	svc    *matching.Service
	logger *slog.Logger
	notify notifier
	alert  func(ctx context.Context, user uuid.UUID, after int64) // nil: no alerts on new jobs
}

// Timeout bounds one run over the whole index.
func (w *matchWorker) Timeout(*river.Job[MatchArgs]) time.Duration { return 30 * time.Minute }

func (w *matchWorker) Work(ctx context.Context, job *river.Job[MatchArgs]) error {
	var users []uuid.UUID
	if job.Args.UserID != uuid.Nil {
		users = []uuid.UUID{job.Args.UserID}
	}
	newAfter := job.Args.NewAfter
	if job.Args.AfterJob > 0 {
		newAfter = job.Args.AfterJob
	}
	st, err := w.svc.RunAfter(ctx, users, job.Args.AfterJob, newAfter)
	if err != nil {
		return err
	}
	switch {
	case w.notify == nil:
	case job.Args.AfterJob > 0: // a watch pass: only the users with new fitting jobs hear of them
		for u, n := range st.Fits {
			if n > 0 {
				w.notify(ctx, events.TopicMatches, "new", u)
			}
		}
	default: // one user's ratings, or (after a crawl) everyone's
		w.notify(ctx, events.TopicMatches, "rated", job.Args.UserID)
	}
	if w.alert != nil { // after the live event, so the list has the jobs the alert names
		for u, n := range st.New {
			if n > 0 {
				w.alert(ctx, u, newAfter)
			}
		}
	}
	w.logger.InfoContext(ctx, "matching finished", "users", st.Users, "jobs", st.Jobs,
		"match", st.Decisions[matching.Match], "maybe", st.Decisions[matching.Maybe], "skip", st.Decisions[matching.Skip])
	if c, err := river.ClientFromContextSafely[pgx.Tx](ctx); err == nil {
		_, _ = c.Insert(ctx, PlanArgs{UserID: job.Args.UserID}, nil) // one user's plan waits until this job has ended
		_, _ = c.Insert(ctx, FormsArgs{}, nil)
	}
	return nil
}

// profileCriteria reads the matching criteria from profiles and preferences.
type profileCriteria struct {
	svc   *profile.Service
	store *profilestore.Store
}

func (p profileCriteria) Users(ctx context.Context) ([]uuid.UUID, error) {
	return p.store.ActiveUsers(ctx)
}

func (p profileCriteria) Criteria(ctx context.Context, userID uuid.UUID) (matching.Criteria, error) {
	snap, err := p.svc.Get(ctx, userID)
	if err != nil {
		return matching.Criteria{}, err
	}
	return criteriaOf(snap), nil
}

// criteriaOf is what a profile and its preferences mean for matching.
func criteriaOf(snap profile.Snapshot) matching.Criteria {
	pr, pf := snap.Preferences, snap.Profile
	c := matching.Criteria{Titles: pr.Titles, ExcludeTitles: pr.ExcludeTitles, ExcludeKinds: pr.NotKinds, Language: pr.Language, Settled: pf.Settled, Locations: pr.Locations,
		Remote: pr.Remote, RemoteRegions: snap.Regions(), Permit: snap.Permit(), Sponsored: pf.Work.NeedsSponsorship == profile.Yes, MinSalary: pr.MinSalary, Skills: pf.Skills,
		YearsTotal: pf.Work.YearsTotal}
	for _, l := range pf.Languages {
		c.Languages = append(c.Languages, matching.Language{Name: l.Name, Level: l.Level})
	}
	return c
}

// searchTerms feed the search-based sources: the wanted titles and on-site cities of all users.
type searchTerms struct {
	Queries, Cities []string
}

// Limits keep the searches bounded however many users there are: a crawl asks for crawlQueries titles, the next one
// for the next, and the watch passes go through all of them.
const (
	maxQueries   = 300
	crawlQueries = 25
	maxCities    = 10
)

func preferenceTerms(store *profilestore.Store, logger *slog.Logger) func(context.Context) (searchTerms, error) {
	return func(ctx context.Context) (searchTerms, error) {
		raw, err := store.ActivePreferences(ctx)
		if err != nil {
			return searchTerms{}, err
		}
		var titles, cities [][]string
		for _, b := range raw {
			var p profile.Preferences
			if err := json.Unmarshal(b, &p); err != nil {
				logger.WarnContext(ctx, "preferences skipped", "err", err)
				continue
			}
			names := make([]string, len(p.Locations))
			for i, l := range p.Locations {
				names[i], _ = places.Wanted(l) // "Berlin +50 km" searches for Berlin
			}
			titles, cities = append(titles, p.Titles), append(cities, names)
		}
		return searchTerms{Queries: union(titles, maxQueries), Cities: union(cities, maxCities)}, nil
	}
}

// union merges lists without case-insensitive duplicates, taking the users' entries in turn so every user's
// first choices make it under the limit.
func union(lists [][]string, limit int) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; len(out) < limit; i++ {
		more := false
		for _, l := range lists {
			if i >= len(l) {
				continue
			}
			more = true
			if k := strings.ToLower(strings.TrimSpace(l[i])); k != "" && !seen[k] && len(out) < limit {
				seen[k] = true
				out = append(out, strings.TrimSpace(l[i]))
			}
		}
		if !more {
			break
		}
	}
	return out
}

// loadEmbedder loads the static embedding model for matching (ADR 0029). Without it, matching uses the rules alone,
// so a missing or broken model is logged, not fatal.
func loadEmbedder(cfg config.Config, logger *slog.Logger) matching.Embedder {
	if cfg.EmbedModel == "" {
		return nil
	}
	start := time.Now()
	m, err := embed.Load(cfg.EmbedModel, 0)
	if err != nil {
		logger.Warn("embedding model not loaded; matching uses the rules alone, similar questions are found by their words", "dir", cfg.EmbedModel, "err", err)
		return nil
	}
	logger.Info("embedding model loaded", "dims", m.Dim(), "took", time.Since(start).Round(time.Millisecond).String())
	return m
}
