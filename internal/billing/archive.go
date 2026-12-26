package billing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Archived is what stays of the contracts of a deleted account: who had them, what was ordered, paid, declared and
// agreed to. Nothing of what they did with the service.
type Archived struct {
	Name       string       `json:"name"`
	Email      string       `json:"email"`
	CustomerID string       `json:"customer_id,omitempty"` // at the provider
	DeletedAt  time.Time    `json:"deleted_at"`
	Accepted   []Acceptance `json:"accepted,omitempty"`
	Bills      []RecordBill `json:"bills,omitempty"`
	Record

	EndsAt time.Time `json:"-"` // deleted then
}

// Acceptance is a version of the terms someone agreed to.
type Acceptance struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
}

// RecordBill is a bill as the provider has it.
type RecordBill struct {
	Number string    `json:"number"`
	Cents  int       `json:"cents"`
	Paid   bool      `json:"paid"`
	At     time.Time `json:"at"`
}

// DefaultYears is how long the record stays unless the operator sets another time.
const DefaultYears = 8

// archive writes the record of an account that is about to be deleted; without an order or a declaration there is none.
// It may run again.
func (s *Service) archive(ctx context.Context, userID uuid.UUID) (bool, error) {
	r, err := s.Record(ctx, userID)
	if err != nil || len(r.Orders)+len(r.Declarations) == 0 {
		return false, err
	}
	c, err := s.Users.Contact(ctx, userID)
	if err != nil {
		return false, err
	}
	a := Archived{Name: c.Name, Email: c.Email, DeletedAt: s.now(), Record: r}
	if a.Accepted, err = s.Users.Accepted(ctx, userID); err != nil {
		return false, err
	}
	if a.CustomerID, err = s.Store.CustomerID(ctx, userID); err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	if s.Enabled() {
		bills, err := s.Invoices(ctx, userID)
		if err != nil {
			return false, err
		}
		for _, b := range bills {
			a.Bills = append(a.Bills, RecordBill{Number: b.Number, Cents: b.Cents, Paid: b.Paid, At: b.CreatedAt})
		}
	}
	years := DefaultYears
	if s.Years != nil {
		if years, err = s.Years(ctx); err != nil {
			return false, err
		}
	}
	// As the law counts such periods: from the end of the calendar year.
	a.EndsAt = time.Date(a.DeletedAt.In(s.Zone).Year()+years+1, 1, 1, 0, 0, 0, 0, s.Zone)
	return true, s.Store.AddArchive(ctx, userID, a)
}

// Archived finds the records of deleted accounts by the address they had.
func (s *Service) Archived(ctx context.Context, email string) ([]Archived, error) {
	return s.Store.Archived(ctx, email)
}
