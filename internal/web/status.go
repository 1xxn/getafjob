package web

import (
	"context"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// Phases of an application: the filters of the list, in their order.
const (
	phaseNeeds      = "needs_you"
	phaseWorking    = "working"
	phaseSent       = "sent"
	phaseInterview  = "interview"
	phaseOffer      = "offer"
	phaseUnfinished = "unfinished"
	phaseClosed     = "closed"
)

var phases = []string{phaseNeeds, phaseWorking, phaseSent, phaseInterview, phaseOffer, phaseUnfinished, phaseClosed}

// stand is what the status of an application depends on.
type stand struct {
	State   application.State
	Reason  string // of the last stop
	Review  bool   // waits for the user to look at it and send it
	RetryAt *time.Time
	Paused  bool // planned, but held back by the user (earlier versions)
}

func (s stand) stop() application.Stop {
	stop := application.StopOf(s.Reason)
	if s.State == application.Failed && stop == application.StopNone {
		return application.StopForm
	}
	return stop
}

// status says where an application stands: its phase, its key ("apps.is.<key>") and its color. It is the only place
// that turns states and stops into words; "Needs you" follows application.NavCounts, so the badge and the lists agree.
func (s stand) status() (phase, key string, tone ui.Tone) {
	switch s.State {
	case application.Queued:
		if s.Paused {
			return phaseWorking, "held", ui.Neutral
		}
		return phaseWorking, "planned", ui.Neutral
	case application.Running, application.Submitting:
		return phaseWorking, string(s.State), ui.Accent
	case application.SubmitUnknown:
		return phaseNeeds, "unclear", ui.Warning
	case application.Submitted, application.Confirmed:
		return phaseSent, string(s.State), ui.Success
	case application.Interview:
		return phaseInterview, "interview", ui.Success
	case application.Offer:
		return phaseOffer, "offer", ui.Success
	case application.Rejected, application.Withdrawn, application.Skipped:
		return phaseClosed, string(s.State), ui.Neutral
	case application.NeedsInput, application.Parked, application.Failed:
		return s.stopped()
	default: // saved jobs belong to Jobs
		return "", "", ui.Neutral
	}
}

func (s stand) stopped() (phase, key string, tone ui.Tone) {
	switch stop := s.stop(); {
	case s.Review:
		return phaseNeeds, "review", ui.Warning
	case s.State == application.NeedsInput:
		return phaseNeeds, "waiting", ui.Warning
	case s.RetryAt != nil:
		return phaseWorking, "retry", ui.Neutral
	case stop == application.StopAnswers:
		return phaseNeeds, "answers", ui.Warning
	case stop == application.StopCheck:
		return phaseNeeds, "check", ui.Warning
	case stop == application.StopUser:
		return phaseClosed, "stopped", ui.Neutral
	case stop == application.StopGuard:
		return phaseClosed, "left_out", ui.Neutral
	case stop == application.StopExternal:
		return phaseUnfinished, "by_hand", ui.Neutral
	default:
		return phaseUnfinished, "unfinished", ui.Neutral
	}
}

// words is the status as the user reads it.
func (s stand) words(ctx context.Context) string {
	_, key, _ := s.status()
	if key == "retry" {
		return T(ctx, "apps.is.retry", "when", views.Clock(ctx, *s.RetryAt))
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
