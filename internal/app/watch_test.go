package app

import (
	"net/http"
	"slices"
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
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

// A board the pass's budget cut off counts as unread; a failed one as read, keeping its validators.
func TestWatchStates(t *testing.T) {
	boards := map[string]discovery.Board{"greenhouse:a": {ID: 1}, "greenhouse:b": {ID: 2}, "greenhouse:c": {ID: 3}}
	v := discovery.Validators{ETag: `"1"`}
	rep := discovery.Report{Errors: map[string]string{"greenhouse:b": "timeout", "greenhouse:c": "http_503"},
		Validators: map[string]discovery.Validators{"greenhouse:a": v},
		Outcomes:   map[string]discovery.SourceOutcome{"greenhouse:a": {New: 2}}}
	got := watchStates(boards, rep)
	want := []discovery.BoardState{{ID: 1, Validators: v, New: true}, {ID: 3, Error: "http_503"}}
	if !slices.Equal(got, want) {
		t.Fatalf("states = %+v", got)
	}
}
