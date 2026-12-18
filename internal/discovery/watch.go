package discovery

import "time"

// Watch pass (ADR 0039): between full crawls a frequent pass reads where new postings show up first, so a new job
// reaches the users within minutes. Busy boards come first in every pass, the others at least every WatchEvery as
// far as the rest of the pass reaches, at most MaxWatchBoards per pass.
const (
	MinWatchInterval = 5 * time.Minute
	WatchEvery       = time.Hour
	BusyFor          = 14 * 24 * time.Hour
	MaxWatchBoards   = 300
	// MaxWatchPerSystem caps the boards of one system per pass: they share one site, read one request a second
	// (sources.HostGap) plus the answer, so 135 Personio boards ran past WatchBudget and took the others with them.
	MaxWatchPerSystem = 75
	WatchBudget       = 5 * time.Minute // starting to read the sources
	WatchGrace        = 3 * time.Minute // for the reads started to finish
	WatchDetailBudget = 3 * time.Minute // loading the details of new jobs
)

// BusyRows is how many of a pass's n boards busy boards may take: two thirds, so a third stays for the others
// (100 of 300 per pass, 600 an hour at the default interval).
func BusyRows(n int) int { return n - n/3 }
