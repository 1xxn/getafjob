package sources

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

// Temporary comparison of the old and the new Workday read against live sites; not committed.
func TestZZShadow(t *testing.T) {
	list := os.Getenv("SHADOW")
	if list == "" {
		t.Skip()
	}
	c := NewClient(&http.Client{Timeout: 60 * time.Second}).WithHostGap(time.Second)
	ctx := context.Background()
	for _, line := range strings.Split(strings.TrimSpace(list), ";") {
		f := strings.Split(line, "|")
		w := &Workday{c: c, host: f[0], tenant: f[1], site: f[2], company: f[1]}
		first, err := w.page(ctx, nil, 0)
		if err != nil {
			fmt.Println(f[1], "ERR", err)
			continue
		}
		old, complete, err := w.all(ctx, nil, first, nil, map[string]bool{}, workdayMax)
		if err != nil {
			fmt.Println(f[1], "ERR old", err)
			continue
		}
		nb, err := w.Fetch(ctx)
		if err != nil {
			fmt.Println(f[1], "ERR new", err)
			continue
		}
		_, filtered := workdayFilters(first)
		newIDs := map[string]bool{}
		for _, p := range nb.Postings {
			newIDs[p.ExternalID] = true
		}
		oldIDs := map[string]bool{}
		var missing, missingIT []string
		kept, keptIT := 0, 0
		for _, p := range old {
			oldIDs[p.ExternalID] = true
			if !discovery.InDACH(p) {
				continue
			}
			kept++
			it := discovery.IsITJob(p)
			if it {
				keptIT++
			}
			if !newIDs[p.ExternalID] {
				missing = append(missing, p.Location)
				if it {
					missingIT = append(missingIT, p.Title+" @ "+p.Location)
				}
			}
		}
		extra, extraIT := 0, 0
		for _, p := range nb.Postings {
			if !oldIDs[p.ExternalID] {
				extra++
				if discovery.IsITJob(p) {
					extraIT++
				}
			}
		}
		fmt.Printf("%s total=%d facets=%v oldListed=%d oldComplete=%v oldKept=%d (IT %d) new=%d newComplete=%v dropped=%d (IT %d) added=%d (IT %d)\n",
			f[1], first.Total, filtered, len(old), complete, kept, keptIT, len(nb.Postings), nb.Complete, len(missing),
			len(missingIT), extra, extraIT)
		if len(missing) > 0 {
			fmt.Println("   dropped locations:", strings.Join(uniq(missing, 12), " | "))
		}
		if len(missingIT) > 0 {
			fmt.Println("   dropped IT:", strings.Join(uniq(missingIT, 12), " | "))
		}
	}
}

func uniq(in []string, n int) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] && len(out) < n {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
