package privacy

import (
	"context"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/tracking"
)

// IdentityService supplies identity data and handles user lifecycle.
type IdentityService interface {
	UserByID(ctx context.Context, id uuid.UUID) (identity.User, error)
	Passkeys(ctx context.Context, userID uuid.UUID) ([]identity.PasskeyInfo, error)
	Sessions(ctx context.Context, userID uuid.UUID, currentToken string) ([]identity.SessionInfo, error)
	AuditEvents(ctx context.Context, userID uuid.UUID) ([]identity.AuditEntry, error)
	DeleteUser(ctx context.Context, userID uuid.UUID) error
	// SendDeleted confirms to the owner of an account that it is gone; contracts: a record of them stays.
	SendDeleted(ctx context.Context, u identity.User, contracts bool) error
	Cleanup(ctx context.Context) error
}

// ProfileService supplies the personal applicant profile.
type ProfileService interface {
	Get(ctx context.Context, userID uuid.UUID) (profile.Snapshot, error)
}

// StationService supplies the work history and education.
type StationService interface {
	WorkExperiences(ctx context.Context, userID uuid.UUID) ([]profile.WorkExperience, error)
	Educations(ctx context.Context, userID uuid.UUID) ([]profile.EducationStation, error)
}

// Extras are the further parts of the export; a nil field leaves its part out.
type Extras struct {
	Notes     NoteReader
	Made      MadeReader
	Searches  SearchLister
	Blocklist BlocklistReader
	Notify    NotifyReader
	Mailbox   MailboxReader
	Sites     SiteAccountLister
	Computers ComputerLister
	Wishes    WishLister
	Support   SupportReader
	MailLog   func(ctx context.Context, userID uuid.UUID) ([]MailLogSummary, error)
}

// MadeReader returns the documents made for applications (documents.ErrNotFound when there are none) and the letters the user
// changed.
type MadeReader interface {
	Sent(ctx context.Context, userID, appID uuid.UUID) (documents.Sent, error)
	Edits(ctx context.Context, userID uuid.UUID) (map[int64]documents.Letter, error)
}

// ContractKeeper knows the paid plans of a user.
type ContractKeeper interface {
	// Contracts returns the orders, cancellations and withdrawals; nil: none.
	Contracts(ctx context.Context, userID uuid.UUID) (any, error)
	// Close ends a running contract, so that nobody pays on without an account, and keeps the record the law asks for;
	// false: there is none.
	Close(ctx context.Context, userID uuid.UUID) (kept bool, err error)
}

// NoteReader returns the private notes of an application (application.ErrNotFound when there are none).
type NoteReader interface {
	GetNotes(ctx context.Context, userID, appID uuid.UUID) (application.NoteData, error)
}

// SearchLister lists the saved searches.
type SearchLister interface {
	List(ctx context.Context, userID uuid.UUID) ([]matching.SavedSearch, error)
}

// BlocklistReader lists the blocked employers and keywords.
type BlocklistReader interface {
	Blocklist(ctx context.Context, userID uuid.UUID) ([]matching.BlocklistItem, error)
}

// NotifyReader returns the notification settings.
type NotifyReader interface {
	GetPreferences(ctx context.Context, userID uuid.UUID) (notify.Preferences, error)
}

// MailboxReader returns the mails of the applications and the settings of the user's own mailbox.
type MailboxReader interface {
	GetMailbox(ctx context.Context, userID uuid.UUID) (tracking.MailboxAccount, error)
	Messages(ctx context.Context, userID uuid.UUID) ([]tracking.Message, error)
	// ExportAddress is the user's application address, "" without one.
	ExportAddress(ctx context.Context, userID uuid.UUID) (string, error)
	// PurgeFiles deletes the originals of the mails.
	PurgeFiles(ctx context.Context, userID uuid.UUID) error
}

// SiteAccountLister lists the user's accounts with employers' sites.
type SiteAccountLister interface {
	List(ctx context.Context, userID uuid.UUID) ([]portals.SiteAccount, error)
}

// ComputerLister lists the user's computers that send applications.
type ComputerLister interface {
	List(ctx context.Context, userID uuid.UUID) ([]application.Device, error)
}

// ItemService supplies answer bank and text blocks.
type ItemService interface {
	Answers(ctx context.Context, userID uuid.UUID) ([]profile.Answer, error)
	TextBlocks(ctx context.Context, userID uuid.UUID) ([]profile.TextBlock, error)
}

// DocumentService manages the user's uploaded files.
type DocumentService interface {
	List(ctx context.Context, userID uuid.UUID) ([]profile.Document, error)
	Read(ctx context.Context, userID, id uuid.UUID) (profile.Document, []byte, error)
}

// ApplicationService supplies application history and screenshot keys.
type ApplicationService interface {
	Evidence(ctx context.Context, userID, id uuid.UUID) (application.Evidence, error)
	UserApplications(ctx context.Context, userID uuid.UUID) ([]application.ApplicationSummary, error)
	UserScreenshots(ctx context.Context, userID uuid.UUID) ([]string, error)
	// Deleting stops everything that would still be sent for the user, or allows it again.
	Deleting(ctx context.Context, userID uuid.UUID, on bool) error
	Settings(ctx context.Context, userID uuid.UUID) (application.Settings, error)
	PurgeExpiredScreenshots(ctx context.Context, blobs application.ScreenshotDeleter) (int, error)
}

// MatchingService supplies matched postings.
type MatchingService interface {
	UserMatches(ctx context.Context, userID uuid.UUID) ([]matching.MatchSummary, error)
}

// KeyManager handles cryptographic shredding of per-user keys.
type KeyManager interface {
	Forget(ctx context.Context, userID uuid.UUID) (bool, error)
}

// BlobStore removes stored files and screenshots.
type BlobStore interface {
	Delete(ctx context.Context, userID uuid.UUID, key string) error
}

// SupportReader returns the conversations with support and their files by name.
type SupportReader interface {
	Conversations(ctx context.Context, userID uuid.UUID) ([]ConversationSummary, map[string][]byte, error)
	PurgeFiles(ctx context.Context, userID uuid.UUID) error
}

// WishLister lists what the user told the agent in a sentence.
type WishLister interface {
	Wishes(ctx context.Context, userID uuid.UUID) ([]WishSummary, error)
}
