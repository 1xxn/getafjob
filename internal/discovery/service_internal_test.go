package discovery

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

type named string

func (n named) Name() string                         { return string(n) }
func (n named) Fetch(context.Context) (Batch, error) { return Batch{}, nil }

// laned is a source with a lane of its own.
type laned struct {
	named
	lane string
}

func (l laned) Lane() string { return l.lane }

// A Workday board's requests go to its data center's lane, so data centers read side by side (#802).
func TestSiteGroupLane(t *testing.T) {
	for src, want := range map[Source]string{
		laned{"workday:cisco/External", "workday:wd5"}: "workday:wd5",
		laned{"workday:x/y", ""}:                       "workday",
		named("greenhouse:acme"):                       "greenhouse",
		named("careers:acme"):                          "careers:acme",
	} {
		if got := siteGroup(src); got != want {
			t.Errorf("siteGroup(%s) = %s, want %s", src.Name(), got, want)
		}
	}
}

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

// A site group that fills its slots does not hold up the others, and none runs more than SiteSlots at once; boards
// of own-host systems are groups of their own.
func TestBySite(t *testing.T) {
	groups := []string{"careers:a", "careers:b"}
	for range 3 * SiteSlots {
		groups = append(groups, "greenhouse")
	}
	groups = append(groups, "workable")
	for i := range groups {
		groups[i] = siteGroup(named(groups[i]))
	}
	if groups[0] == groups[1] {
		t.Fatalf("own-host boards share a group: %v", groups[:2])
	}
	release := make(chan struct{})
	others := make(chan string, 3)
	var mu sync.Mutex
	running, most := 0, 0
	s := &Service{parallelism: Parallelism}
	done := make(chan struct{})
	go func() {
		s.bySite(groups, func(i int) {
			if groups[i] != "greenhouse" {
				others <- groups[i]
				return
			}
			mu.Lock()
			running++
			most = max(most, running)
			mu.Unlock()
			<-release
			mu.Lock()
			running--
			mu.Unlock()
		})
		close(done)
	}()
	for range 3 { // while greenhouse waits
		<-others
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) { // its slots fill
		mu.Lock()
		full := running == SiteSlots
		mu.Unlock()
		if full || time.Now().After(deadline) {
			break
		}
	}
	time.Sleep(20 * time.Millisecond) // a fifth would start now if it could
	close(release)
	<-done
	if most != SiteSlots {
		t.Errorf("greenhouse ran %d at once, want %d", most, SiteSlots)
	}
}
