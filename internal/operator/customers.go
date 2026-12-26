package operator

import (
	"context"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// States of a customer's agent in the list.
const (
	StateRunning  = "running"
	StateOff      = "off"      // never switched on
	StatePaused   = "paused"   // by the customer
	StateBlocked  = "blocked"  // by the operator
	StateWaitlist = "waitlist" // no account yet
	StateInvited  = "invited"  // no account yet
)

// Why a customer needs help (CustomerRow.Help, and State "help" in the filter).
const (
	HelpPayment = "payment" // the last payment failed
	HelpFailing = "failing" // the last applications all failed
	HelpStuck   = "stuck"   // applications wait far beyond their time
	HelpUnclear = "unclear" // it is not known whether an application arrived
	HelpMail    = "mail"    // mails to them come back
	StateHelp   = "help"    // the filter for any of them
	SortNew     = "new"     // newest account first; the default
	SortSeen    = "seen"    // seen last first
	SortSent    = "sent"    // most applications in 30 days first
	PlanFree    = "free"    // the filter for accounts without a contract
	PlanGift    = "gift"    // the filter for accounts with an allowance from the operator
)

// CustomerFilter narrows the list of customers.
type CustomerFilter struct {
	Query  string // part of the address or name, or an ID
	Plan   string // key of a plan, PlanFree or PlanGift
	State  string // one of the states, or StateHelp
	Sort   string
	Cursor string
	Limit  int // 0: 25, at most 100
}

// CustomerRow is an account in the list; without an ID a person who waits or is invited.
type CustomerRow struct {
	ID        *uuid.UUID
	Email     string
	Name      string
	Role      string
	Plan      string // free, or the key of the plan
	State     string
	Help      string // empty: everything fine
	Since     time.Time
	LastSeen  *time.Time
	SentMonth int // applications sent in 30 days
}

// CustomerPage is a page of the list. Total counts all rows of the filter.
type CustomerPage struct {
	Rows  []CustomerRow
	Total int
	Next  string // empty: the last page
}

// Customer is everything the console shows of one account: states and figures. Never answers, documents, letters, mails
// or salary.
type Customer struct {
	CustomerRow
	Locale       string
	Passkeys     int
	Sessions     []CustomerSession
	Limit        int // applications in 30 days; 0: no limit
	Used         int // of them
	Contract     *Contract
	Orders       []Order
	Declarations []Declaration
	Gift         *Gift
	Agent        Agent
	Applications []ApplicationRow // the last ones
	Mails        []MailEntry      // what went to them in the last 30 days
	History      []Entry          // what operators did with the account
}

// CustomerSession is where the customer is signed in.
type CustomerSession struct {
	Method            string
	Created, LastSeen time.Time
}

// Contract is what the customer pays for.
type Contract struct {
	Plan               string
	Version            int
	PriceCents         int
	Status             string // active, past_due, ended
	Started, PeriodEnd time.Time
	EndsAt, GraceUntil *time.Time
}

// Order is a plan the customer ordered.
type Order struct {
	ID         uuid.UUID
	Plan       string
	PriceCents int
	At         time.Time
	Completed  *time.Time // nil: never paid
	Withdrawn  *time.Time
}

// Declaration is a cancellation or withdrawal.
type Declaration struct {
	ID          uuid.UUID
	Kind        string // cancel or withdraw
	At          time.Time
	EndsAt      *time.Time
	RefundCents int
	Done        bool
}

// Agent is what the agent of a customer does and why nothing goes out.
type Agent struct {
	Level       string // suggest, or how far it goes on its own
	DailyLimit  int
	PausedUntil *time.Time
	LastSent    *time.Time
	SentToday   int            // in 24 hours
	Approvals   int            // applications that wait for a yes
	Profile     bool           // there is a CV or a profile
	Waiting     map[string]int // open applications by state
	Reasons     []string       // why nothing goes out, most important first; empty: it works
}

// Why nothing goes out (Agent.Reasons).
const (
	WhyBlocked   = "blocked"
	WhyOff       = "off"
	WhyPaused    = "paused"
	WhyPlanUsed  = "plan_used"
	WhyDaily     = "daily_limit"
	WhyQuestions = "questions" // applications wait for answers
	WhyApproval  = "approval"  // applications wait for a yes
	WhyNoJobs    = "no_jobs"   // nothing planned: no job fits
	WhyNoProfile = "no_profile"
)

// CustomerStore reads accounts.
type CustomerStore interface {
	Customers(ctx context.Context, f CustomerFilter, after *Position, limit int, now time.Time) (rows []CustomerRow, total int, err error)
	Customer(ctx context.Context, id uuid.UUID, now time.Time) (Customer, error)
	// Accounts counts the accounts and those made since a time, both with the sign-ups whose link still works.
	Accounts(ctx context.Context, since, now time.Time) (all, fresh int, err error)
	// FindHelp writes anew who needs the operator.
	FindHelp(ctx context.Context, now time.Time) error
}

// Position is where a page of a list ends: the value it is sorted by and what tells equal ones apart.
type Position struct{ Value, Key string }

func (p Position) cursor() string {
	return base64.RawURLEncoding.EncodeToString([]byte(p.Value + "\n" + p.Key))
}

// position reads a cursor; one that is not ours begins at the start.
func position(cursor string) *Position {
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || cursor == "" {
		return nil
	}
	v, k, ok := strings.Cut(string(b), "\n")
	if !ok {
		return nil
	}
	return &Position{v, k}
}

// Customers returns a page of accounts.
func (s *Service) Customers(ctx context.Context, f CustomerFilter) (CustomerPage, error) {
	n := pageSize(f.Limit)
	if !slices.Contains([]string{SortSeen, SortSent}, f.Sort) {
		f.Sort = SortNew
	}
	rows, total, err := s.store.Customers(ctx, f, position(f.Cursor), n+1, s.now())
	p := CustomerPage{Rows: rows, Total: total}
	if len(rows) > n {
		p.Rows, p.Next = rows[:n], rows[n-1].position(f.Sort).cursor()
	}
	return p, err
}

// position is where the list goes on after the row.
func (r CustomerRow) position(sort string) Position {
	key := r.Email
	if r.ID != nil {
		key = r.ID.String()
	}
	switch at := r.Since; {
	case sort == SortSent && r.ID != nil:
		return Position{strconv.Itoa(r.SentMonth), key}
	case sort == SortSeen && r.LastSeen != nil:
		return Position{r.LastSeen.UTC().Format(time.RFC3339Nano), key}
	default:
		return Position{at.UTC().Format(time.RFC3339Nano), key}
	}
}

// Customer returns one account; ErrNotFound.
func (s *Service) Customer(ctx context.Context, id uuid.UUID) (Customer, error) {
	c, err := s.store.Customer(ctx, id, s.now())
	if err != nil {
		return Customer{}, err
	}
	for i := range c.Applications {
		c.Applications[i].Reason = s.stop(c.Applications[i].Reason)
	}
	if s.o.Use != nil {
		if c.Used, c.Limit, err = s.o.Use(ctx, id); err != nil {
			return Customer{}, err
		}
	}
	c.Agent.Reasons = c.why()
	if c.History, _, err = s.Entries(ctx, EntryFilter{Subject: &id}); err != nil {
		return Customer{}, err
	}
	c.Mails, _, err = s.Mails(ctx, MailFilter{UserID: &id})
	return c, err
}

// why says why nothing goes out, most important first.
func (c Customer) why() []string {
	var out []string
	add := func(when bool, code string) {
		if when {
			out = append(out, code)
		}
	}
	a := c.Agent
	add(c.State == StateBlocked, WhyBlocked)
	add(c.State == StateOff, WhyOff)
	add(c.State == StatePaused, WhyPaused)
	add(c.Limit > 0 && c.Used >= c.Limit, WhyPlanUsed)
	add(a.DailyLimit > 0 && a.SentToday >= a.DailyLimit, WhyDaily)
	add(a.Waiting["needs_input"] > 0, WhyQuestions)
	add(a.Approvals > 0, WhyApproval)
	if c.State == StateRunning && a.Waiting["queued"]+a.Waiting["running"] == 0 && len(out) == 0 {
		add(!a.Profile, WhyNoProfile)
		add(a.Profile, WhyNoJobs)
	}
	return out
}

// Gift is an allowance the operator gave instead of the plan's. It wins over the plan while it lasts.
type Gift struct {
	PerMonth int // 0: no limit
	Reason   string
	Until    *time.Time // nil: no end
	By       string     // name of who gave it
	At       time.Time
}

// GiftStore keeps allowances. Both write the entry in the same transaction.
type GiftStore interface {
	Give(ctx context.Context, userID uuid.UUID, g Gift, e Entry) error
	TakeBack(ctx context.Context, userID uuid.UUID, e Entry) error
	// EndGifts removes allowances whose time is over and gives those with a contract back what it says.
	EndGifts(ctx context.Context, now time.Time) error
}

// Codes of the log.
const (
	CodeGift     = "admin.allowance_given"
	CodeTakeBack = "admin.allowance_taken_back"
)

// Give sets another allowance for a customer, with a reason and an end, and writes the log.
func (s *Service) Give(ctx context.Context, actor, userID uuid.UUID, g Gift) error {
	g.Reason, g.At = strings.TrimSpace(g.Reason), s.now()
	switch {
	case g.PerMonth < 0 || g.PerMonth > maxPerMonth:
		return &InvalidError{"per_month", ReasonRange}
	case g.Reason == "":
		return &InvalidError{"reason", ReasonMissing}
	case len(g.Reason) > 500:
		return &InvalidError{"reason", ReasonRange}
	case g.Until != nil && !g.Until.After(g.At):
		return &InvalidError{"until", ReasonOrder}
	}
	d := map[string]any{"per_month": g.PerMonth, "reason": g.Reason}
	if g.Until != nil {
		d["until"] = g.Until.UTC().Format(time.RFC3339)
	}
	return s.store.Give(ctx, userID, g, s.entry(Entry{Actor: known(actor), Code: CodeGift, Subject: &userID, Details: d}))
}

// TakeBack ends an allowance; the plan's holds again. ErrNotFound: there is none.
func (s *Service) TakeBack(ctx context.Context, actor, userID uuid.UUID) error {
	return s.store.TakeBack(ctx, userID, s.entry(Entry{Actor: known(actor), Code: CodeTakeBack, Subject: &userID}))
}
