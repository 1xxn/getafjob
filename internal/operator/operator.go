// Package operator is the foundation of the console: the settings the operator changes while the service runs, the log
// of everything operators do, what may be seen of customers and applications (states and figures, never contents), the
// figures per day, errors and mails, alerts and announcements.
//
// Everything here reads across all accounts. Callers check the role first; the web package does that in one place
// (operatorRoute).
package operator

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Errors callers tell apart.
var (
	ErrNotFound = errors.New("operator: not found")
)

// InvalidError names the field that cannot be saved and why, as a code the page puts into words.
type InvalidError struct{ Field, Reason string }

func (e *InvalidError) Error() string { return "operator: " + e.Field + ": " + e.Reason }

// Reasons of an InvalidError.
const (
	ReasonRange    = "range"    // a number out of bounds
	ReasonUnknown  = "unknown"  // no such choice
	ReasonMissing  = "missing"  // something required is empty
	ReasonOperator = "operator" // needs the name, address and mail of the operator
	ReasonMail     = "mail"     // needs a mail server
	ReasonOrder    = "order"    // ends before it begins
)

// Options are what the service needs to know of the installation.
type Options struct {
	Defaults Settings          // from the environment
	Names    map[string]string // the environment variable behind a setting, by its key
	Server   []ServerSetting   // what only the server can change
	Mail     bool              // a mail server is configured
	// Use is what a customer has used of their allowance (0: no limit), as the applications count it.
	Use     func(ctx context.Context, userID uuid.UUID) (used, limit int, err error)
	Billing bool                       // plans are sold
	Stop    func(reason string) string // the code behind the reason an application stopped (application.StopOf)
	Version string                     // of the program, stored with errors
	Zone    *time.Location             // days begin there; nil: UTC
	Now     func() time.Time
}

// Service is what the console and the other packages use.
type Service struct {
	store Store
	o     Options

	mu     sync.Mutex // guards the fields up to signs
	cached Current
	read   time.Time
	signs  map[string]signed

	counts  counter
	sources []AlertSource
	figures []FigureSource
}

// New returns the service.
func New(store Store, o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Zone == nil {
		o.Zone = time.UTC
	}
	return &Service{store: store, o: o}
}

func (s *Service) now() time.Time { return s.o.Now() }

// Page sizes of the lists.
const (
	pageDefault = 25
	pageMax     = 100
)

func pageSize(n int) int {
	if n <= 0 {
		return pageDefault
	}
	return min(n, pageMax)
}

// Store is the database side; everything runs in the system context.
type Store interface {
	SettingsStore
	LogStore
	GiftStore
	CustomerStore
	ApplicationStore
	DayStore
	FaultStore
	AlertStore
	AnnouncementStore
}

// known turns the nil UUID of the command line into no account.
func known(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// SettingsStore keeps what the operator changed.
type SettingsStore interface {
	Settings(ctx context.Context) ([]Stored, error)
	// ChangeSettings runs change with the stored rows under a lock, saves what it returns (a nil Value removes the row)
	// and writes the entry, all or nothing. No rows: nothing changed and nothing is written.
	ChangeSettings(ctx context.Context, by *uuid.UUID, at time.Time, change func([]Stored) ([]Stored, Entry, error)) error
}
