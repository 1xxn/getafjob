package ui

import (
	"slices"
	"testing"
)

func TestPageNumbers(t *testing.T) {
	for _, c := range []struct {
		page, pages int
		want        []int
	}{{1, 3, []int{1, 2, 3}}, {3, 8, []int{1, 2, 3, 4, 5, 0, 8}}, {5, 9, []int{1, 0, 4, 5, 6, 0, 9}}, {8, 8, []int{1, 0, 4, 5, 6, 7, 8}}} {
		if got := pageNumbers(c.page, c.pages); !slices.Equal(got, c.want) {
			t.Errorf("page %d of %d: %v, want %v", c.page, c.pages, got, c.want)
		}
	}
	if got := pageChoices(300, 685); len(got) > 50 || !slices.Contains(got, 300) || got[0] != 1 || got[len(got)-1] != 685 {
		t.Errorf("choices of a long list: %v", got)
	}
	if got := pageChoices(3, 8); len(got) != 8 {
		t.Errorf("choices of a short list: %v", got)
	}
}
