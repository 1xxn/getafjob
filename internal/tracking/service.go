package tracking

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Service orchestrates inbox tracking, mailbox configuration, and status suggestions.
type Service struct {
	store  Store
	client MailboxClient
	cipher PasswordCipher
	apps   ApplicationUpdater
	now    func() time.Time
}

// NewService returns a new tracking service.
func NewService(store Store, client MailboxClient, cipher PasswordCipher, apps ApplicationUpdater) *Service {
	return &Service{
		store:  store,
		client: client,
		cipher: cipher,
		apps:   apps,
		now:    time.Now,
	}
}

// SetNow overrides the time source (used in tests).
func (s *Service) SetNow(now func() time.Time) {
	s.now = now
}

// SaveMailbox updates or creates mailbox settings for the user.
func (s *Service) SaveMailbox(ctx context.Context, userID uuid.UUID, host string, port int, tls bool, username, password string, enabled bool) error {
	host = strings.TrimSpace(host)
	username = strings.TrimSpace(username)
	if host == "" {
		return errors.New("mailbox host is required")
	}
	if username == "" {
		return errors.New("mailbox username is required")
	}
	if port <= 0 {
		port = 993
	}

	var encPass []byte
	if password != "" {
		sealed, err := s.cipher.SealPassword(ctx, userID, password)
		if err != nil {
			return fmt.Errorf("sealing password: %w", err)
		}
		encPass = sealed
	} else {
		existing, err := s.store.GetMailbox(ctx, userID)
		if err != nil {
			return errors.New("password is required for new mailbox")
		}
		encPass = existing.EncryptedPassword
	}

	now := s.now()
	acc := MailboxAccount{
		UserID:            userID,
		Host:              host,
		Port:              port,
		TLS:               tls,
		Username:          username,
		EncryptedPassword: encPass,
		Enabled:           enabled,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	return s.store.SaveMailbox(ctx, acc)
}

// GetMailbox returns the configured mailbox settings of the user.
func (s *Service) GetMailbox(ctx context.Context, userID uuid.UUID) (MailboxAccount, error) {
	return s.store.GetMailbox(ctx, userID)
}

// TestConnection checks whether IMAP credentials connect successfully.
func (s *Service) TestConnection(ctx context.Context, userID uuid.UUID, host string, port int, tls bool, username, password string) error {
	if port <= 0 {
		port = 993
	}
	if password == "" {
		existing, err := s.store.GetMailbox(ctx, userID)
		if err != nil {
			return errors.New("password is required")
		}
		opened, err := s.cipher.OpenPassword(ctx, userID, existing.EncryptedPassword)
		if err != nil {
			return fmt.Errorf("opening stored password: %w", err)
		}
		password = opened
	}

	acc := MailboxAccount{
		UserID:   userID,
		Host:     host,
		Port:     port,
		TLS:      tls,
		Username: username,
	}
	return s.client.TestConnection(ctx, acc, password)
}

// CheckMailbox fetches new emails from the user's mailbox read-only, classifies them,
// and records status suggestions for active applications.
func (s *Service) CheckMailbox(ctx context.Context, userID uuid.UUID) ([]StatusSuggestion, error) {
	acc, err := s.store.GetMailbox(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if !acc.Enabled {
		return nil, nil
	}

	pass, err := s.cipher.OpenPassword(ctx, userID, acc.EncryptedPassword)
	if err != nil {
		now := s.now()
		_ = s.store.UpdateMailboxCursor(ctx, userID, acc.LastUID, acc.UIDValidity, now, "decryption failed: "+err.Error())
		return nil, fmt.Errorf("decrypting password: %w", err)
	}

	messages, newUID, newValidity, err := s.client.FetchNewMessages(ctx, acc, pass)
	now := s.now()
	if err != nil {
		_ = s.store.UpdateMailboxCursor(ctx, userID, acc.LastUID, acc.UIDValidity, now, err.Error())
		return nil, fmt.Errorf("fetching mail: %w", err)
	}

	apps, err := s.store.ListActiveApplications(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing active applications: %w", err)
	}

	var created []StatusSuggestion
	for _, msg := range messages {
		cat, classReasons := Classify(msg)
		// Security codes: NEVER processed into suggestions or read by runners (ADR 0015).
		if cat == CategorySecurityCode || cat == CategoryOther {
			continue
		}

		targetState, ok := SuggestedState(cat)
		if !ok {
			continue
		}

		matchedApp, matchReasons := MatchApplication(msg, apps)
		if matchedApp == nil {
			continue
		}

		// Only suggest what the state machine allows from where the application stands (no step back).
		if matchedApp.CurrentState == targetState || (s.apps != nil && !s.apps.Allowed(matchedApp.CurrentState, targetState)) {
			continue
		}

		sug := StatusSuggestion{
			ID:             uuid.New(),
			UserID:         userID,
			ApplicationID:  matchedApp.ID,
			MessageUID:     msg.UID,
			MessageID:      msg.MessageID,
			MessageFrom:    msg.From,
			MessageSubject: msg.Subject,
			MessageDate:    msg.Date,
			Category:       cat,
			SuggestedState: targetState,
			Reasons:        append(classReasons, matchReasons...),
			Status:         SuggestionPending,
			CreatedAt:      now,
			UpdatedAt:      now,
			Company:        matchedApp.Company,
			JobTitle:       matchedApp.Title,
			CurrentState:   matchedApp.CurrentState,
		}

		sealed, err := s.cipher.SealMail(ctx, userID, sug.ID, MailMeta{MessageID: msg.MessageID, From: msg.From, Subject: msg.Subject})
		if err != nil {
			return nil, fmt.Errorf("sealing mail data: %w", err)
		}
		sug.SealedMail = sealed
		// A receipt for an application that was sent tells nothing new, it only proves it arrived: no need to ask.
		if cat == CategoryReceived && s.apps != nil {
			if err := s.apps.Transition(ctx, userID, matchedApp.ID, targetState, map[string]any{
				"via": "mail", "suggestion": sug.ID.String()}); err == nil {
				sug.Status, sug.CurrentState = SuggestionAccepted, targetState
				matchedApp.CurrentState = targetState
			}
		}
		if err := s.store.CreateSuggestion(ctx, sug); err != nil {
			return nil, fmt.Errorf("creating suggestion: %w", err)
		}
		if sug.Status == SuggestionAccepted {
			if err := s.store.SetSuggestionStatus(ctx, userID, sug.ID, SuggestionAccepted); err != nil {
				return nil, fmt.Errorf("accepting suggestion: %w", err)
			}
		}
		created = append(created, sug)
	}

	if err := s.store.UpdateMailboxCursor(ctx, userID, newUID, newValidity, now, ""); err != nil {
		return nil, fmt.Errorf("updating cursor: %w", err)
	}

	return created, nil
}

// CheckAllMailboxes checks every enabled mailbox in the system.
func (s *Service) CheckAllMailboxes(ctx context.Context) (int, error) {
	mailboxes, err := s.store.ListEnabledMailboxes(ctx)
	if err != nil {
		return 0, err
	}

	checked := 0
	for _, m := range mailboxes {
		if _, err := s.CheckMailbox(ctx, m.UserID); err != nil {
			// Log or continue so one failing mailbox does not block others
			continue
		}
		checked++
	}
	return checked, nil
}

// AcceptSuggestion transitions the application to the suggested state and marks the suggestion accepted.
func (s *Service) AcceptSuggestion(ctx context.Context, userID, suggestionID uuid.UUID) error {
	sug, err := s.store.Suggestion(ctx, userID, suggestionID)
	if err != nil {
		return err
	}
	if sug.Status != SuggestionPending {
		return ErrInvalidSuggestion
	}

	if s.apps != nil {
		// The mail's sender and IDs stay sealed with the suggestion; the event only names it.
		if err := s.apps.Transition(ctx, userID, sug.ApplicationID, sug.SuggestedState, map[string]any{
			"via":        "mail_suggestion",
			"suggestion": sug.ID.String(),
		}); err != nil {
			return fmt.Errorf("transitioning application: %w", err)
		}
	}

	return s.store.SetSuggestionStatus(ctx, userID, suggestionID, SuggestionAccepted)
}

// DismissSuggestion dismisses a status suggestion.
func (s *Service) DismissSuggestion(ctx context.Context, userID, suggestionID uuid.UUID) error {
	return s.store.SetSuggestionStatus(ctx, userID, suggestionID, SuggestionDismissed)
}

// Suggestions returns suggestions for the user, optionally filtered by status ("pending", "accepted", "dismissed").
func (s *Service) Suggestions(ctx context.Context, userID uuid.UUID, status string) ([]StatusSuggestion, error) {
	list, err := s.store.Suggestions(ctx, userID, status)
	if err != nil {
		return nil, err
	}
	return list, s.openAll(ctx, list)
}

// SuggestionsForApplication returns all suggestions for a specific application.
func (s *Service) SuggestionsForApplication(ctx context.Context, userID, appID uuid.UUID) ([]StatusSuggestion, error) {
	list, err := s.store.SuggestionsForApplication(ctx, userID, appID)
	if err != nil {
		return nil, err
	}
	return list, s.openAll(ctx, list)
}

// openAll fills the mail data of suggestions from their sealed record; rows from before sealing keep their plain
// columns until the worker seals them.
func (s *Service) openAll(ctx context.Context, list []StatusSuggestion) error {
	for i := range list {
		sg := &list[i]
		if sg.SealedMail == nil {
			continue
		}
		m, err := s.cipher.OpenMail(ctx, sg.UserID, sg.ID, sg.SealedMail)
		if err != nil {
			return fmt.Errorf("opening mail data: %w", err)
		}
		sg.MessageID, sg.MessageFrom, sg.MessageSubject = m.MessageID, m.From, m.Subject
	}
	return nil
}

// SealUnsealed seals the mail data of suggestions stored before sealing (#578) and blanks their plain columns; it
// returns how many it sealed. The worker runs it until none are left.
func (s *Service) SealUnsealed(ctx context.Context) (int, error) {
	list, err := s.store.UnsealedSuggestions(ctx)
	if err != nil {
		return 0, err
	}
	for i, sg := range list {
		sealed, err := s.cipher.SealMail(ctx, sg.UserID, sg.ID, MailMeta{MessageID: sg.MessageID, From: sg.MessageFrom, Subject: sg.MessageSubject})
		if err == nil {
			err = s.store.SealSuggestion(ctx, sg.UserID, sg.ID, sealed)
		}
		if err != nil {
			return i, fmt.Errorf("seal suggestion %s: %w", sg.ID, err)
		}
	}
	return len(list), nil
}
