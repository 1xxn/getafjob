package discovery

import "time"

// Watch pass (ADR 0039): between full crawls a frequent pass reads where new postings show up first, so a new job
// reaches the users within minutes. Every board with IT jobs comes up at least every WatchEvery, busy boards in every
// pass, at most MaxWatchBoards per pass.
const (
	MinWatchInterval  = 5 * time.Minute
	WatchEvery        = time.Hour
	BusyFor           = 14 * 24 * time.Hour
	MaxWatchBoards    = 300
	WatchBudget       = 5 * time.Minute // reading the sources
	WatchDetailBudget = 3 * time.Minute // loading the details of new jobs
)
