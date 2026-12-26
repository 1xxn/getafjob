package billing

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/mail"
)

// CheckoutRequest opens a payment page for an order.
type CheckoutRequest struct {
	CustomerID          string
	Order               Order
	Offer               Offer
	Coupon              Coupon // no code: none
	Locale              i18n.Locale
	SuccessURL, BackURL string
}

// Session is a payment page. Done: paid, with the subscription it made (for a pass: the payment). Country is where the
// means of payment is from.
type Session struct {
	ID, URL        string
	Done           bool
	SubscriptionID string
	Country        string
}

// Gateway is the payment provider. Changing calls may be repeated: the same call has the same effect once.
type Gateway interface {
	Customer(ctx context.Context, c Contact) (id string, err error)
	// UpdateCustomer sets address and name, and the country when there is one.
	UpdateCustomer(ctx context.Context, id string, c Contact) error
	Checkout(ctx context.Context, r CheckoutRequest) (Session, error)
	Session(ctx context.Context, id string) (Session, error)
	// Expire closes a payment page nobody should use any more.
	Expire(ctx context.Context, sessionID string) error
	// Subscription reads a contract; the ID of a pass is that of its payment.
	Subscription(ctx context.Context, id string) (Subscription, error)
	// Quote is what changing to o costs right away, as of at; Change with the same at charges exactly that amount
	// (ErrDeclined when that fails). Without at nothing is charged and the price applies from the next period.
	Quote(ctx context.Context, s Subscription, o Offer, at time.Time) (cents int, err error)
	Change(ctx context.Context, s Subscription, o Offer, order uuid.UUID, at *time.Time) error
	// SetEnding makes a contract end with its period, or go on.
	SetEnding(ctx context.Context, id string, ending bool) error
	// End ends it at once.
	End(ctx context.Context, id string) error
	Invoices(ctx context.Context, customerID string, limit int) ([]Invoice, error)
	// Refund pays r.Cents of r.Payment back, once for r.ID; ErrRefunded when less is left of the payment.
	Refund(ctx context.Context, r Refund) (id string, err error)
	// Refunds are those of one payment, or of all since a time. ID is set where the refund was asked for here.
	Refunds(ctx context.Context, payment string, since time.Time) ([]Refund, error)
	Portal(ctx context.Context, customerID, returnURL string, l i18n.Locale) (url string, err error)
	// Event checks the signature of a webhook call and reads what it is about.
	Event(payload []byte, signature string, now time.Time) (Event, error)
}

// Store keeps orders, contracts and declarations.
type Store interface {
	// Offers are all versions of the plans for money, by plan and version.
	Offers(ctx context.Context) ([]Offer, error)
	PlanVersions(ctx context.Context) ([]PlanVersion, error)
	// AddOffer runs check with all versions under a lock and adds what it returns.
	AddOffer(ctx context.Context, actor *uuid.UUID, check func([]Offer) (Offer, error)) error
	EndOffer(ctx context.Context, key string, at time.Time) error // ErrNotFound

	Coupons(ctx context.Context) ([]Coupon, error)
	// Coupon returns a code and whether the user has used it; ErrNotFound.
	Coupon(ctx context.Context, code string, userID uuid.UUID) (c Coupon, mine bool, err error)
	AddCoupon(ctx context.Context, c Coupon) (bool, error)          // false: the code exists
	EndCoupon(ctx context.Context, code string, at time.Time) error // ErrNotFound
	// Redeem counts the code and gives the allowance, or neither: ErrCoupon, ErrCouponUsed, ErrRunning (a gift runs).
	Redeem(ctx context.Context, code string, userID uuid.UUID, perMonth int, until, at time.Time) error
	// Allowed is what the user has without a contract beside the free plan; ErrNotFound: nothing.
	Allowed(ctx context.Context, userID uuid.UUID, at time.Time) (perMonth int, until *time.Time, err error)

	// AddRefund stores a refund and returns it as it is stored: one that happens once may be there already.
	AddRefund(ctx context.Context, r Refund) (Refund, error)
	Refund(ctx context.Context, id uuid.UUID) (Refund, error)                // ErrNotFound
	RefundByProvider(ctx context.Context, providerID string) (Refund, error) // ErrNotFound
	Refunds(ctx context.Context, userID uuid.UUID) ([]Refund, error)         // newest first
	OpenRefunds(ctx context.Context, before time.Time) ([]Refund, error)     // the provider has not taken them yet
	RefundTaken(ctx context.Context, id uuid.UUID, providerID string, failed *time.Time) error
	RefundMailed(ctx context.Context, id uuid.UUID, at time.Time) error

	// Reminders are contracts with an open payment and passes that end before soon.
	Reminders(ctx context.Context, now, soon time.Time) ([]Due, error)
	Reminded(ctx context.Context, userID uuid.UUID, subscriptionID string, day int) error

	// AddArchive stores the record of an account in place of an earlier one of the same account.
	AddArchive(ctx context.Context, userID uuid.UUID, a Archived) error
	Archived(ctx context.Context, email string) ([]Archived, error)

	CustomerID(ctx context.Context, userID uuid.UUID) (string, error) // ErrNotFound
	SaveCustomer(ctx context.Context, userID uuid.UUID, customerID string, at time.Time) error
	UserByCustomer(ctx context.Context, customerID string) (uuid.UUID, error) // ErrNotFound

	AddOrder(ctx context.Context, o Order) error
	SetSession(ctx context.Context, orderID uuid.UUID, sessionID string) error
	// OpenOrders are the unpaid orders with a payment page since a time.
	OpenOrders(ctx context.Context, userID uuid.UUID, since time.Time) ([]Order, error)
	Order(ctx context.Context, id uuid.UUID) (Order, error)
	// LastOrder is the latest order that became a contract; ErrNotFound.
	LastOrder(ctx context.Context, userID uuid.UUID) (Order, error)
	// Contracts and Declarations are everything of a user, oldest first.
	Contracts(ctx context.Context, userID uuid.UUID) ([]Order, error)
	Declarations(ctx context.Context, userID uuid.UUID) ([]Declaration, error)
	// CompleteOrder makes an order a contract and counts its code; false when it was one already.
	CompleteOrder(ctx context.Context, o Order, subscriptionID, paidCountry string, at time.Time) (bool, error)
	OrderMailed(ctx context.Context, id uuid.UUID, at time.Time) error
	OrderWithdrawn(ctx context.Context, id uuid.UUID, at time.Time) error
	Withdrawals(ctx context.Context, userID uuid.UUID, since time.Time) (int, error)
	UnmailedOrders(ctx context.Context, before time.Time) ([]Order, error)

	Subscription(ctx context.Context, userID uuid.UUID) (Subscription, error) // ErrNotFound
	// SaveSubscription stores what the provider answered unless a newer answer is there already.
	SaveSubscription(ctx context.Context, userID uuid.UUID, s Subscription) error
	// DueSubscriptions are contracts whose period or grace is over at a time.
	DueSubscriptions(ctx context.Context, at time.Time) ([]string, error)

	// Grant sets the monthly limit a contract gives; it leaves alone what an admin gave. Revoke takes it back.
	Grant(ctx context.Context, userID uuid.UUID, perMonth int, until, at time.Time) error
	Revoke(ctx context.Context, userID uuid.UUID) error

	// AddEvent stores a webhook call; done: it came before and is worked off.
	AddEvent(ctx context.Context, e Event) (done bool, err error)
	Event(ctx context.Context, id string) (Event, error)
	EventDone(ctx context.Context, id string, at time.Time) error
	OpenEvents(ctx context.Context, before time.Time) ([]string, error)

	AddDeclaration(ctx context.Context, d Declaration) error
	Declaration(ctx context.Context, id uuid.UUID) (Declaration, error)
	DeclarationRun(ctx context.Context, id uuid.UUID, userID uuid.UUID, endsAt time.Time, refund int) error
	DeclarationMailed(ctx context.Context, id uuid.UUID, at time.Time) error
	CloseDeclaration(ctx context.Context, id uuid.UUID, at time.Time) error
	// WaitingDeclarations are those of accounts without a confirmation yet; OpenDeclarations wait for the operator.
	WaitingDeclarations(ctx context.Context, before time.Time) ([]uuid.UUID, error)
	OpenDeclarations(ctx context.Context) ([]Declaration, error)

	// Purge deletes the webhook calls worked off before events, the declarations without an account closed before
	// declarations, and the records of deleted accounts whose time is over at now.
	Purge(ctx context.Context, events, declarations, now time.Time) error

	Numbers(ctx context.Context, stuckBefore time.Time) (Numbers, error)
}

// Users knows whom an account belongs to.
type Users interface {
	Contact(ctx context.Context, userID uuid.UUID) (Contact, error) // ErrNotFound: deleted
	// ByEmail finds the account of an address; false when there is none.
	ByEmail(ctx context.Context, email string) (uuid.UUID, bool, error)
	// Accepted are the versions of the terms they agreed to.
	Accepted(ctx context.Context, userID uuid.UUID) ([]Acceptance, error)
}

// Usage says how many applications count against the plan and what the limit is (0: none).
type Usage func(ctx context.Context, userID uuid.UUID) (used, perMonth int, err error)

// Allowance is what the free plan gives in 30 days (0: no limit) and in the first 30 days of an account (0: the same).
type Allowance func(ctx context.Context) (perMonth, first int, err error)

// Jobs hands work to the queue; the same job is there only once.
type Jobs interface {
	QueueEvent(ctx context.Context, eventID string) error
	QueueMail(ctx context.Context, j MailJob) error
	// QueueDeclaration has CarryOut run.
	QueueDeclaration(ctx context.Context, id uuid.UUID) error
	// QueuePlan has the user's waiting applications looked at again: there is more room now.
	QueuePlan(ctx context.Context, userID uuid.UUID) error
	// QueueContact has UpdateContact run.
	QueueContact(ctx context.Context, userID uuid.UUID) error
}

// Mailer sends a mail.
type Mailer interface {
	Send(ctx context.Context, to string, l mail.Notice) error
}
