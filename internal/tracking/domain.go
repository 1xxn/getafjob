// Package tracking is the application mailbox: every user gets an address for employers, what arrives is read by rules,
// assigned to the application it is about and passed on to the user. The mail itself is never an instruction, only data.
package tracking

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/mail"
)

// Category is what a mail is about.
type Category string

// Categories.
const (
	CategoryReceived   Category = "received"   // the application arrived
	CategoryRejection  Category = "rejection"  // a no
	CategoryInvitation Category = "invitation" // a talk, with proposed times or a link to choose one
	CategoryQuestion   Category = "question"   // the company wants an answer, a document or a task done
	CategoryCode       Category = "code"       // a one-time code or a confirmation link for a form
	CategoryOffer      Category = "offer"      // a job offer
	CategoryOther      Category = "other"      // anything else
	CategoryFollowUp   Category = "follow_up"  // the user's question to a company that does not answer
)

// Categories lists what a user may say a mail is.
var Categories = []Category{CategoryReceived, CategoryRejection, CategoryInvitation, CategoryQuestion, CategoryOffer, CategoryOther}

// Application states a mail leads to.
const (
	StateConfirmed = "confirmed"
	StateRejected  = "rejected"
	StateInterview = "interview"
)

// effect is the application state a kind of mail proves; "" for kinds that change nothing.
func effect(k Category) string {
	switch k {
	case CategoryReceived:
		return StateConfirmed
	case CategoryRejection:
		return StateRejected
	case CategoryInvitation:
		return StateInterview
	default:
		return ""
	}
}

// Errors of the module.
var (
	ErrNotFound = errors.New("tracking record not found")
	ErrOff      = errors.New("the application mailbox is off")
	// ErrNoAnswer reports that nobody reads answers at the company's last address (no-reply) or that it never wrote.
	ErrNoAnswer = errors.New("the company has no address that takes answers")
	ErrInvalid  = errors.New("invalid input")
	// ErrTooMany reports that the user has written maxSent mails today.
	ErrTooMany = errors.New("too many mails today")
	// ErrUndone reports that there is nothing to undo any more: the application moved on.
	ErrUndone = errors.New("nothing to undo")
)

// Mail is a received mail as the rules see it.
type Mail struct {
	mail.Parsed
	UID uint32 // in the user's own mailbox
}

// Application is what a mail is compared with.
type Application struct {
	ID        uuid.UUID
	State     string
	Company   string
	Title     string
	URL       string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// inRun are the states in which a browser may wait for a code.
func (a Application) inRun() bool {
	return a.State == "running" || a.State == "needs_input" || a.State == "submitting"
}

// Content is what is kept sealed of a mail.
type Content struct {
	MessageID  string    `json:"message_id,omitempty"`
	From       string    `json:"from"` // name and address
	Subject    string    `json:"subject"`
	Address    string    `json:"address,omitempty"`  // of the sender
	ReplyTo    string    `json:"reply_to,omitempty"` // where answers go
	To         string    `json:"to,omitempty"`
	Text       string    `json:"text,omitempty"`
	Files      []string  `json:"files,omitempty"`
	References []string  `json:"references,omitempty"`
	Auth       mail.Auth `json:"auth,omitzero"`
	Code       string    `json:"code,omitempty"` // only until a form has taken it or it is too old
	Link       string    `json:"link,omitempty"`
	Language   string    `json:"language,omitempty"`
	Informal   bool      `json:"informal,omitempty"`
	// Envelope and Answers are set until the mail is read: the sender of the envelope and the mail a reply address names.
	Envelope string    `json:"envelope,omitempty"`
	Answers  uuid.UUID `json:"answers,omitzero"`
}

// Record is a mail as it is stored.
type Record struct {
	ID, UserID  uuid.UUID
	Application *uuid.UUID
	Candidates  []uuid.UUID
	Out         bool
	Via         string
	Folder      string
	Kind        Category
	Unsure      bool
	Slots       []time.Time
	Deadline    *time.Time
	Agreed      *time.Time
	State       string // what the mail made of the application
	Before      string // what it was before
	Hash        []byte
	Sealed      []byte
	HasFile     bool // the original is in the file store
	Read        bool
	CodeWaits   bool
	Delivery    string
	At          time.Time
	CreatedAt   time.Time
}

// Address is the user's address for employers.
type Address struct {
	UserID       uuid.UUID
	Local        string // the part before the @
	InForms      bool   // forms get it; off, they get the user's own address
	AutoFollowUp bool   // the question to a silent company goes out by itself
}

// MailboxAccount holds the IMAP settings of the user's own mailbox.
type MailboxAccount struct {
	UserID            uuid.UUID
	Host              string
	Port              int
	TLS               bool
	Username          string
	EncryptedPassword []byte
	Enabled           bool
	LastUID           uint32
	UIDValidity       uint32
	LastCheckedAt     *time.Time
	LastError         string
	CreatedAt         time.Time
}

// Folders of the mailbox.
const (
	FolderInbox = "inbox"
	FolderSpam  = "spam"
)

// Ways a mail came.
const (
	ViaAddress = "address" // to the application address
	ViaMailbox = "mailbox" // read from the user's own mailbox
	ViaApp     = "app"     // written in getafjob
	ViaReply   = "reply"   // written in the user's own mail program
)

// Delivery states of a mail that has to go out: forwarded to the user or sent to the company.
const (
	DeliveryNone    = ""
	DeliveryPending = "pending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
)

// Message is a mail of an application's thread, in either direction.
type Message struct {
	ID      uuid.UUID
	Out     bool
	From    string // name and address
	Subject string
	Text    string
	At      time.Time
	Kind    Category
	Slots   []time.Time // proposed times

	To       string
	Files    []string   // names of the attachments
	Deadline *time.Time // the day an answer or task is due
	Agreed   *time.Time // the time the user said yes to
	Folder   string
	Via      string
	Delivery string
	Auth     mail.Auth

	// Application is the one the mail belongs to; without it the mail waits for the user ("belongs to?") and
	// Candidates are the likely ones, best first.
	Application *uuid.UUID
	Candidates  []uuid.UUID
	Unsure      bool // the kind is only a guess: nothing was changed
	// State is what the mail made of the application; empty when it changed nothing or was undone.
	State string
	// CanAnswer: somebody reads answers to this mail.
	CanAnswer bool
}

// Open reports that the user has to say which application the mail belongs to.
func (m Message) Open() bool {
	return !m.Out && m.Folder == FolderInbox && m.Application == nil && m.Kind != CategoryOther && m.Kind != CategoryCode
}
