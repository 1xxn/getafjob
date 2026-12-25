package tracking

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Store keeps addresses, mails and the settings of the users' own mailboxes.
type Store interface {
	GetMailbox(ctx context.Context, userID uuid.UUID) (MailboxAccount, error)
	SaveMailbox(ctx context.Context, acc MailboxAccount) error
	UpdateMailboxCursor(ctx context.Context, userID uuid.UUID, lastUID, uidValidity uint32, at time.Time, lastErr string) error
	// EnabledMailboxes lists the users whose mailbox is checked; with a time only those with a form that has asked for
	// something since then.
	EnabledMailboxes(ctx context.Context, waitingSince *time.Time) ([]uuid.UUID, error)

	Address(ctx context.Context, userID uuid.UUID) (Address, error)
	// CreateAddress takes an address for good; false when somebody has or had it, or when the user has one by now.
	CreateAddress(ctx context.Context, userID uuid.UUID, local string, at time.Time) (bool, error)
	SetAddress(ctx context.Context, a Address) error
	AddressOwner(ctx context.Context, local string) (uuid.UUID, error)
	FollowUpUsers(ctx context.Context) ([]uuid.UUID, error)

	Applications(ctx context.Context, userID uuid.UUID) ([]Application, error)
	// SilentApplications were sent before a time and nobody wrote since.
	SilentApplications(ctx context.Context, userID uuid.UUID, before time.Time) ([]uuid.UUID, error)

	// AddMessage stores a new mail; false when it is there already.
	AddMessage(ctx context.Context, r Record) (bool, error)
	UpdateMessage(ctx context.Context, r Record) error
	DeleteMessage(ctx context.Context, userID, id uuid.UUID) error
	Message(ctx context.Context, userID, id uuid.UUID) (Record, error)
	MessageOwner(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	// Known reports that another mail of the user has this hash.
	Known(ctx context.Context, userID uuid.UUID, hash []byte, but uuid.UUID) (bool, error)
	// ByHash is the newest mail of an application with one of the hashes.
	ByHash(ctx context.Context, userID uuid.UUID, hashes [][]byte) (Record, error)
	Thread(ctx context.Context, userID, appID uuid.UUID) ([]Record, error)
	Messages(ctx context.Context, userID uuid.UUID, limit int) ([]Record, error)
	// OpenMessages wait for a word of the user, the newest first; CountOpen is their number.
	OpenMessages(ctx context.Context, userID uuid.UUID, limit int) ([]Record, error)
	CountOpen(ctx context.Context, userID uuid.UUID) (int, error)

	CountSent(ctx context.Context, userID uuid.UUID, since time.Time) (int, error)
	WaitingCodes(ctx context.Context) ([]Ref, error)
	Undone(ctx context.Context, before time.Time) ([]Ref, error)
	OldFiles(ctx context.Context, before time.Time) ([]Ref, error)
	UserFiles(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

// Ref names a stored mail for the worker.
type Ref struct {
	UserID, ID uuid.UUID
	Read       bool
	At         time.Time
}

// Cipher seals what the module keeps with the user's key: the password of the mailbox and what a mail says.
type Cipher interface {
	SealPassword(ctx context.Context, userID uuid.UUID, password string) ([]byte, error)
	OpenPassword(ctx context.Context, userID uuid.UUID, ciphertext []byte) (string, error)
	SealMail(ctx context.Context, userID, id uuid.UUID, c Content) ([]byte, error)
	OpenMail(ctx context.Context, userID, id uuid.UUID, sealed []byte) (Content, error)
}

// Files keeps the originals, sealed, for a while.
type Files interface {
	Put(ctx context.Context, userID uuid.UUID, key string, data []byte) error
	Get(ctx context.Context, userID uuid.UUID, key string) ([]byte, error)
	Delete(ctx context.Context, userID uuid.UUID, key string) error
}

// Transport hands a complete mail to the mail server.
type Transport interface {
	Deliver(ctx context.Context, from, to string, raw []byte) error
}

// MailboxClient reads a user's own mailbox without changing anything in it (EXAMINE, BODY.PEEK).
type MailboxClient interface {
	// FetchNewMessages returns the mails after acc.LastUID.
	FetchNewMessages(ctx context.Context, acc MailboxAccount, password string) (messages []Mail, newLastUID uint32, newUIDValidity uint32, err error)
	// TestConnection verifies credentials against the IMAP server.
	TestConnection(ctx context.Context, acc MailboxAccount, password string) error
}

// ApplicationUpdater moves applications.
type ApplicationUpdater interface {
	// Move sets a state a mail proves (confirmed, rejected, interview) and returns the one before. moved is false when
	// the application is there already or cannot go there.
	Move(ctx context.Context, userID, appID uuid.UUID, to string, byUser bool, mailID uuid.UUID) (before string, moved bool, err error)
	// Restore takes a move back; ErrUndone when the application is no longer in the state from.
	Restore(ctx context.Context, userID, appID uuid.UUID, from, to string) error
	Withdraw(ctx context.Context, userID, appID uuid.UUID) error
	// SetInterview notes the agreed time.
	SetInterview(ctx context.Context, userID, appID uuid.UUID, at time.Time) error
}

// Person is what mails need to know about a user.
type Person struct {
	Name  string // of the profile, for the sender line and the address
	Email string // of the account: where mails go on to
	Phone string
}

// People knows the users.
type People interface {
	Person(ctx context.Context, userID uuid.UUID) (Person, error)
}

// Notifier tells the user about a mail that cannot wait: an invitation or an offer.
type Notifier interface {
	MailCame(ctx context.Context, userID uuid.UUID, m Message) error
}

// Jobs queues the work with mails; the queue tries again what fails.
type Jobs interface {
	Read(ctx context.Context, userID, id uuid.UUID) error
	Send(ctx context.Context, userID, id uuid.UUID) error
}

// Runs hands codes and links to forms that wait for one. Any error means that nothing waits for it right now.
type Runs interface {
	DeliverCode(ctx context.Context, userID, appID uuid.UUID, code string) error
	DeliverLink(ctx context.Context, userID, appID uuid.UUID, link string) error
}
