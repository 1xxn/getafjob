// Package support is the conversation between customers and the people who run the instance. A conversation is a chat
// while both sides are there and a ticket when one is not: the same thread and number. Customers write in the app, by mail
// or, without an account, from the pages for visitors.
package support

import (
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Errors a caller can explain to the person in front of the page.
var (
	ErrNotFound = errors.New("support: not found")
	ErrOff      = errors.New("support: off")
	ErrEmpty    = errors.New("support: no text")
	ErrTooLong  = errors.New("support: text too long")
	ErrTooMany  = errors.New("support: too many messages")
	ErrFile     = errors.New("support: file not accepted")
	ErrAddress  = errors.New("support: no usable address")
	// ErrKnown reports a mail that came in before.
	ErrKnown = errors.New("support: mail is there already")
)

// Limits. Nobody with a question reaches them.
const (
	MaxText  = 5000    // characters of a message
	MaxFile  = 5 << 20 // bytes of a file
	MaxFiles = 3       // of a message
	MaxName  = 100     // characters of a visitor's name

	maxOpenedByUser    = 10 // conversations in a day
	maxOpenedByAddress = 3
	maxOpenedByNetwork = 10
	maxUnconfirmed     = 300 // mails with a link to visitors in a day, for the whole instance
	maxPerHour         = 60  // messages of a customer in one conversation
	maxMailsPerDay     = 30  // of a customer in one conversation

	// LookTime is how long support may look at an application the customer released.
	LookTime = 24 * time.Hour
	// KeepClosed is how long a conversation is kept after it was closed.
	KeepClosed      = 365 * 24 * time.Hour
	keepUnconfirmed = 3 * 24 * time.Hour
	keepNetworks    = 2 * 24 * time.Hour
	closeSilent     = 14 * 24 * time.Hour // a customer who does not come back has their answer

	// readingAlong is how long an answer waits before it goes out by mail: who reads it on the page needs no mail.
	readingAlong = 90 * time.Second
	// connected is how long an operator counts as there after their page was last heard of (web: every 20 seconds).
	connected = 50 * time.Second
	// enough answers in the last days make a promise about when the next one comes.
	enough     = 10
	recentDays = 30 * 24 * time.Hour
)

// Topic is what a conversation is about.
type Topic string

// Topics a customer chooses from.
const (
	TopicApplication Topic = "application"
	TopicAgent       Topic = "agent"
	TopicAccount     Topic = "account"
	TopicBilling     Topic = "billing"
	TopicPrivacy     Topic = "privacy"
	TopicOther       Topic = "other"
)

// Topics lists them in the order they are offered.
var Topics = []Topic{TopicApplication, TopicAgent, TopicAccount, TopicBilling, TopicPrivacy, TopicOther}

func (t Topic) known() Topic {
	if slices.Contains(Topics, t) {
		return t
	}
	return TopicOther
}

// State says who has to do something next.
type State string

// States of a conversation.
const (
	Unconfirmed State = "unconfirmed" // a visitor has not opened the link in their mail yet; operators do not see it
	New         State = "new"         // nobody has answered yet
	WaitsForUs  State = "us"
	WaitsForYou State = "them" // for the customer
	Done        State = "done"
)

// Kind is who wrote a message.
type Kind string

// Kinds of messages. A note is for operators only.
const (
	FromCustomer Kind = "customer"
	FromOperator Kind = "operator"
	Note         Kind = "note"
	System       Kind = "system" // something that happened; Content.Code says what
)

// Codes of what happened.
const (
	CodeBegun   = "begun"   // support wrote first
	CodeAllowed = "allowed" // the customer lets support look at the application
	CodeRevoked = "revoked"
	CodeLooked  = "looked" // support looked at it
	CodeSolved  = "solved" // closed by the customer
	CodeClosed  = "closed" // closed by support
	CodeSilent  = "silent" // closed because the customer did not write for long

	// CodeLeftOut stands with a mail that had an attachment we do not take.
	CodeLeftOut = "left_out"
)

// States of the mail with an answer.
const (
	MailPending = "pending"
	MailSent    = "sent"
	MailRead    = "read" // read on the page, no mail needed
	MailFailed  = "failed"
)

// Who is the customer of a call: a user, or a visitor who holds the link to one conversation.
type Who struct {
	User    uuid.UUID
	Visitor uuid.UUID // the conversation; only without User
}

// Visitor is somebody without an account.
type Visitor struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// File is a picture or a PDF with a message.
type File struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Mime string    `json:"mime"`
	Size int       `json:"size"`
	Data []byte    `json:"-"` // only on the way in and out
}

// Picture reports that the file can be shown on the page.
func (f File) Picture() bool { return f.Mime != "application/pdf" }

// Content is the sealed part of a message.
type Content struct {
	Text  string `json:"text,omitempty"`
	Code  string `json:"code,omitempty"`
	Name  string `json:"name,omitempty"`  // of the operator, as the customer sees it
	From  string `json:"from,omitempty"`  // the address of a mail that is not the customer's own
	Files []File `json:"files,omitempty"` // without Data
}

// Message is one entry of a thread.
type Message struct {
	ID    uuid.UUID
	Kind  Kind
	Actor uuid.UUID // the operator; only operators see it
	At    time.Time
	Mail  string // state of the mail with it
	Content
}

// Conversation is a thread without its messages.
type Conversation struct {
	ID             uuid.UUID
	Number         int64
	User           uuid.UUID // zero: a visitor
	Visitor        Visitor
	Locale         i18n.Locale
	Topic          Topic
	Application    uuid.UUID // zero: none
	State          State
	Assigned       uuid.UUID
	OpenedAt       time.Time
	LastAt         time.Time
	WaitingSince   time.Time // zero: nobody waits for us
	FirstAnswerAt  time.Time
	ClosedAt       time.Time
	Helpful        *bool // the customer's word at the end
	CustomerReadAt time.Time
	OperatorReadAt time.Time
	Unread         int // messages of the other side since the reader last looked

	// For operators.
	Name, Email string // of the customer
	Assignee    string
}

// Who is the customer of the conversation.
func (c Conversation) Who() Who {
	if c.User != uuid.Nil {
		return Who{User: c.User}
	}
	return Who{Visitor: c.ID}
}

// Thread is a conversation with its messages, the oldest first.
type Thread struct {
	Conversation
	Messages  []Message
	LookUntil time.Time // until when support may look at the application; zero: not allowed
}

// Promise is what a customer hears about when an answer comes.
type Promise struct {
	Here   bool          // somebody is there now
	Within time.Duration // three of four first answers of the last 30 days came within; zero: not enough of them to say
}

// Filter selects conversations for the operators' list.
type Filter struct {
	States   []State // empty: all
	User     uuid.UUID
	Assigned uuid.UUID
	Topic    Topic
	Query    string // a number, a name or an address
	Page     int    // from 0
	PerPage  int    // empty: 25
}

// Inbox is a page of the operators' list.
type Inbox struct {
	List   []Conversation
	More   bool
	Counts map[State]int // of all conversations
}

// Report is how support does.
type Report struct {
	Open         int           // new and waiting for us
	Late         int           // of these, waiting for more than a working day
	WaitingSince time.Time     // the one that waits longest; zero: none
	Answered     int           // first answers in the last 30 days
	Half, Most   time.Duration // half of them, and three of four, came within
	Yes, No      int           // "Did this help?" in the last 30 days
}

// Day is what happened on one day, counted by when conversations began.
type Day struct {
	Day              string // 2006-01-02
	Opened, Answered int
	Half             time.Duration // half of the first answers came within
}

// Snippet is a saved answer.
type Snippet struct {
	ID     uuid.UUID
	Title  string
	EN, DE string
}

// Text is the answer in a language, or in the other one when it is missing there.
func (s Snippet) Text(l i18n.Locale) string {
	if l == i18n.DE && s.DE != "" || s.EN == "" {
		return s.DE
	}
	return s.EN
}

// workingTime is how much time between two moments lies on Monday to Friday.
func workingTime(from, to time.Time, zone *time.Location) time.Duration {
	from, to = from.In(zone), to.In(zone)
	var sum time.Duration
	for from.Before(to) {
		next := time.Date(from.Year(), from.Month(), from.Day()+1, 0, 0, 0, 0, zone)
		if next.After(to) {
			next = to
		}
		if d := from.Weekday(); d != time.Saturday && d != time.Sunday {
			sum += next.Sub(from)
		}
		from = next
	}
	return sum
}

// Events for the open pages of both sides.
const (
	EventMessage = "message" // something was written, or a state changed
	EventRead    = "read"
	EventTyping  = "typing" // events.Typing
	EventHere    = "here"   // somebody came or left
)
