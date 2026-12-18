package discovery

import "time"

// Watch pass (ADR 0039): between full crawls a frequent pass reads where new postings show up first, so a new job
// reaches the users within minutes. Boards come up longest unread first, those with a new job within BusyFor BusyLead
// ahead of their turn, and the others at least every WatchEvery as far as the pass reaches, at most MaxWatchBoards
// per pass. BusyFor was 14 days until nearly every board counted as busy and the lead meant nothing (#802).
const (
	MinWatchInterval = 5 * time.Minute
	WatchEvery       = time.Hour
	BusyFor          = 24 * time.Hour
	BusyLead         = 30 * time.Minute
	MaxWatchBoards   = 1200 // the lanes read side by side, each at most MaxWatchPerLane: 300 took a round of 3 hours (#804)
	// MaxWatchPerLane caps the boards of one lane per pass (a system, or a Workday data center): they share its request
	// gap (sources.HostGap) plus the answer, so 135 Personio boards ran past WatchBudget and took the others with them.
	MaxWatchPerLane   = 75
	WatchBudget       = 5 * time.Minute // starting to read the sources
	WatchGrace        = 3 * time.Minute // for the reads started to finish
	WatchDetailBudget = 3 * time.Minute // loading the details of new jobs
)
