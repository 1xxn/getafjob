package web

import (
	"context"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The parts of the list of applications.
const (
	groupYou     = "you"     // something waits for the user
	groupTalk    = "talk"    // an interview with a date
	groupWaiting = "waiting" // the company has it
	groupHand    = "hand"    // the user can send it by hand
	groupWork    = "work"    // planned or in progress
	groupOver    = "over"
)

var groups = []string{groupYou, groupTalk, groupHand, groupWork, groupWaiting, groupOver}

// stand is what the status of an application depends on.
type stand struct {
	State     application.State
	Reason    string // of the last stop
	Review    bool   // waits for the user to look at it and send it
	Approved  bool   // the user said yes: it goes out as soon as a browser is free
	RetryAt   *time.Time
	Paused    bool // planned, but held back by the user (earlier versions)
	Device    bool // queued, but goes out from the user's computer, which is off
	NoPlace   bool // queued, but the plan has no place left
	Interview *time.Time
}

func (s stand) stop() application.Stop {
	stop := application.StopOf(s.Reason)
	if s.State == application.Failed && stop == application.StopNone {
		return application.StopForm
	}
	return stop
}

// status says where an application stands: its part of the list and its key ("apps.is.<key>"). It is the only place
// that turns states and stops into words; what waits for the user follows application.NavCounts, and invitations and
// offers with it.
func (s stand) status() (group, key string) {
	switch s.State {
	case application.Queued:
		if s.Paused {
			return groupWork, "held"
		}
		if s.NoPlace {
			return groupWork, "waits_plan"
		}
		if s.Device {
			return groupWork, "waits_device"
		}
		if s.Approved {
			return groupWork, "sending"
		}
		return groupWork, "planned"
	case application.Running:
		if s.Approved {
			return groupWork, "sending"
		}
		return groupWork, "running"
	case application.Submitting:
		return groupWork, "submitting"
	case application.SubmitUnknown:
		return groupYou, "unclear"
	case application.Submitted, application.Confirmed:
		return groupWaiting, string(s.State)
	case application.Interview:
		if s.Interview != nil && s.Interview.Before(time.Now().Add(-time.Hour)) {
			return groupWaiting, "interview_over"
		}
		if s.Interview != nil {
			return groupTalk, "interview"
		}
		return groupYou, "interview"
	case application.Offer:
		return groupYou, "offer"
	case application.Rejected, application.Withdrawn, application.Skipped:
		return groupOver, string(s.State)
	case application.NeedsInput, application.Parked, application.Failed:
		return s.stopped()
	default: // saved jobs belong to the jobs
		return "", ""
	}
}

func (s stand) stopped() (group, key string) {
	switch stop := s.stop(); {
	case s.Review:
		return groupYou, "review"
	case s.State == application.NeedsInput:
		return groupYou, "waiting"
	case s.RetryAt != nil:
		return groupWork, "retry"
	case stop == application.StopAnswers:
		return groupYou, "answers"
	case stop == application.StopCheck:
		return groupYou, "check"
	case stop == application.StopAccount:
		return groupYou, "account"
	case stop == application.StopUser:
		return groupOver, "stopped"
	case stop == application.StopGuard:
		return groupOver, "left_out"
	case stop == application.StopExternal, stop == application.StopDevice:
		return groupHand, "by_hand"
	default:
		return groupHand, "unfinished"
	}
}

// words is the status as the user reads it.
func (s stand) words(ctx context.Context) string {
	_, key := s.status()
	switch {
	case key == "retry":
		return T(ctx, "apps.is.retry", "when", views.Clock(ctx, *s.RetryAt))
	case key == "interview" && s.Interview != nil:
		return T(ctx, "apps.is.interview_at", "when", views.DateTime(ctx, *s.Interview))
	case key == "left_out":
		return T(ctx, "apps.is.left_out", "why", s.why(ctx))
	case key == "unfinished", key == "by_hand":
		return s.why(ctx)
	}
	return T(ctx, "apps.is."+key)
}

// why says in one sentence why an application stopped, "" when the status says it all. The raw reason is internal.
func (s stand) why(ctx context.Context) string {
	r := strings.ToLower(s.Reason)
	key := ""
	switch s.stop() {
	case application.StopTechnical:
		key = "technical"
		if strings.HasPrefix(r, "open the posting") {
			key = "unreachable"
		}
	case application.StopForm:
		key = "form"
	case application.StopRefused:
		key = "refused"
	case application.StopExternal:
		key = "external"
		if strings.Contains(r, "by email") {
			key = "mail"
		}
	case application.StopDevice:
		key = "device"
	case application.StopGuard:
		switch r {
		case strings.ToLower(application.ErrDuplicate.Error()):
			key = "duplicate"
		case strings.ToLower(application.ErrCompanyWindow.Error()):
			key = "company"
		case strings.ToLower(application.ErrClosed.Error()):
			key = "closed"
		default:
			key = "excluded"
		}
	default:
		return ""
	}
	return T(ctx, "apps.why."+key)
}

// T is views.T: the catalog text in the reader's locale.
func T(ctx context.Context, key string, params ...any) string { return views.T(ctx, key, params...) }

// moves are the steps the user reports themselves once an application is out, with the event of each.
var moves = []struct {
	Key string
	Ev  application.Event
}{
	{"interview", application.EvInterview}, {"offer", application.EvOffer}, {"rejected", application.EvReject},
	{"withdrawn", application.EvWithdraw}, {"submitted", application.EvSubmitted},
}

// movesFrom lists what may be reported for a state; the state machine decides.
func movesFrom(st application.State) []string {
	switch st {
	case application.Submitted, application.Confirmed, application.Interview, application.Offer, application.Rejected, application.Withdrawn:
	default:
		return nil
	}
	var out []string
	for _, m := range moves {
		if to, err := application.Next(st, m.Ev); err == nil && to != st {
			out = append(out, m.Key)
		}
	}
	return out
}
