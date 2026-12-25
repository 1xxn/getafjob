// Package preview shows visitors without an account which open jobs fit their CV. What they upload is kept for at most
// an hour, sealed with a token only their browser holds, and moves into the account they create in that time.
package preview

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
)

const (
	// TTL is how long a preview lives, counted from the upload.
	TTL = time.Hour
	// MaxFile is the largest file a visitor may upload; a CV is far smaller.
	MaxFile = 5 << 20
	// maxKept bounds the previews kept at a time, and with them the room they take.
	maxKept = 300
	// maxAtOnce is how many files are read or searches made at a time; whoever waits longer than patience hears that
	// it is busy.
	maxAtOnce = 2
	patience  = 10 * time.Second
	// batch is how many postings are compared at a time.
	batch = 200
	// examples are the postings shown.
	examples = 3
	// openFor is how long the number of open jobs is good for.
	openFor = 10 * time.Minute
)

var (
	// ErrGone reports a preview that ran out, was deleted or never existed.
	ErrGone = errors.New("preview: gone")
	// ErrBusy reports that too many people try it at once.
	ErrBusy = errors.New("preview: busy")
)

// Title is an open posting by its title.
type Title struct {
	ID    int64
	Title string
}

// Row is a stored preview; both parts are sealed.
type Row struct {
	State, File []byte
	Expires     time.Time
}

// Store keeps previews and reads the open postings.
type Store interface {
	// Add stores a preview unless as many as most are kept; false then.
	Add(ctx context.Context, id []byte, r Row, now time.Time, most int) (bool, error)
	State(ctx context.Context, id []byte, now time.Time) ([]byte, error) // ErrGone
	SetState(ctx context.Context, id, state []byte, now time.Time) error // ErrGone
	Get(ctx context.Context, id []byte, now time.Time) (Row, error)      // ErrGone
	Delete(ctx context.Context, id []byte) error
	DeleteOld(ctx context.Context, now time.Time) error
	OpenJobs(ctx context.Context) (int, error)
	OpenTitles(ctx context.Context) ([]Title, error)
	Jobs(ctx context.Context, ids []int64) ([]matching.Job, error)
}

// Reader reads a CV without storing it (cvimport.Importer).
type Reader interface {
	Read(ctx context.Context, mime string, data []byte) (cvimport.ParsedCV, error)
}

// Wish is what the visitor looks for.
type Wish struct {
	Titles []string
	Place  string
	Remote bool
}

// Example is a posting that fits.
type Example struct {
	Title, Company, Location string
	Remote                   bool
	Skills                   []string // of the visitor that it asks for
}

// View is what the page shows.
type View struct {
	Name     string // first name; empty: not found
	FullName string
	Email    string // in the CV
	Years    int
	Skills   []string
	Wish     Wish
	Fits     int
	Examples []Example
	Expires  time.Time
}

// state is the sealed part a page needs; the file stays apart, because it is large and rarely needed.
type state struct {
	View     View
	Criteria matching.Criteria
	File     string // its name
}

// File is an uploaded CV on its way into an account.
type File struct {
	Name string
	Data []byte
	Wish Wish
}

// Service makes and keeps previews.
type Service struct {
	store Store
	cvs   Reader
	emb   matching.Embedder // nil: rules alone
	slots chan struct{}
	now   func() time.Time

	mu     sync.Mutex
	open   int
	openAt time.Time
}

// NewService wires the preview; emb may be nil.
func NewService(store Store, cvs Reader, emb matching.Embedder) *Service {
	return &Service{store: store, cvs: cvs, emb: emb, slots: make(chan struct{}, maxAtOnce), now: time.Now}
}

// WithClock replaces the clock (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// openToken derives where a preview is kept and the box it is sealed in from the visitor's token.
func openToken(token string) (id []byte, box *crypto.Box, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != crypto.KeySize {
		return nil, nil, ErrGone
	}
	sum := sha256.Sum256(raw)
	box, err = crypto.NewBox(raw, "preview")
	return sum[:], box, err
}

// Wrap seals the visitor's token under another secret, the token of their invitation, so that the invitation alone
// opens the CV on any device. What is stored opens nothing: of both tokens only hashes are kept.
func Wrap(token, secret string) ([]byte, error) {
	b, err := crypto.NewBox([]byte(secret), "invitation-cv")
	if err != nil {
		return nil, err
	}
	return b.Seal("cv", []byte(token))
}

// Unwrap returns the token Wrap sealed; empty: none, or another secret.
func Unwrap(sealed []byte, secret string) string {
	if len(sealed) == 0 {
		return ""
	}
	b, err := crypto.NewBox([]byte(secret), "invitation-cv")
	if err != nil {
		return ""
	}
	token, err := b.Open("cv", sealed)
	if err != nil {
		return ""
	}
	return string(token)
}

// slot waits for its turn: reading a file and comparing postings cost far more than any other page.
func (s *Service) slot(ctx context.Context) (done func(), err error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ErrBusy
	}
}

// Create reads a CV, finds the jobs that fit and keeps both under a new token.
func (s *Service) Create(ctx context.Context, name string, data []byte) (token string, err error) {
	if len(data) > MaxFile {
		return "", profile.ErrFileTooLarge
	}
	mime, err := profile.Sniff(data)
	if err != nil {
		return "", err
	}
	done, err := s.slot(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	cv, err := s.cvs.Read(ctx, mime, data)
	if err != nil {
		return "", err
	}
	st := read(cv)
	st.File = profile.CleanName(name, mime)
	now := s.now()
	st.View.Expires = now.Add(TTL)
	if err := s.search(ctx, &st, now); err != nil {
		return "", err
	}
	raw := make([]byte, crypto.KeySize)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	token = base64.RawURLEncoding.EncodeToString(raw)
	id, box, err := openToken(token)
	if err != nil {
		return "", err
	}
	row := Row{Expires: st.View.Expires}
	if row.State, err = seal(box, st); err != nil {
		return "", err
	}
	if row.File, err = box.Seal("file", data); err != nil {
		return "", err
	}
	ok, err := s.store.Add(ctx, id, row, now, maxKept)
	if err == nil && !ok {
		err = ErrBusy
	}
	if err != nil {
		return "", err
	}
	return token, nil
}

func seal(box *crypto.Box, st state) ([]byte, error) {
	b, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	return box.Seal("state", b)
}

func unseal(box *crypto.Box, b []byte) (st state, err error) {
	raw, err := box.Open("state", b)
	if err != nil {
		return st, ErrGone
	}
	return st, json.Unmarshal(raw, &st)
}

// read takes from a CV what the search and the page need.
func read(cv cvimport.ParsedCV) state {
	p := cv.Profile
	c := matching.Criteria{Titles: cvimport.ProposeTitles(cv), Remote: true, Skills: p.Skills, YearsTotal: p.Work.YearsTotal}
	for _, l := range p.Languages {
		c.Languages = append(c.Languages, matching.Language{Name: l.Name, Level: l.Level})
	}
	if p.Personal.City != "" {
		c.Locations = []string{p.Personal.City}
	}
	if p.Personal.Country != "" {
		c.RemoteRegions = []string{p.Personal.Country}
	}
	years, _ := strconv.Atoi(strings.TrimRight(p.Work.YearsTotal, "+ ")) // left out when not a plain number
	return state{Criteria: c, View: View{Name: p.Personal.FirstName, FullName: strings.TrimSpace(p.Personal.FirstName + " " + p.Personal.LastName),
		Email: p.Personal.Email, Years: years, Skills: mostUsed(cv), Wish: Wish{Titles: c.Titles, Place: p.Personal.City, Remote: true}}}
}

// mostUsed are the skills with the most years behind them.
func mostUsed(cv cvimport.ParsedCV) []string {
	list := slices.Clone(cv.Skills)
	slices.SortStableFunc(list, func(a, b cvimport.Skill) int {
		return cmp.Or(cmp.Compare(b.Years, a.Years), cmp.Compare(len(b.Stations), len(a.Stations)))
	})
	var out []string
	for _, x := range list[:min(len(list), 3)] {
		out = append(out, x.Name)
	}
	return out
}

// search counts the jobs that fit and picks the best ones, no company twice.
func (s *Service) search(ctx context.Context, st *state, now time.Time) error {
	st.View.Fits, st.View.Examples = 0, nil
	if len(st.Criteria.Titles) == 0 {
		return nil // the page asks for one
	}
	m := matching.NewMatcher(st.Criteria, s.emb)
	titles, err := s.store.OpenTitles(ctx)
	if err != nil {
		return err
	}
	var ids []int64
	for _, t := range titles {
		if m.TitleFits(t.Title) {
			ids = append(ids, t.ID)
		}
	}
	type fit struct {
		score int
		job   matching.Job
	}
	var best []fit
	for part := range slices.Chunk(ids, batch) {
		jobs, err := s.store.Jobs(ctx, part)
		if err != nil {
			return err
		}
		for _, j := range jobs {
			r := m.EvaluatePrepared(matching.Prepare(j, s.emb), now)
			if r.Decision != matching.Match {
				continue
			}
			st.View.Fits++
			if i := slices.IndexFunc(best, func(b fit) bool { return strings.EqualFold(b.job.Company, j.Company) }); i >= 0 {
				if best[i].score < r.Score {
					best[i] = fit{r.Score, j}
				}
			} else {
				best = append(best, fit{r.Score, j})
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		slices.SortStableFunc(best, func(a, b fit) int { return cmp.Compare(b.score, a.score) })
		best = best[:min(len(best), 50)]
	}
	for _, b := range best[:min(len(best), examples)] {
		have := matching.SkillsFor(st.Criteria, b.job).Have
		st.View.Examples = append(st.View.Examples, Example{Title: b.job.Title, Company: b.job.Company, Location: b.job.Location,
			Remote: b.job.Workplace == "remote", Skills: have[:min(len(have), 3)]})
	}
	return nil
}

func (s *Service) load(ctx context.Context, token string) (id []byte, box *crypto.Box, st state, err error) {
	if id, box, err = openToken(token); err != nil {
		return nil, nil, st, err
	}
	b, err := s.store.State(ctx, id, s.now())
	if err != nil {
		return nil, nil, st, err
	}
	st, err = unseal(box, b)
	return id, box, st, err
}

// View returns what was found; ErrGone after its hour.
func (s *Service) View(ctx context.Context, token string) (View, error) {
	_, _, st, err := s.load(ctx, token)
	return st.View, err
}

// Search looks again with other titles or another place.
func (s *Service) Search(ctx context.Context, token string, w Wish) error {
	id, box, st, err := s.load(ctx, token)
	if err != nil {
		return err
	}
	done, err := s.slot(ctx)
	if err != nil {
		return err
	}
	defer done()
	w.Titles, w.Place = clean(w.Titles, 5), cut(w.Place)
	st.View.Wish = w
	st.Criteria.Titles, st.Criteria.Remote, st.Criteria.Locations = w.Titles, w.Remote, nil
	if w.Place != "" {
		st.Criteria.Locations = []string{w.Place}
	}
	now := s.now()
	if err := s.search(ctx, &st, now); err != nil {
		return err
	}
	b, err := seal(box, st)
	if err != nil {
		return err
	}
	return s.store.SetState(ctx, id, b, now)
}

// cut trims a typed value to a sensible length.
func cut(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	return strings.TrimSpace(string(r[:min(len(r), 80)]))
}

func clean(list []string, most int) []string {
	var out []string
	for _, x := range list {
		if x = cut(x); x != "" && len(out) < most && !slices.ContainsFunc(out, func(y string) bool { return strings.EqualFold(x, y) }) {
			out = append(out, x)
		}
	}
	return out
}

// Take returns the file for the account the visitor just created. Forget deletes it once it has arrived.
func (s *Service) Take(ctx context.Context, token string) (File, error) {
	id, box, err := openToken(token)
	if err != nil {
		return File{}, err
	}
	row, err := s.store.Get(ctx, id, s.now())
	if err != nil {
		return File{}, err
	}
	st, err := unseal(box, row.State)
	if err != nil {
		return File{}, err
	}
	data, err := box.Open("file", row.File)
	if err != nil {
		return File{}, ErrGone
	}
	return File{Name: st.File, Data: data, Wish: st.View.Wish}, nil
}

// Forget deletes a preview now.
func (s *Service) Forget(ctx context.Context, token string) error {
	id, _, err := openToken(token)
	if err != nil {
		return nil //nolint:nilerr // nothing kept under such a token
	}
	return s.store.Delete(ctx, id)
}

// Sweep deletes them every minute until ctx ends.
func (s *Service) Sweep(ctx context.Context, logger *slog.Logger) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.Clean(ctx); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "old previews not deleted", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Clean deletes the previews whose hour is over.
func (s *Service) Clean(ctx context.Context) error { return s.store.DeleteOld(ctx, s.now()) }

// OpenJobs is about how many jobs are open, for the start page; 0 when unknown.
func (s *Service) OpenJobs(ctx context.Context) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := s.now(); now.Sub(s.openAt) > openFor {
		if n, err := s.store.OpenJobs(ctx); err == nil {
			s.open, s.openAt = n, now
		}
	}
	return s.open
}
