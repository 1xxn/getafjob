// Package application drives applications through their states: every transition is an event, the submit
// register makes a second submission impossible (ADR 0014), and guards run before every application.
package application

import (
	"errors"
	"fmt"
	"time"
)

// State of an application.
type State string

// States.
const (
	Discovered    State = "discovered"
	Matched       State = "matched"
	Queued        State = "queued"
	Running       State = "running"
	NeedsInput    State = "needs_input"
	Submitting    State = "submitting"
	Submitted     State = "submitted"
	Confirmed     State = "confirmed"
	Interview     State = "interview"
	Rejected      State = "rejected"
	Offer         State = "offer"
	Withdrawn     State = "withdrawn"
	Skipped       State = "skipped"
	Parked        State = "parked"
	Failed        State = "failed"
	SubmitUnknown State = "submit_unknown"
)

// Event moves an application from one state to another.
type Event string

// Events.
const (
	EvMatch       Event = "match"
	EvQueue       Event = "queue"
	EvStart       Event = "start"
	EvAsk         Event = "ask"    // the run needs the user (question, CAPTCHA, code)
	EvAnswer      Event = "answer" // the user answered, the run continues
	EvBeginSubmit Event = "begin_submit"
	EvSubmitted   Event = "submitted" // the submit click had an effect
	EvConfirm     Event = "confirm"   // confirmation page or mail
	EvInterview   Event = "interview"
	EvReject      Event = "reject"
	EvOffer       Event = "offer"
	EvWithdraw    Event = "withdraw"
	EvSkip        Event = "skip"
	EvPark        Event = "park" // stopped for a human look (no effect, unknown field, guard)
	EvFail        Event = "fail"
	EvUnskip      Event = "unskip"  // the user takes back that they did not want a job: it is in the list again
	EvRequeue     Event = "requeue" // a parked or failed application is tried again by the user's decision
	EvCrash       Event = "crash"   // the run died while submitting
	EvReconciled  Event = "reconciled"
	EvNotSent     Event = "not_sent" // reconciliation found no submission; a human decides what follows
	EvUnplan      Event = "unplan"   // the autopilot takes a planned application back before it started (Store.PutBackPlanned)
	EvSooner      Event = "sooner"   // the user does not want to wait for the planned time
	EvPostpone    Event = "postpone" // the run cannot go on (no place in the plan, the server restarts): queued again
	EvBounced     Event = "bounced"  // the form refused the submit (invalid fields, a code): nothing was sent, the run goes on
)

// transitions is the complete state machine; anything not listed is refused.
var transitions = map[State]map[Event]State{
	Discovered: {EvMatch: Matched, EvSkip: Skipped},
	Matched:    {EvQueue: Queued, EvSkip: Skipped, EvPark: Parked, EvSubmitted: Submitted},
	Queued:     {EvStart: Running, EvSkip: Skipped, EvPark: Parked, EvUnplan: Matched, EvSooner: Queued},
	Running: {EvAsk: NeedsInput, EvBeginSubmit: Submitting, EvPark: Parked, EvFail: Failed, EvSkip: Skipped,
		EvPostpone: Queued, EvSubmitted: Submitted}, // EvSubmitted only for flows whose last step is not ours (e.g. a portal)
	NeedsInput: {EvAnswer: Running, EvRequeue: Queued, EvPark: Parked, EvSkip: Skipped, EvFail: Failed, EvSubmitted: Submitted},
	Submitting: {EvSubmitted: Submitted, EvCrash: SubmitUnknown, EvPark: Parked, EvFail: SubmitUnknown,
		EvBounced: Running},
	Submitted:     {EvConfirm: Confirmed, EvReject: Rejected, EvInterview: Interview, EvOffer: Offer, EvWithdraw: Withdrawn},
	Confirmed:     {EvInterview: Interview, EvReject: Rejected, EvOffer: Offer, EvWithdraw: Withdrawn, EvSubmitted: Submitted},
	Interview:     {EvReject: Rejected, EvOffer: Offer, EvWithdraw: Withdrawn, EvInterview: Interview, EvSubmitted: Submitted},
	Offer:         {EvWithdraw: Withdrawn, EvReject: Rejected, EvInterview: Interview},
	Rejected:      {EvInterview: Interview, EvWithdraw: Withdrawn, EvSubmitted: Submitted},
	Withdrawn:     {EvSubmitted: Submitted, EvInterview: Interview},
	Parked:        {EvRequeue: Queued, EvSkip: Skipped, EvSubmitted: Submitted},
	Failed:        {EvRequeue: Queued, EvSkip: Skipped, EvSubmitted: Submitted},
	Skipped:       {EvRequeue: Queued, EvUnskip: Matched}, // the user wants the job after all
	SubmitUnknown: {EvReconciled: Submitted, EvNotSent: Parked, EvConfirm: Confirmed},
}

// ErrTransition reports an event that the current state does not allow.
var ErrTransition = errors.New("transition not allowed")

// Next returns the state an event leads to.
func Next(from State, ev Event) (State, error) {
	if to, ok := transitions[from][ev]; ok {
		return to, nil
	}
	return "", fmt.Errorf("%w: %s on %s", ErrTransition, ev, from)
}

// Sent reports states in which an application may have reached the employer: it must never be sent again.
func (s State) Sent() bool {
	switch s {
	case Submitting, Submitted, Confirmed, Interview, Rejected, Offer, Withdrawn, SubmitUnknown:
		return true
	default:
		return false
	}
}

// Open reports states in which an application is still on its way (queued or in a run).
func (s State) Open() bool {
	switch s {
	case Queued, Running, NeedsInput:
		return true
	default:
		return false
	}
}

// InRun reports states that belong to an active run (the runner holds the browser).
func (s State) InRun() bool { return s == Running || s == NeedsInput }

// Guard results: why an application may not start.
var (
	ErrExcluded      = errors.New("excluded by the user's filters")
	ErrDuplicate     = errors.New("the same job is already applied for through another source")
	ErrCompanyWindow = errors.New("too many applications to this company in the window")
	ErrClosed        = errors.New("the posting is closed")
)

// CompanyWindow limits applications to one company: at most CompanyLimit within CompanyDays.
const (
	CompanyDays  = 30
	CompanyLimit = 2
)

// Candidate is what the guards look at before an application starts.
type Candidate struct {
	Excluded bool // the user's filters reject the job (matching decision skip with a hard filter)
	Closed   bool // the posting is gone
	// SameJob are the states of the user's applications for the same job from other sources (same match key).
	SameJob []State
	// CompanyApplied are the times the user's applications to the company were sent.
	CompanyApplied []time.Time
	// CompanyOpen counts the user's other applications to the company that are still on their way.
	CompanyOpen int
}

// Guard returns nil when an application may start.
func Guard(c Candidate, now time.Time) error {
	if c.Closed {
		return ErrClosed
	}
	for _, s := range c.SameJob {
		if s.Sent() || s.Open() {
			return ErrDuplicate
		}
	}
	n := 0
	for _, at := range c.CompanyApplied {
		if now.Sub(at) < CompanyDays*24*time.Hour {
			n++
		}
	}
	if n >= CompanyLimit {
		return ErrCompanyWindow
	}
	if c.Excluded { // last: a job the user picks all the same passes when nothing else speaks against it
		return ErrExcluded
	}
	return nil
}

// GuardQueue is Guard for the autopilot's choice: what is already on its way to a company counts, so it does not
// queue more than the limit lets out later.
func GuardQueue(c Candidate, now time.Time) error {
	for range c.CompanyOpen {
		c.CompanyApplied = append(c.CompanyApplied, now)
	}
	return Guard(c, now)
}

// NavCounts are the numbers the navigation shows next to its items.
type NavCounts struct {
	NeedsInput int // waiting for an answer, a CAPTCHA, a code or a sign-in
	Approvals  int // waiting for the user's approval before the submit
	Unclear    int // maybe sent: the user says what happened
	Unfinished int // getafjob could not complete it and has stopped trying; the user may apply by hand
	Running    int // running or submitting right now
	Invited    int // an invitation without a date or an offer: the company waits for the user
}

// NeedsYou is everything that waits for the user: the badge and the "Needs you" list. Applications getafjob could not
// finish are not in it: nothing is waiting, the user may still apply by hand.
func (c NavCounts) NeedsYou() int { return c.NeedsInput + c.Approvals + c.Unclear + c.Invited }

// Count adds one application by its state, whether a review waits, the reason of its last stop and whether getafjob
// tries it again on its own. The start page sorts applications by the same rule, so the badge and the list agree.
func (c *NavCounts) Count(st State, review bool, reason string, retrying bool) {
	stop := StopOf(reason)
	if st == Failed && stop == StopNone {
		stop = StopForm
	}
	switch {
	case review && (st == NeedsInput || st == Parked):
		c.Approvals++
	case st == Running || st == Submitting:
		c.Running++
	case st == NeedsInput:
		c.NeedsInput++
	case st == SubmitUnknown:
		c.Unclear++
	case st == Interview || st == Offer:
		c.Invited++
	case st != Parked && st != Failed, retrying:
	case stop == StopAnswers || stop == StopCheck || stop == StopAccount:
		c.NeedsInput++
	case stop.Unfinished():
		c.Unfinished++
	}
}
