package urlimport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

var (
	// ErrInvalidURL reports a malformed or non-public URL.
	ErrInvalidURL = errors.New("invalid or non-public URL")
	// ErrFetchFailed reports an HTTP error when fetching the page.
	ErrFetchFailed = errors.New("failed to fetch URL")
	// ErrNoJobFound reports that no job title or company could be extracted.
	ErrNoJobFound = errors.New("could not extract job posting from URL")
)

// maxPage is how much of a page is read; career sites often embed megabytes of scripts after the posting data,
// so a longer page is cut, not refused (#213).
const maxPage = 8 << 20

var (
	// ErrUnsupportedBoard reports that no ATS or career site could be detected.
	ErrUnsupportedBoard = errors.New("could not detect a supported job board at this URL")
)

// CrawlStatus summarizes current and previous crawl runs for the UI.
type CrawlStatus struct {
	Running    bool
	Queued     bool
	Read       int // sources a running crawl has read, of Sources
	Sources    int
	LastRunAt  *time.Time
	LastStats  discovery.Stats
	LastErrors int
}

// JobUpserter stores a single posting in the index and returns its ID. AddPosting leaves an open job under the same
// ID as it is.
type JobUpserter interface {
	UpsertPosting(ctx context.Context, p discovery.Posting, at time.Time) (int64, discovery.Change, error)
	AddPosting(ctx context.Context, p discovery.Posting, at time.Time) (int64, discovery.Change, error)
	LatestCrawlRun(ctx context.Context) (*discovery.CrawlRun, error)
	ActiveCrawlRun(ctx context.Context, since time.Time) (*discovery.ActiveRun, error)
}

// MatchEvaluator evaluates a job and saves its match result for a user.
type MatchEvaluator interface {
	EvaluateAndSave(ctx context.Context, userID uuid.UUID, jobID int64, p discovery.Posting, at time.Time) error
}

// CrawlQueue enqueues manual crawls and checks queue status.
type CrawlQueue interface {
	QueueCrawl(ctx context.Context) (queued bool, err error)
	IsQueued(ctx context.Context) (bool, error)
}

// Listed reports whether a job is in the user's list (not filtered out, not a poor fit).
type Listed func(ctx context.Context, userID uuid.UUID, jobID int64) (bool, error)

// Service coordinates job URL ingestion, crawl controls, and career site additions.
type Service struct {
	client       *http.Client
	allowPrivate bool // for tests
	discovery    JobUpserter
	boards       discovery.Boards
	matcher      MatchEvaluator
	queue        CrawlQueue
	coverage     discovery.CoverageStore // nil: imports are not reported
	listed       Listed                  // nil: every known job counts as listed
	now          func() time.Time
}

// Options configure the urlimport Service.
type Options struct {
	Client       *http.Client
	AllowPrivate bool
	Discovery    JobUpserter
	Boards       discovery.Boards
	Matcher      MatchEvaluator
	Queue        CrawlQueue
	Coverage     discovery.CoverageStore
	Listed       Listed
	Now          func() time.Time
}

// NewService returns an ingestion and crawl control service.
func NewService(opts Options) *Service {
	c := opts.Client
	if c == nil {
		c = netguard.NewClient(netguard.ClientOptions{
			Timeout:      20 * time.Second,
			AllowPrivate: opts.AllowPrivate,
		})
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		client:       c,
		allowPrivate: opts.AllowPrivate,
		discovery:    opts.Discovery,
		boards:       opts.Boards,
		matcher:      opts.Matcher,
		queue:        opts.Queue,
		coverage:     opts.Coverage,
		listed:       opts.Listed,
		now:          now,
	}
}

// Import is a job added by its link and what that says about coverage (#674): whether getafjob knew it and which
// channel should have found it.
type Import struct {
	JobID   int64
	Outcome discovery.Outcome
	Channel discovery.Channel
}

// ImportJob fetches a job posting by URL, extracts its metadata, stores it in the index, computes the match score
// against the user's profile and reports the job as found elsewhere.
func (s *Service) ImportJob(ctx context.Context, userID uuid.UUID, rawURL string) (Import, error) {
	rawURL, err := s.checkURL(rawURL)
	if err != nil {
		return Import{}, err
	}
	return s.record(ctx, userID, rawURL, func() (int64, discovery.Change, error) { return s.importPage(ctx, userID, rawURL) })
}

// ImportBrowserPage adds the job of a page the user has open in their browser (#686), where getafjob itself may
// meet a bot check. A job the server reads from the page itself (schema.org JobPosting) wins. Otherwise the page
// from the browser counts, which nobody can verify: it is stored under "browser:<host>", which every other source
// replaces, never changes an open job the index holds and applies only at the page itself.
func (s *Service) ImportBrowserPage(ctx context.Context, userID uuid.UUID, rawURL string, page []byte) (Import, error) {
	rawURL, err := s.checkURL(rawURL)
	if err != nil {
		return Import{}, err
	}
	return s.record(ctx, userID, rawURL, func() (int64, discovery.Change, error) {
		if body, err := s.fetchPage(ctx, rawURL); err == nil && len(sources.JobPostings(body)) > 0 {
			if e, err := Extract(rawURL, body); err == nil && e.Title != "" && e.Company != "" {
				return s.save(ctx, userID, e, s.discovery.UpsertPosting)
			}
		}
		e, err := Extract(rawURL, page)
		if err != nil {
			return 0, "", err
		}
		e.Source, e.ATS, e.ApplyURL = BrowserSource(rawURL), "", rawURL
		return s.save(ctx, userID, e, s.discovery.AddPosting)
	})
}

// BrowserSource is the source of a job sent from the browser.
func BrowserSource(rawURL string) string {
	u, _ := url.Parse(rawURL)
	return "browser:" + strings.TrimPrefix(u.Hostname(), "www.")
}

// checkURL trims rawURL and accepts only public http and https links.
func (s *Service) checkURL(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if u, err := url.Parse(rawURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", ErrInvalidURL
	}
	if !s.allowPrivate && !netguard.PublicURL(rawURL) {
		return "", ErrInvalidURL
	}
	return rawURL, nil
}

// record runs an import and reports it as a job found elsewhere.
func (s *Service) record(ctx context.Context, userID uuid.UUID, rawURL string, run func() (int64, discovery.Change, error)) (Import, error) {
	imp := Import{Channel: ChannelOf(rawURL), Outcome: discovery.OutcomeUnreadable}
	jobID, change, err := run()
	if err == nil {
		imp.JobID, imp.Outcome = jobID, s.outcome(ctx, userID, jobID, change)
	}
	s.report(ctx, rawURL, imp)
	return imp, err
}

// outcome tells a job new to the index from a known one, and a known one in the user's list from a hidden one.
func (s *Service) outcome(ctx context.Context, userID uuid.UUID, jobID int64, change discovery.Change) discovery.Outcome {
	if change == discovery.ChangeNew {
		return discovery.OutcomeNew
	}
	if s.listed != nil {
		if ok, err := s.listed(ctx, userID, jobID); err == nil && !ok {
			return discovery.OutcomeHidden
		}
	}
	return discovery.OutcomeKnown
}

// report records the import as a job found elsewhere. A lost report must not lose the job, so it fails quietly.
func (s *Service) report(ctx context.Context, rawURL string, imp Import) {
	if s.coverage == nil {
		return
	}
	_ = s.coverage.RecordSighting(ctx, discovery.Sighting{URL: rawURL, Host: applymode.Host(rawURL), Channel: imp.Channel,
		Outcome: imp.Outcome, JobID: imp.JobID, At: s.now()})
}

// Coverage sums the reports of the last days, with the five most frequent missed hosts per channel.
func (s *Service) Coverage(ctx context.Context, days int) (discovery.Coverage, error) {
	if s.coverage == nil {
		return discovery.Coverage{}, nil
	}
	return s.coverage.Coverage(ctx, s.now().AddDate(0, 0, -days), 5)
}

// importPage reads the page, stores the posting and rates it for the user.
func (s *Service) importPage(ctx context.Context, userID uuid.UUID, rawURL string) (int64, discovery.Change, error) {
	body, err := s.fetchPage(ctx, rawURL)
	if err != nil {
		return 0, "", err
	}
	extracted, err := Extract(rawURL, body)
	if err != nil {
		return 0, "", err
	}
	return s.save(ctx, userID, extracted, s.discovery.UpsertPosting)
}

// fetchPage reads the page at rawURL.
func (s *Service) fetchPage(ctx context.Context, rawURL string) ([]byte, error) {
	resp, err := netguard.Get(ctx, s.client, rawURL, s.allowPrivate)
	if err != nil {
		return nil, errors.Join(ErrFetchFailed, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, ErrFetchFailed
	}
	body, err := netguard.ReadPrefix(resp.Body, maxPage)
	if err != nil {
		return nil, errors.Join(ErrFetchFailed, err)
	}
	return body, nil
}

// save stores the job and rates it for the user.
func (s *Service) save(ctx context.Context, userID uuid.UUID, e ExtractedJob,
	store func(context.Context, discovery.Posting, time.Time) (int64, discovery.Change, error)) (int64, discovery.Change, error) {
	if e.Title == "" || e.Company == "" {
		return 0, "", ErrNoJobFound
	}
	now := s.now()
	posting := e.ToPosting()
	jobID, change, err := store(ctx, posting, now)
	if err != nil {
		return 0, "", err
	}
	if s.matcher != nil {
		_ = s.matcher.EvaluateAndSave(ctx, userID, jobID, posting, now)
	}
	return jobID, change, nil
}

var _ discovery.ImportChecker = (*Service)(nil)

// CheckImport looks at the page of a job added by URL. The job is gone when the page answers 404 or 410 or no longer
// names a job and a company; anything else that fails (no answer, another status) is unknown and closes nothing.
func (s *Service) CheckImport(ctx context.Context, rawURL string) discovery.ImportState {
	if !s.allowPrivate && !netguard.PublicURL(rawURL) {
		return discovery.ImportUnknown
	}
	resp, err := netguard.Get(ctx, s.client, rawURL, s.allowPrivate)
	if err != nil {
		return discovery.ImportUnknown
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return discovery.ImportGone
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return discovery.ImportUnknown
	}
	body, err := netguard.ReadPrefix(resp.Body, maxPage)
	if err != nil {
		return discovery.ImportUnknown
	}
	extracted, err := Extract(rawURL, body)
	if err != nil {
		return discovery.ImportUnknown
	}
	if extracted.Title == "" || extracted.Company == "" {
		return discovery.ImportGone
	}
	return discovery.ImportOpen
}

// TriggerCrawl queues an immediate manual crawl job.
func (s *Service) TriggerCrawl(ctx context.Context) (queued bool, err error) {
	if s.queue == nil {
		return false, errors.New("crawl queue not configured")
	}
	return s.queue.QueueCrawl(ctx)
}

// CrawlStatus returns current crawler state and the last completed run stats.
func (s *Service) CrawlStatus(ctx context.Context) (CrawlStatus, error) {
	var st CrawlStatus
	now := s.now()

	// Check if a crawl is actively running in crawl_runs
	active, err := s.discovery.ActiveCrawlRun(ctx, now.Add(-2*time.Hour))
	if err == nil && active != nil {
		st.Running, st.Read, st.Sources = true, active.Progress.Read, active.Progress.Sources
	}

	// Check if a crawl is queued in river
	if s.queue != nil {
		if queued, err := s.queue.IsQueued(ctx); err == nil && queued {
			st.Queued = true
		}
	}

	// Read last completed crawl run
	latest, err := s.discovery.LatestCrawlRun(ctx)
	if err == nil && latest != nil {
		st.LastRunAt = latest.FinishedAt
		st.LastStats = latest.Stats
		st.LastErrors = len(latest.Errors)
	}

	return st, nil
}

// AddBoard detects the ATS platform behind a career URL and registers it in the crawl directory.
func (s *Service) AddBoard(ctx context.Context, rawURL string) (discovery.Board, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return discovery.Board{}, ErrInvalidURL
	}
	if !s.allowPrivate && !netguard.PublicURL(rawURL) {
		return discovery.Board{}, ErrInvalidURL
	}

	// 1. Direct ATS URL detection
	if sb, ok := sources.BoardFromURL(rawURL); ok {
		b := discovery.Board{
			ATS:     sb.ATS,
			Slug:    sb.Slug,
			Company: sb.Company,
			Config:  []byte(sb.Config),
		}
		if b.Company == "" {
			b.Company = formatSlug(b.Slug)
		}
		if s.boards != nil {
			if _, _, err := s.boards.ImportBoards(ctx, []discovery.Board{b}); err != nil {
				return discovery.Board{}, err
			}
		}
		return b, nil
	}

	// 2. Fetch page and detect embedded or linked boards
	resp, err := netguard.Get(ctx, s.client, rawURL, s.allowPrivate)
	if err != nil {
		return discovery.Board{}, errors.Join(ErrFetchFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return discovery.Board{}, ErrFetchFailed
	}

	body, err := netguard.ReadPrefix(resp.Body, maxPage)
	if err != nil {
		return discovery.Board{}, errors.Join(ErrFetchFailed, err)
	}

	detected := sources.DetectBoards(body)
	if len(detected) > 0 {
		sb := detected[0]
		b := discovery.Board{
			ATS:     sb.ATS,
			Slug:    sb.Slug,
			Company: sb.Company,
			Config:  []byte(sb.Config),
		}
		if b.Company == "" {
			b.Company = formatSlug(b.Slug)
		}
		if s.boards != nil {
			if _, _, err := s.boards.ImportBoards(ctx, []discovery.Board{b}); err != nil {
				return discovery.Board{}, err
			}
		}
		return b, nil
	}

	// 3. Check for Schema.org JobPostings on the career page itself
	if len(sources.JobPostings(body)) > 0 {
		u, err := url.Parse(rawURL)
		if err != nil {
			return discovery.Board{}, ErrInvalidURL
		}
		config, err := json.Marshal(map[string]string{"url": rawURL})
		if err != nil {
			return discovery.Board{}, err
		}
		b := discovery.Board{
			ATS:     "careers",
			Slug:    strings.TrimPrefix(u.Hostname(), "www."),
			Company: cleanHost(u.Hostname()),
			Config:  config,
		}
		if s.boards != nil {
			if _, _, err := s.boards.ImportBoards(ctx, []discovery.Board{b}); err != nil {
				return discovery.Board{}, err
			}
		}
		return b, nil
	}

	return discovery.Board{}, ErrUnsupportedBoard
}
