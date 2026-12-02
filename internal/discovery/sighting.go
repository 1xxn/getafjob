package discovery

import (
	"context"
	"time"
)

// Coverage (ADR 0038, #674): every job the user adds by its link is a report of a job found elsewhere. It tells
// whether getafjob knew the job before and which channel should have found it, so every miss names the gap.

// Channel is where a posting lives online: the kind of source that should have found it.
type Channel string

// Channels.
const (
	ChannelPortal   Channel = "portal"    // a job portal such as LinkedIn, XING or StepStone (#675)
	ChannelATS      Channel = "ats"       // a system getafjob reads (#676, #677)
	ChannelATSOther Channel = "ats_other" // a system getafjob cannot read yet (#678)
	ChannelPublic   Channel = "public"    // a public job board (#679)
	ChannelCareers  Channel = "careers"   // a company's own careers page (#680)
)

// Channels lists the channels in the order the admin area shows them.
var Channels = []Channel{ChannelPortal, ChannelATS, ChannelATSOther, ChannelPublic, ChannelCareers}

// Outcome is what a report found.
type Outcome string

// Outcomes.
const (
	OutcomeKnown      Outcome = "known"      // in the index and in the user's list
	OutcomeHidden     Outcome = "hidden"     // in the index, but not in the user's list (filtered or a poor fit)
	OutcomeNew        Outcome = "new"        // not in the index before the report
	OutcomeUnreadable Outcome = "unreadable" // the page held no job getafjob could read
)

// Sighting is one job found elsewhere. It names no user: coverage is a fact about the sources.
type Sighting struct {
	URL     string
	Host    string
	Channel Channel
	Outcome Outcome
	JobID   int64 // 0 when the page could not be read
	At      time.Time
}

// ChannelCoverage counts the reports of one channel; Missed are the ones getafjob did not know or could not read,
// MissedHosts the hosts behind them, most frequent first.
type ChannelCoverage struct {
	Channel     Channel
	Reports     int
	Missed      int
	MissedHosts []string
}

// Coverage sums the reports since a point in time.
type Coverage struct {
	Reports, Known, Hidden, New, Unreadable int
	Channels                                []ChannelCoverage
}

// Indexed is the share of readable reports the index held before, in percent; -1 without readable reports.
func (c Coverage) Indexed() int {
	return percent(c.Known+c.Hidden, c.Known+c.Hidden+c.New)
}

// Listed is the share of readable reports that were in the user's list, in percent; -1 without readable reports.
func (c Coverage) Listed() int {
	return percent(c.Known, c.Known+c.Hidden+c.New)
}

func percent(part, all int) int {
	if all == 0 {
		return -1
	}
	return (part*100 + all/2) / all
}

// CoverageStore keeps the reports.
type CoverageStore interface {
	RecordSighting(ctx context.Context, r Sighting) error
	// Coverage counts the reports since since, with up to hosts missed hosts per channel.
	Coverage(ctx context.Context, since time.Time, hosts int) (Coverage, error)
}
