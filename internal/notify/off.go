package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"

	"github.com/google/uuid"
)

// Every mail of this module can be switched off from the mail itself, without signing in.

// Box seals the links that do it (crypto.Box).
type Box interface {
	Seal(name string, plaintext []byte) ([]byte, error)
	Open(name string, ciphertext []byte) ([]byte, error)
}

// EmailKinds are the kinds of mails a user can switch off.
var EmailKinds = []string{EmailKindNeedsInput, EmailKindApprovals, EmailKindSearchAlerts, EmailKindNewJobs, EmailKindDailySummary, EmailKindWeekly, EmailKindNews}

type offLink struct {
	User uuid.UUID `json:"u"`
	Kind string    `json:"k"`
}

const offName = "mail-off"

// WithOffLinks adds to each mail the link that switches its kind off.
func (s *Service) WithOffLinks(b Box) *Service { s.box = b; return s }

// OffURL is the link that switches a kind of mails off for a user; empty: there is none.
func (s *Service) OffURL(userID uuid.UUID, kind string) string { return s.offURL(userID, kind) }

func (s *Service) offURL(userID uuid.UUID, kind string) string {
	if s.box == nil || s.baseURL == "" {
		return ""
	}
	raw, err := json.Marshal(offLink{userID, kind})
	if err != nil {
		return ""
	}
	sealed, err := s.box.Seal(offName, raw)
	if err != nil {
		return ""
	}
	return s.baseURL + "/mail/off/" + base64.RawURLEncoding.EncodeToString(sealed)
}

func (s *Service) readOff(token string) (l offLink, ok bool) {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || s.box == nil {
		return l, false
	}
	raw, err := s.box.Open(offName, b)
	if err != nil || json.Unmarshal(raw, &l) != nil {
		return l, false
	}
	return l, slices.Contains(EmailKinds, l.Kind)
}

// OffKind says which mails a link switches off; false for a link that is not ours.
func (s *Service) OffKind(token string) (string, bool) {
	l, ok := s.readOff(token)
	return l.Kind, ok
}

// SwitchOff switches the mails of a link off; false for a link that is not ours.
func (s *Service) SwitchOff(ctx context.Context, token string) (bool, error) {
	l, ok := s.readOff(token)
	if !ok {
		return false, nil
	}
	if to, err := s.store.GetUserEmail(ctx, l.User); err != nil || to == "" {
		return true, nil //nolint:nilerr // the account is gone, and its mails with it
	}
	p, err := s.GetPreferences(ctx, l.User)
	if err != nil {
		return true, err
	}
	p.without(l.Kind)
	return true, s.store.SavePreferences(ctx, p)
}

// without switches one kind of mails off.
func (p *Preferences) without(kind string) {
	if p.EmailEnabled && !p.AnyEmailEvent() { // settings from before there were kinds: all of them
		p.EmailNeedsInput, p.EmailApprovals, p.EmailSearchAlerts, p.EmailDailySummary, p.EmailNewJobs = true, true, true, true, true
	}
	flags := map[string]*bool{EmailKindNeedsInput: &p.EmailNeedsInput, EmailKindApprovals: &p.EmailApprovals, EmailKindSearchAlerts: &p.EmailSearchAlerts,
		EmailKindDailySummary: &p.EmailDailySummary, EmailKindNewJobs: &p.EmailNewJobs, EmailKindWeekly: &p.EmailWeekly, EmailKindNews: &p.EmailNews}
	if f := flags[kind]; f != nil {
		*f = false
	}
	p.EmailEnabled = p.AnyEmailEvent()
}
