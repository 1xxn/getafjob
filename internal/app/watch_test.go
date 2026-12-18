package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/matching"
)

// Consecutive passes ask LinkedIn for every search in turn.
func TestInTurn(t *testing.T) {
	list := []string{"a", "b", "c", "d", "e"}
	var seen []string
	for k := range uint64(2) {
		seen = append(seen, inTurn(list, 3, k)...)
	}
	if !slices.Equal(seen, []string{"a", "b", "c", "d", "e", "a"}) {
		t.Fatalf("two passes read %v", seen)
	}
	if got := inTurn(list[:2], 3, 7); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("short list: %v", got)
	}
}

// A pass reads the Bundesagentur's IT jobs of the last day, and LinkedIn's only when its search is on.
func TestWatchSearches(t *testing.T) {
	c := sources.NewClient(http.DefaultClient)
	terms := searchTerms{Queries: []string{"Go Developer", "SRE", "Data Engineer", "Platform Engineer"}}
	if got := names(watchSearches(c, terms, nil, 0)); got != "arbeitsagentur" {
		t.Fatalf("without portals: %s", got)
	}
	srcs := watchSearches(c, terms, []string{"linkedin"}, 1)
	ba, ok := srcs[0].(*sources.Arbeitsagentur)
	if !ok || ba.Days != 1 || len(ba.Fields) == 0 || len(ba.Queries) != 0 {
		t.Fatalf("Bundesagentur: %+v", srcs[0])
	}
	li, ok := srcs[1].(*sources.LinkedIn)
	if !ok || li.Days != 1 || li.MaxPages != 2 || !slices.Equal(li.Queries, []string{"Platform Engineer", "Go Developer", "SRE"}) {
		t.Fatalf("LinkedIn: %+v", srcs[1])
	}
}

// A board the pass's budget cut off or that had no turn (its lane busy or resting) counts as unread; a failed one,
// a bot check included, as read, keeping its validators.
func TestWatchStates(t *testing.T) {
	boards := map[string]discovery.Board{"greenhouse:a": {ID: 1}, "greenhouse:b": {ID: 2}, "greenhouse:c": {ID: 3},
		"workday:d/x": {ID: 4}, "workday:e/x": {ID: 5}, "workable:f": {ID: 6}}
	v := discovery.Validators{ETag: `"1"`}
	rep := discovery.Report{Errors: map[string]string{"greenhouse:b": "timeout", "greenhouse:c": "http_503",
		"workday:d/x": discovery.SitePaused, "workday:e/x": discovery.BotCheck, "workable:f": discovery.SiteBusy},
		Validators: map[string]discovery.Validators{"greenhouse:a": v},
		Outcomes:   map[string]discovery.SourceOutcome{"greenhouse:a": {New: 2}}}
	got := watchStates(boards, rep)
	want := []discovery.BoardState{{ID: 1, Validators: v, New: true}, {ID: 3, Error: "http_503"},
		{ID: 5, Error: discovery.BotCheck}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("states = %+v", got)
	}
}

type oneUser struct {
	id uuid.UUID
	c  matching.Criteria
}

func (o oneUser) Users(context.Context) ([]uuid.UUID, error) { return []uuid.UUID{o.id}, nil }

func (o oneUser) Criteria(context.Context, uuid.UUID) (matching.Criteria, error) { return o.c, nil }

type jobsAfter []matching.Job

func (js jobsAfter) OpenJobs(_ context.Context, after int64, _ int) ([]matching.Job, error) {
	var out []matching.Job
	for _, j := range js {
		if j.ID > after {
			out = append(out, j)
		}
	}
	return out, nil
}

type noResults struct{}

func (noResults) SaveMatches(context.Context, uuid.UUID, []matching.Result, time.Time) error {
	return nil
}

// After a watch pass only the new jobs are rated, and only a user with a new fitting job hears of it (ADR 0039).
func TestMatchNewJobs(t *testing.T) {
	u := uuid.New()
	now := time.Now()
	jobs := jobsAfter{{ID: 1, Title: "Go Developer", Posted: now}, {ID: 2, Title: "Sales Manager", Posted: now},
		{ID: 3, Title: "Go Developer", Location: "Berlin", Posted: now}}
	var heard []string
	w := &matchWorker{logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		svc: matching.NewService(oneUser{u, matching.Criteria{Titles: []string{"Go Developer"}}}, jobs, noResults{}),
		notify: func(_ context.Context, topic, event string, user uuid.UUID) {
			heard = append(heard, topic+" "+event+" "+user.String())
		},
		alert: func(_ context.Context, user uuid.UUID, after int64) {
			heard = append(heard, fmt.Sprintf("alert %s after %d", user, after))
		}}
	if err := w.Work(t.Context(), &river.Job[MatchArgs]{Args: MatchArgs{AfterJob: 2}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(heard, []string{"matches new " + u.String(), "alert " + u.String() + " after 2"}) {
		t.Fatalf("heard %v", heard)
	}
	heard = nil
	if err := w.Work(t.Context(), &river.Job[MatchArgs]{Args: MatchArgs{AfterJob: 3}}); err != nil || len(heard) != 0 {
		t.Fatalf("no new job: heard %v, %v", heard, err)
	}
	// After a crawl everything is rated again, and the jobs it added are announced.
	if err := w.Work(t.Context(), &river.Job[MatchArgs]{Args: MatchArgs{NewAfter: 1}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(heard, []string{"matches rated " + uuid.Nil.String(), "alert " + u.String() + " after 1"}) {
		t.Fatalf("after a crawl: heard %v", heard)
	}
}
