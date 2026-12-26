package billing

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Errors the pages tell apart.
var (
	ErrOff         = errors.New("billing: no payment provider")
	ErrNoPlan      = errors.New("billing: no such plan")
	ErrSamePlan    = errors.New("billing: the user has this plan")
	ErrNoContract  = errors.New("billing: no running contract")
	ErrTooLate     = errors.New("billing: the withdrawal period is over")
	ErrWithdrawals = errors.New("billing: too many withdrawals")
	ErrDeclined    = errors.New("billing: the payment was declined")
	ErrStale       = errors.New("billing: the price shown is out of date")
	ErrSignature   = errors.New("billing: invalid webhook signature")
	ErrNotFound    = errors.New("billing: not found")
)

// States of a plan as people see it.
const (
	StatusFree    = "free"
	StatusActive  = "active"
	StatusPastDue = "past_due" // a payment failed, the plan goes on until GraceUntil
	StatusEnding  = "ending"   // canceled, runs until EndsAt
)

// Plan is what a user has right now. Key is empty when the instance sells no plans.
type Plan struct {
	Key, Name     string
	PerMonth      int // 0: no limit
	Used          int // applications of the last 30 days that were sent
	Status        string
	PriceCents    int
	RenewsAt      *time.Time
	EndsAt        *time.Time
	GraceUntil    *time.Time
	WithdrawUntil *time.Time // the contract can be withdrawn from until then
	Next          string     // the smaller plan that starts at RenewsAt; empty: none
}

// Paid reports whether a contract runs.
func (p Plan) Paid() bool { return p.PriceCents > 0 }

// States of a subscription.
const (
	SubActive     = "active"
	SubPastDue    = "past_due"
	SubEnded      = "ended"
	SubIncomplete = "incomplete" // never paid; as if it did not exist
)

// Subscription is a contract as the provider has it.
type Subscription struct {
	ID, CustomerID         string
	OrderID                uuid.UUID // the order it follows from
	Plan, Granted          string    // Granted is the plan until PeriodEnd when the user changed to a smaller one
	GrantedVersion         int       // of the plan in Granted, as it was ordered
	PriceCents             int
	Status                 string
	StartedAt              time.Time
	PeriodStart, PeriodEnd time.Time
	EndsAt, GraceUntil     *time.Time
	SyncedAt               time.Time
}

// Running reports whether the contract goes on.
func (s Subscription) Running() bool { return s.Status == SubActive || s.Status == SubPastDue }

// Order is a plan a user ordered.
type Order struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	Plan           string
	Version        int // of the plan
	PriceCents     int
	TermsVersion   string    // texts the user agreed to
	StartNow       time.Time // when they asked to start before the withdrawal period ends
	SessionID      string    // the open payment page
	SubscriptionID string
	CreatedAt      time.Time
	CompletedAt    *time.Time
	MailedAt       *time.Time
}

// withdrawUntil is when the withdrawal function closes for a contract from at.
func withdrawUntil(at time.Time, loc *time.Location) time.Time {
	y, m, d := at.In(loc).Date()
	return time.Date(y, m, d+WithdrawalDays+withdrawalSlack+1, 0, 0, 0, 0, loc)
}

// LastWithdrawalDay is the last day of the statutory period behind Plan.WithdrawUntil.
func LastWithdrawalDay(until time.Time) time.Time { return until.AddDate(0, 0, -withdrawalSlack-1) }

// Event is a webhook call: what it is about, never its content.
type Event struct {
	ID, Type, CustomerID, SubscriptionID string
	ReceivedAt                           time.Time
	ProcessedAt                          *time.Time
}

// Kinds of declarations.
const (
	KindCancel   = "cancel"
	KindWithdraw = "withdraw"
)

// Declaration is a cancellation or withdrawal as someone declared it.
type Declaration struct {
	ID         uuid.UUID
	Kind       string
	UserID     *uuid.UUID // nil: no contract found for it
	Statement  Statement
	ReceivedAt time.Time
	EndsAt     *time.Time // the contract ends then; nil: not carried out yet
	Refund     int        // cents
	MailedAt   *time.Time
}

// Statement is what the person typed.
type Statement struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Contract string `json:"contract,omitempty"`
	Reason   string `json:"reason,omitempty"` // of a cancellation for cause
}

// Invoice is a bill at the provider.
type Invoice struct {
	ID, Number     string
	SubscriptionID string
	PaymentIntent  string
	Cents          int
	Paid           bool
	CreatedAt      time.Time
	URL            string // the PDF
}

// Contact is whom a mail goes to.
type Contact struct {
	UserID uuid.UUID
	Email  string
	Name   string
	Locale i18n.Locale
}

// refund is what comes back of an amount when a contract is withdrawn from: the share of the days not used, rounded
// in the user's favor. The day of the order counts as unused until it is over.
func refund(cents int, start, end, at time.Time) int {
	total := int(end.Sub(start).Hours()+12) / 24
	used := int(at.Sub(start).Hours()) / 24
	if total <= 0 || used <= 0 {
		return cents
	}
	if used >= total {
		return 0
	}
	return cents - cents*used/total
}

// Numbers are what the operator watches.
type Numbers struct {
	Paying   map[string]int // running contracts by plan
	PastDue  int
	Ending   int // canceled, still running
	Cents    int // a month, of all running contracts
	Stuck    int // webhook calls not worked off for a while
	Declared []Declaration
}
