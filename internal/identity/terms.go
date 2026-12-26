package identity

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Terms are the terms as they were shown to someone.
type Terms struct {
	Version string
	Locale  i18n.Locale
	Text    string
}

// AcceptedTerms is a version someone agreed to. Without a Text it is from before the texts were kept.
type AcceptedTerms struct {
	Terms
	At time.Time
}

// TermsStore keeps what was agreed to.
type TermsStore interface {
	// AcceptTerms stores the text once and that the user agreed to it; a version counts once.
	AcceptTerms(ctx context.Context, userID uuid.UUID, t Terms, h Hash, at time.Time, audit AuditEvent) error
	AcceptedTerms(ctx context.Context, userID uuid.UUID) ([]AcceptedTerms, error) // newest first
}

// AcceptTerms records that a user agreed to the terms, with the text they saw. What they agreed to before stays on record.
func (s *Service) AcceptTerms(ctx context.Context, userID uuid.UUID, t Terms) error {
	return s.store.AcceptTerms(ctx, userID, t, sha256.Sum256([]byte(t.Version+"\n"+t.Text)), s.now(),
		AuditEvent{UserID: &userID, Actor: "user", Code: "identity.terms_accepted", Params: map[string]any{"version": t.Version}})
}

// AcceptedTerms are the versions a user agreed to, newest first.
func (s *Service) AcceptedTerms(ctx context.Context, userID uuid.UUID) ([]AcceptedTerms, error) {
	return s.store.AcceptedTerms(ctx, userID)
}
