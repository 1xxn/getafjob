package support

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Stored is a conversation as the store keeps it, with the visitor sealed.
type Stored struct {
	Conversation
	Sealed                   []byte // the visitor
	AddressHash, NetworkHash []byte
}

// Sealed is a message as the store keeps it.
type Sealed struct {
	Message // without Content
	Bytes   []byte
	Files   []uuid.UUID
	Due     time.Time // of the mail
	Hash    []byte    // of the mail that came in
}

// Counts are the conversations and messages of the last day, for the limits.
type Counts struct{ ByUser, ByAddress, ByNetwork, Unconfirmed int }

// Person is a user as support needs them.
type Person struct {
	Name, Email string
	Locale      i18n.Locale
}

// Store keeps the conversations. Calls with a Who run as that user: the database gives nothing else. The others are for
// operators and the worker. What changes a conversation tells the open pages of both sides.
type Store interface {
	// Create adds a conversation with its first message and returns its number.
	Create(ctx context.Context, c Stored, m Sealed) (int64, error)
	Own(ctx context.Context, w Who, id uuid.UUID) (Stored, error)
	Mine(ctx context.Context, userID uuid.UUID, limit int) ([]Stored, error)
	Unread(ctx context.Context, userID uuid.UUID) (int, error)
	Messages(ctx context.Context, w Who, id uuid.UUID) ([]Sealed, error)
	// Write adds a message of the customer or something they did; false when the mail is there already.
	Write(ctx context.Context, w Who, id uuid.UUID, m Sealed) (bool, error)
	CustomerRead(ctx context.Context, w Who, id uuid.UUID, at time.Time) error
	// Solve closes a conversation for the customer; helpful nil: they did not say.
	Solve(ctx context.Context, w Who, id uuid.UUID, m Sealed, helpful *bool) error
	SetHelpful(ctx context.Context, w Who, id uuid.UUID, helpful bool) error
	Confirm(ctx context.Context, id uuid.UUID, at time.Time) (bool, error)
	Counts(ctx context.Context, w Who, address, network []byte, since time.Time) (Counts, error)
	Written(ctx context.Context, w Who, id uuid.UUID, since time.Time) (int, error)
	File(ctx context.Context, w Who, id uuid.UUID) (conversation uuid.UUID, m Sealed, err error)
	Files(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
	AllowLook(ctx context.Context, userID, app uuid.UUID, at, until time.Time) (bool, error)
	EndLook(ctx context.Context, userID, app uuid.UUID) (bool, error)
	LookUntil(ctx context.Context, w Who, app uuid.UUID, now time.Time) (time.Time, error)

	Get(ctx context.Context, id uuid.UUID) (Stored, error)
	Thread(ctx context.Context, id uuid.UUID) ([]Sealed, error)
	Inbox(ctx context.Context, f Filter, address []byte) ([]Stored, error)
	InboxCounts(ctx context.Context) (map[State]int, error)
	Answer(ctx context.Context, c Conversation, m Sealed) error
	AddNote(ctx context.Context, c Conversation, m Sealed) error
	Happened(ctx context.Context, c Conversation, m Sealed) error
	Close(ctx context.Context, c Conversation, m Sealed) (bool, error)
	Assign(ctx context.Context, c Conversation, to uuid.UUID) error
	// OperatorRead reports whether there was something new.
	OperatorRead(ctx context.Context, c Conversation, at time.Time) (bool, error)
	OperatorFile(ctx context.Context, id uuid.UUID) (conversation uuid.UUID, m Sealed, err error)
	// Look returns whose application it is and until when support may look; ErrNotFound without a permission.
	Look(ctx context.Context, app uuid.UUID, now time.Time) (user uuid.UUID, until time.Time, err error)
	About(ctx context.Context, app uuid.UUID) ([]uuid.UUID, error)
	Person(ctx context.Context, userID uuid.UUID) (Person, error)
	UserByEmail(ctx context.Context, email string) (uuid.UUID, error)
	Operators(ctx context.Context) ([]uuid.UUID, error)
	// Tell tells the open pages of one side that something passes, without storing it.
	Tell(ctx context.Context, w Who, id uuid.UUID, toDesk bool, event string) error

	SetHere(ctx context.Context, operator uuid.UUID, here bool, at time.Time) error
	Beat(ctx context.Context, operator uuid.UUID, at time.Time) error
	Switched(ctx context.Context, operator uuid.UUID) (bool, error)
	Here(ctx context.Context, since time.Time) (bool, error)

	FirstAnswers(ctx context.Context, since time.Time) (n int, half, most time.Duration, err error)
	Waiting(ctx context.Context) ([]time.Time, error)
	Verdicts(ctx context.Context, since time.Time) (yes, no int, err error)
	Days(ctx context.Context, from, to time.Time, zone string) ([]Day, error)

	Snippets(ctx context.Context) ([]Snippet, error)
	SaveSnippet(ctx context.Context, s Snippet, at time.Time) error
	DeleteSnippet(ctx context.Context, id uuid.UUID) error

	DueMails(ctx context.Context, at time.Time) ([]Due, error)
	// SetMails ends the waiting of the mails up to a time, or tries them again at due.
	SetMails(ctx context.Context, id uuid.UUID, state string, until time.Time, due *time.Time) error
	MailFailed(ctx context.Context, c Conversation) error
	Untold(ctx context.Context) ([]Conversation, error)
	Told(ctx context.Context, id uuid.UUID, at time.Time) error
	Silent(ctx context.Context, before time.Time) ([]Conversation, error)
	Old(ctx context.Context, closed, unconfirmed time.Time) ([]Conversation, error)
	ConversationFiles(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error)
	Delete(ctx context.Context, id uuid.UUID) error
	ForgetNetworks(ctx context.Context, before time.Time) error
}

// Due is a conversation with answers that go out by mail.
type Due struct {
	ID    uuid.UUID
	Tries int
}

// Cipher seals what people write: with the key of the user, or with one of the instance when there is none.
type Cipher interface {
	Seal(ctx context.Context, user uuid.UUID, name string, data []byte) ([]byte, error)
	Open(ctx context.Context, user uuid.UUID, name string, sealed []byte) ([]byte, error)
}

// Files keeps pictures and documents sealed the same way.
type Files interface {
	Put(ctx context.Context, user uuid.UUID, key string, data []byte) error
	Get(ctx context.Context, user uuid.UUID, key string) ([]byte, error)
	Delete(ctx context.Context, user uuid.UUID, key string) error
}

// Transport hands a complete mail to the mail server.
type Transport interface {
	Deliver(ctx context.Context, from, to string, raw []byte) error
}

// Notifier reaches people who are not in front of the app. Mails to the customer are not its business.
type Notifier interface {
	Answered(ctx context.Context, userID uuid.UUID, c Conversation) error
	// Wrote tells an operator that somebody waits.
	Wrote(ctx context.Context, operator uuid.UUID, c Conversation) error
}

// Applications shows support an application the customer released.
type Applications interface {
	Look(ctx context.Context, userID, appID uuid.UUID) (Application, error)
}

// Application is what support sees of a released application: what was entered, not the whole profile.
type Application struct {
	ID             uuid.UUID
	Company, Title string
	State, Reason  string
	URL            string
	Fields         []Field
	Steps          []Step
	Until          time.Time // the permission ends
}

// Field is a value of the form with where it came from.
type Field struct{ Label, Value, Source string }

// Step is one entry of the application's history.
type Step struct {
	At   time.Time
	Text string
}

// Log keeps what operators did; it outlives the account of who acted. Subject is the customer.
type Log interface {
	Record(ctx context.Context, actor uuid.UUID, code string, subject *uuid.UUID, details map[string]any) error
}

// Jobs wakes the worker.
type Jobs interface {
	Sweep(ctx context.Context) error
	Read(ctx context.Context, id uuid.UUID) error
}
