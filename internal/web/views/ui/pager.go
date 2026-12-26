package ui

import (
	"net/url"
	"slices"

	"github.com/a-h/templ"
)

func (p PagerProps) link(href string) templ.Attributes {
	if p.Link == nil {
		return nil
	}
	return p.Link(href)
}

// pageNumbers are the pages to link: the first, the last and the ones around the current; 0 stands for a gap. It is
// always the same number of places, so the arrows do not move while someone goes on.
func pageNumbers(page, pages int) []int {
	const places = 7
	if pages <= places {
		out := make([]int, pages)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	switch {
	case page <= 4:
		return []int{1, 2, 3, 4, 5, 0, pages}
	case page > pages-4:
		return []int{1, 0, pages - 4, pages - 3, pages - 2, pages - 1, pages}
	}
	return []int{1, 0, page - 1, page, page + 1, 0, pages}
}

// pageChoices are the pages a select offers: all of a short list; of a long one the near ones and every tenth part of it.
func pageChoices(page, pages int) []int {
	const near, all = 10, 60
	var out []int
	for n := 1; n <= pages; n++ {
		if pages <= all || n == 1 || n == pages || n >= page-near && n <= page+near || n%max(pages/20, 1) == 0 {
			out = append(out, n)
		}
	}
	return out
}

// formOf splits an address into the action of a form and its fields (Value: name, Label: value).
func formOf(href string) (action string, fields []Option) {
	u, err := url.Parse(href)
	if err != nil {
		return href, nil
	}
	q := u.Query()
	names := make([]string, 0, len(q))
	for name := range q {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		for _, v := range q[name] {
			fields = append(fields, Option{Value: name, Label: v})
		}
	}
	return u.Path, fields
}
