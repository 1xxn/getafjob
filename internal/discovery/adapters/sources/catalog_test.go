package sources_test

import (
	"testing"

	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
)

func TestCatalogIsValid(t *testing.T) {
	boards, err := sources.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	c := sources.NewClient(nil)
	seen := map[string]bool{}
	for _, b := range boards {
		if _, err := sources.FromBoard(c, b); err != nil {
			t.Error(err)
		}
		if b.Company == "" {
			t.Errorf("%s %s: no company name", b.ATS, b.Slug)
		}
		key := b.ATS + ":" + b.Slug
		if seen[key] {
			t.Errorf("duplicate %s", key)
		}
		seen[key] = true
	}
}
