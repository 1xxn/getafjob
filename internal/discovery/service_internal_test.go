package discovery

import (
	"context"
	"slices"
	"testing"
)

type named string

func (n named) Name() string                         { return string(n) }
func (n named) Fetch(context.Context) (Batch, error) { return Batch{}, nil }

// Sources take turns and each gives its newest postings first (#706).
func TestDetailOrder(t *testing.T) {
	ba, meta := named("arbeitsagentur"), named("sitemap:meta")
	items := []item{
		{src: ba, p: Posting{ExternalID: "ba-old", Posted: "2026-11-01"}},
		{src: ba, p: Posting{ExternalID: "ba-new", Posted: "2026-12-03"}},
		{src: ba, p: Posting{ExternalID: "ba-undated"}},
		{src: meta, p: Posting{ExternalID: "meta-1", Posted: "2026-12-01"}},
		{src: ba, p: Posting{ExternalID: "ba-mid", Posted: "2026-11-20"}},
	}
	var got []string
	for _, i := range detailOrder(items, []int{0, 1, 2, 3, 4}) {
		got = append(got, items[i].p.ExternalID)
	}
	if want := []string{"ba-new", "meta-1", "ba-mid", "ba-old", "ba-undated"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}
