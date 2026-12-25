package wishes

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/jobkind"
)

// Errors of the service.
var (
	ErrNotFound = errors.New("no such wish")
	ErrUndone   = errors.New("the wish is undone already")
)

// Entry is a sentence the user said and what came of it.
type Entry struct {
	ID      uuid.UUID `json:"-"`
	Said    string    `json:"said"`
	Done    []Change  `json:"done,omitempty"`    // what changed something
	Already []Change  `json:"already,omitempty"` // understood, but it was so before
	Unknown []string  `json:"unknown,omitempty"`
	Before  Look      `json:"before"`
	At      time.Time `json:"-"`
	Undone  bool      `json:"-"`
}

// Stored is an entry sealed with the user's key.
type Stored struct {
	ID     uuid.UUID
	Sealed []byte
	At     time.Time
	Undone *time.Time
}

// Store keeps what was said per user (row-level security).
type Store interface {
	Add(ctx context.Context, userID uuid.UUID, s Stored) error
	List(ctx context.Context, userID uuid.UUID, limit int) ([]Stored, error)
	Get(ctx context.Context, userID, id uuid.UUID) (Stored, error) // ErrNotFound
	Undo(ctx context.Context, userID, id uuid.UUID, at time.Time) (bool, error)
}

// Looks reads and writes what the agent looks for. Save gets the look before and after, so that it writes only what
// changed, and starts what follows from it (rating, planning).
type Looks interface {
	Look(ctx context.Context, userID uuid.UUID) (Look, error)
	SaveLook(ctx context.Context, userID uuid.UUID, before, after Look) error
}

// Sealer encrypts with the user's own key.
type Sealer interface {
	Seal(ctx context.Context, userID uuid.UUID, purpose string, plaintext []byte) ([]byte, error)
	Open(ctx context.Context, userID uuid.UUID, purpose string, ciphertext []byte) ([]byte, error)
}

// Service carries out wishes.
type Service struct {
	store  Store
	looks  Looks
	sealer Sealer
	now    func() time.Time
}

// NewService returns the service.
func NewService(store Store, looks Looks, sealer Sealer) *Service {
	return &Service{store: store, looks: looks, sealer: sealer, now: time.Now}
}

func purpose(id uuid.UUID) string { return "wish:" + id.String() }

// Tell carries out a sentence at once and remembers it. An entry without Done changed nothing and is not stored.
// The location is the user's time zone.
func (s *Service) Tell(ctx context.Context, userID uuid.UUID, said string, loc *time.Location) (Entry, error) {
	now := s.now()
	res := Parse(said, Options{Now: now.In(loc)})
	before, err := s.looks.Look(ctx, userID)
	if err != nil {
		return Entry{}, err
	}
	after, done := Apply(before, res.Changes)
	e := Entry{Said: said, Done: done, Unknown: res.Unknown, Before: before, At: now}
	for _, c := range res.Changes {
		if !slices.Contains(done, c) {
			e.Already = append(e.Already, c)
		}
	}
	if len(done) == 0 {
		return e, nil
	}
	if err := s.looks.SaveLook(ctx, userID, before, after); err != nil {
		return Entry{}, err
	}
	if e.ID, err = uuid.NewV7(); err != nil {
		return Entry{}, err
	}
	plain, err := json.Marshal(e)
	if err != nil {
		return Entry{}, err
	}
	sealed, err := s.sealer.Seal(ctx, userID, purpose(e.ID), plain)
	if err != nil {
		return Entry{}, err
	}
	return e, s.store.Add(ctx, userID, Stored{ID: e.ID, Sealed: sealed, At: now})
}

func (s *Service) open(ctx context.Context, userID uuid.UUID, st Stored) (Entry, error) {
	plain, err := s.sealer.Open(ctx, userID, purpose(st.ID), st.Sealed)
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	if err := json.Unmarshal(plain, &e); err != nil {
		return Entry{}, err
	}
	e.ID, e.At, e.Undone = st.ID, st.At, st.Undone != nil
	return e, nil
}

// List returns the last wishes, newest first.
func (s *Service) List(ctx context.Context, userID uuid.UUID, limit int) ([]Entry, error) {
	stored, err := s.store.List(ctx, userID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(stored))
	for _, st := range stored {
		e, err := s.open(ctx, userID, st)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// Undo puts back what a wish changed. What the user changed elsewhere since then stays.
func (s *Service) Undo(ctx context.Context, userID, id uuid.UUID) error {
	st, err := s.store.Get(ctx, userID, id)
	if err != nil {
		return err
	}
	if st.Undone != nil {
		return ErrUndone
	}
	e, err := s.open(ctx, userID, st)
	if err != nil {
		return err
	}
	now, err := s.looks.Look(ctx, userID)
	if err != nil {
		return err
	}
	if err := s.looks.SaveLook(ctx, userID, now, revert(now, e)); err != nil {
		return err
	}
	ok, err := s.store.Undo(ctx, userID, id, s.now())
	if err == nil && !ok {
		return ErrUndone
	}
	return err
}

// revert undoes the changes of an entry in today's look: list entries it added go, those it took away come back, single
// values return to what they were.
func revert(now Look, e Entry) Look {
	after, _ := Apply(e.Before, e.Done)
	out := now.clone()
	for _, f := range []Field{Titles, Places, Regions, NotTitles, NotCompanies} {
		*out.list(f) = back(*out.list(f), *e.Before.list(f), *after.list(f), func(a, b string) bool { return fold(a) == fold(b) })
	}
	out.NotKinds = back(out.NotKinds, e.Before.NotKinds, after.NotKinds, func(a, b jobkind.Kind) bool { return a == b })
	for _, c := range e.Done {
		switch c.Field {
		case Remote:
			out.Remote = e.Before.Remote
		case OfficeDays:
			out.OfficeDays = e.Before.OfficeDays
		case Travel:
			out.Travel = e.Before.Travel
		case MinSalary:
			out.MinSalary = e.Before.MinSalary
		case Language:
			out.Language = e.Before.Language
		case Contract:
			out.Contract = e.Before.Contract
		case Time:
			out.Time = e.Before.Time
		case Strict:
			out.Strict = e.Before.Strict
		case PerDay:
			out.PerDay = e.Before.PerDay
		case Paused:
			out.Paused, out.PausedUntil = e.Before.Paused, e.Before.PausedUntil
		default:
		}
	}
	return out
}

func back[T any](now, before, after []T, eq func(a, b T) bool) []T {
	has := func(l []T, x T) bool { return slices.ContainsFunc(l, func(y T) bool { return eq(x, y) }) }
	var out []T
	for _, x := range before { // keeps the order the user knows
		if has(now, x) || !has(after, x) {
			out = append(out, x)
		}
	}
	for _, x := range now {
		if !has(out, x) && (has(before, x) || !has(after, x)) {
			out = append(out, x)
		}
	}
	return out
}
