package privacy

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/documents"
)

// ExportData is the complete portable data dump of a user.
type ExportData struct {
	ExportedAt      time.Time            `json:"exported_at"`
	User            UserSummary          `json:"user"`
	Passkeys        []PasskeySummary     `json:"passkeys,omitempty"`
	Sessions        []SessionSummary     `json:"sessions,omitempty"`
	Profile         any                  `json:"profile,omitempty"`
	Preferences     any                  `json:"preferences,omitempty"`
	WorkExperiences any                  `json:"work_experiences,omitempty"`
	Educations      any                  `json:"educations,omitempty"`
	Answers         []AnswerSummary      `json:"answers,omitempty"`
	Texts           []TextSummary        `json:"texts,omitempty"`
	Documents       []DocumentSummary    `json:"documents,omitempty"`
	Matches         []MatchSummary       `json:"matches,omitempty"`
	Applications    []ApplicationSummary `json:"applications,omitempty"`
	Settings        SettingsSummary      `json:"settings,omitempty"`
	SavedSearches   []SearchSummary      `json:"saved_searches,omitempty"`
	// Letters are the user's own versions of letters, by job.
	Letters       map[int64]documents.Letter `json:"letters,omitempty"`
	Blocklist     []BlocklistSummary         `json:"blocklist,omitempty"`
	Notifications any                        `json:"notifications,omitempty"`
	Mailbox       *MailboxSummary            `json:"mailbox,omitempty"`
	MailAddress   string                     `json:"mail_address,omitempty"`
	Mails         []MailSummary              `json:"mails,omitempty"`
	SiteAccounts  []SiteAccountSummary       `json:"site_accounts,omitempty"`
	Computers     []ComputerSummary          `json:"computers,omitempty"`
	Wishes        []WishSummary              `json:"wishes,omitempty"`
	Support       []ConversationSummary      `json:"support,omitempty"`
	// MailLog are the mails getafjob sent them in the last 30 days: kind, time and whether they arrived.
	MailLog     []MailLogSummary `json:"mail_log,omitempty"`
	Contracts   any              `json:"contracts,omitempty"`
	AuditEvents []AuditSummary   `json:"audit_events,omitempty"`
}

// UserSummary holds user account basics.
type UserSummary struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	Locale      string    `json:"locale"`
	CreatedAt   time.Time `json:"created_at"`
}

// PasskeySummary holds passkey metadata without secret credentials.
type PasskeySummary struct {
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at,omitempty"`
}

// SessionSummary holds session metadata.
type SessionSummary struct {
	Device     string    `json:"device,omitempty"`
	Method     string    `json:"method"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// AnswerSummary is one entry in the answer bank.
type AnswerSummary struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// TextSummary is one reusable text block.
type TextSummary struct {
	Name     string `json:"name"`
	Language string `json:"language,omitempty"`
	Body     string `json:"body"`
}

// DocumentSummary holds document metadata.
type DocumentSummary struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	Mime      string    `json:"mime"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// MatchSummary holds matched job postings.
type MatchSummary struct {
	JobID      int64     `json:"job_id"`
	Title      string    `json:"title"`
	Company    string    `json:"company"`
	Location   string    `json:"location"`
	Workplace  string    `json:"workplace"`
	Score      int       `json:"score"`
	Decision   string    `json:"decision"`
	Reasons    any       `json:"reasons,omitempty"`
	ComputedAt time.Time `json:"computed_at"`
}

// ApplicationSummary holds application history.
type ApplicationSummary struct {
	ID        uuid.UUID      `json:"id"`
	JobID     int64          `json:"job_id"`
	State     string         `json:"state"`
	Company   string         `json:"company"`
	Title     string         `json:"title"`
	Location  string         `json:"location"`
	URL       string         `json:"url,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	Events    []EventSummary `json:"events,omitempty"`
	Notes     *NoteSummary   `json:"notes,omitempty"`
	// Sent are the letter and the CV made for the application.
	Sent *documents.Sent `json:"sent,omitempty"`
	// Filled is what was entered into the employer's form.
	Filled []FieldSummary `json:"filled,omitempty"`
}

// FieldSummary is a form field with the value entered and where it came from.
type FieldSummary struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// NoteSummary holds the user's private notes on an application.
type NoteSummary struct {
	Notes           string     `json:"notes,omitempty"`
	SalaryDiscussed string     `json:"salary_discussed,omitempty"`
	InterviewAt     *time.Time `json:"interview_at,omitempty"`
	FollowUpAt      *time.Time `json:"follow_up_at,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// SearchSummary is a saved search.
type SearchSummary struct {
	Name  string `json:"name"`
	Query string `json:"query"`
	Alert bool   `json:"alert"`
}

// BlocklistSummary is a blocked employer or keyword.
type BlocklistSummary struct {
	Kind      string    `json:"kind"`
	Pattern   string    `json:"pattern"`
	CreatedAt time.Time `json:"created_at"`
}

// MailboxSummary is the inbox tracking setup without its password.
type MailboxSummary struct {
	Host          string     `json:"host"`
	Port          int        `json:"port"`
	Username      string     `json:"username"`
	Enabled       bool       `json:"enabled"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
}

// MailLogSummary is a mail getafjob sent to the user.
type MailLogSummary struct {
	Kind   string    `json:"kind"`
	At     time.Time `json:"at"`
	Result string    `json:"result"`
}

// WishSummary is a sentence the user told the agent.
type WishSummary struct {
	Said   string    `json:"said"`
	At     time.Time `json:"at"`
	Undone bool      `json:"undone"`
}

// SiteAccountSummary is an account getafjob created with an employer's site. The password is part of the export: without
// it the user could not use the account themselves.
type SiteAccountSummary struct {
	Site      string    `json:"site"`
	Login     string    `json:"login"`
	Password  string    `json:"password"`
	CreatedAt time.Time `json:"created_at"`
}

// ComputerSummary is a computer of the user that sends applications.
type ComputerSummary struct {
	Name      string    `json:"name"`
	System    string    `json:"system"`
	Connected time.Time `json:"connected_at"`
	LastSeen  time.Time `json:"last_seen_at"`
}

// MailSummary is a mail from or to a company.
type MailSummary struct {
	ApplicationID *uuid.UUID `json:"application_id,omitempty"`
	Sent          bool       `json:"sent"` // by the user
	From          string     `json:"from"`
	To            string     `json:"to,omitempty"`
	Subject       string     `json:"subject"`
	Text          string     `json:"text"`
	Files         []string   `json:"files,omitempty"`
	At            time.Time  `json:"at"`
	Kind          string     `json:"kind"`
	Folder        string     `json:"folder"`
}

// ConversationSummary is a conversation with support.
type ConversationSummary struct {
	Number   int64                   `json:"number"`
	Topic    string                  `json:"topic"`
	OpenedAt time.Time               `json:"opened_at"`
	Messages []SupportMessageSummary `json:"messages"`
}

// SupportMessageSummary is a message of a conversation with support, or something that happened there.
type SupportMessageSummary struct {
	From  string    `json:"from"` // customer, operator or system
	Text  string    `json:"text,omitempty"`
	Event string    `json:"event,omitempty"`
	Files []string  `json:"files,omitempty"` // names in the archive
	At    time.Time `json:"at"`
}

// EventSummary is one timeline event of an application.
type EventSummary struct {
	Event string         `json:"event"`
	From  string         `json:"from"`
	To    string         `json:"to"`
	Actor string         `json:"actor"`
	At    time.Time      `json:"at"`
	Data  map[string]any `json:"data,omitempty"`
}

// SettingsSummary holds user configuration.
type SettingsSummary struct {
	AutonomyLevel    string          `json:"autonomy_level,omitempty"`
	DailyLimit       int             `json:"daily_limit,omitempty"`
	RunnerChoice     string          `json:"runner_choice,omitempty"`
	EasyApplyEnabled bool            `json:"easy_apply_enabled,omitempty"`
	Portals          []PortalSummary `json:"portals,omitempty"`
}

// PortalSummary holds portal session metadata.
type PortalSummary struct {
	Portal     string    `json:"portal"`
	Status     string    `json:"status"`
	LastUsedAt time.Time `json:"last_used_at,omitempty"`
}

// AuditSummary holds audit log entries for the user.
type AuditSummary struct {
	Actor     string         `json:"actor"`
	Code      string         `json:"code"`
	Params    map[string]any `json:"params,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// WriteArchive builds a standard ZIP archive containing formatted JSON files and decrypted documents.
func WriteArchive(w io.Writer, data ExportData, files map[string][]byte) error {
	zw := zip.NewWriter(w)
	defer zw.Close()

	writeJSON := func(name string, v any) error {
		fw, err := zw.Create(name)
		if err != nil {
			return fmt.Errorf("create zip entry %s: %w", name, err)
		}
		enc := json.NewEncoder(fw)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}

	if err := writeJSON("profile.json", map[string]any{
		"user":             data.User,
		"profile":          data.Profile,
		"preferences":      data.Preferences,
		"work_experiences": data.WorkExperiences,
		"saved_searches":   data.SavedSearches,
		"blocklist":        data.Blocklist,
		"educations":       data.Educations,
		"answers":          data.Answers,
		"texts":            data.Texts,
		"letters":          data.Letters,
		"documents":        data.Documents,
	}); err != nil {
		return err
	}

	if err := writeJSON("applications.json", data.Applications); err != nil {
		return err
	}

	if err := writeJSON("matches.json", data.Matches); err != nil {
		return err
	}

	if err := writeJSON("settings.json", map[string]any{
		"settings":      data.Settings,
		"notifications": data.Notifications,
		"mailbox":       data.Mailbox,
		"mail_address":  data.MailAddress,
		"mails":         data.Mails,
		"site_accounts": data.SiteAccounts,
		"computers":     data.Computers,
		"wishes":        data.Wishes,
		"mail_log":      data.MailLog,
		"passkeys":      data.Passkeys,
		"sessions":      data.Sessions,
		"contracts":     data.Contracts,
	}); err != nil {
		return err
	}

	if err := writeJSON("audit_events.json", data.AuditEvents); err != nil {
		return err
	}

	for filename, content := range files {
		fw, err := zw.Create("documents/" + filename)
		if err != nil {
			return fmt.Errorf("create doc entry %s: %w", filename, err)
		}
		if _, err := fw.Write(content); err != nil {
			return fmt.Errorf("write doc entry %s: %w", filename, err)
		}
	}

	return nil
}
