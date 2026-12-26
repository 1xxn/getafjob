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
	Locale              i18n.Locale
	SuccessURL, BackURL string
}

// Session is a payment page. Done: paid, with the subscription it made.
type Session struct {
	ID, URL        string
	Done           bool
	SubscriptionID string
}

// Gateway is the payment provider. Changing calls may be repeated: the same call has the same effect once.
type Gateway interface {
	Customer(ctx context.Context, c Contact) (id string, err error)
	Checkout(ctx context.Context, r CheckoutRequest) (Session, error)
	Session(ctx context.Context, id string) (Session, error)
	// Expire closes a payment page nobody should use any more.
	Expire(ctx context.Context, sessionID string) error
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
	Refund(ctx context.Context, i Invoice, cents int) error
	Portal(ctx context.Context, customerID, returnURL string, l i18n.Locale) (url string, err error)
	// Event checks the signature of a webhook call and reads what it is about.
	Event(payload []byte, signature string, now time.Time) (Event, error)
}

// Store keeps orders, contracts and declarations.
type Store interface {
	// Offers are all versions of the plans for money, by plan and version.
	Offers(ctx context.Context) ([]Offer, error)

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
	// CompleteOrder makes an order a contract; false when it was one already.
	CompleteOrder(ctx context.Context, id uuid.UUID, subscriptionID string, at time.Time) (bool, error)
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

	// Purge deletes the webhook calls worked off before events and the declarations without an account closed before
	// declarations.
	Purge(ctx context.Context, events, declarations time.Time) error

	Numbers(ctx context.Context, stuckBefore time.Time) (Numbers, error)
}

// Users knows whom an account belongs to.
type Users interface {
	Contact(ctx context.Context, userID uuid.UUID) (Contact, error)
	// ByEmail finds the account of an address; false when there is none.
	ByEmail(ctx context.Context, email string) (uuid.UUID, bool, error)
}

// Usage says how many applications count against the plan and what the limit is (0: none).
type Usage func(ctx context.Context, userID uuid.UUID) (used, perMonth int, err error)

// Allowance is what the free plan gives in 30 days (0: no limit).
type Allowance func(ctx context.Context) (int, error)

// Jobs hands work to the queue; the same job is there only once.
type Jobs interface {
	QueueEvent(ctx context.Context, eventID string) error
	QueueMail(ctx context.Context, j MailJob) error
	// QueueDeclaration has CarryOut run.
	QueueDeclaration(ctx context.Context, id uuid.UUID) error
}

// Mailer sends a mail.
type Mailer interface {
	Send(ctx context.Context, to string, l mail.Notice) error
}
