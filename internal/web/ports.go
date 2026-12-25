package web

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/wishes"
)

// What other modules add to the pages. Every part is optional: without it a page leaves its place out.

// Foresight looks at the forms of the user's jobs before the agent chooses (foresight.Service).
type Foresight interface {
	Outlook(ctx context.Context, userID uuid.UUID) (foresight.Outlook, error)
	// Unlocks are the open questions that would make the most jobs possible, the most valuable first.
	Unlocks(ctx context.Context, userID uuid.UUID, limit int) ([]foresight.Unlock, error)
	// SkillAsks are technologies the user's jobs ask for and the profile lacks, the most frequent first.
	SkillAsks(ctx context.Context, userID uuid.UUID, limit int) ([]foresight.SkillAsk, error)
	// LeftOut are fitting jobs whose form shows that they are not for the user.
	LeftOut(ctx context.Context, userID uuid.UUID, limit int) ([]foresight.Candidate, error)
	// ByHand are strong fits whose site only lets people in, without an application yet.
	ByHand(ctx context.Context, userID uuid.UUID, limit int) ([]foresight.Candidate, error)
	// Preview is what an application would carry if it went out now.
	Preview(ctx context.Context, userID uuid.UUID, jobID int64) ([]foresight.Entry, error)
}

// Papers makes a CV and a cover letter for each job (documents.Service).
type Papers interface {
	Options(ctx context.Context, userID uuid.UUID) (documents.Options, error)
	SetOptions(ctx context.Context, userID uuid.UUID, o documents.Options) error
	// CV and Letter are what an application for the job would carry; the user's own words for a letter win.
	CV(ctx context.Context, userID uuid.UUID, jobID int64) (documents.HTMLDoc, error)
	Letter(ctx context.Context, userID uuid.UUID, jobID int64) (documents.Letter, error)
	Edits(ctx context.Context, userID uuid.UUID) (map[int64]documents.Letter, error)
	SaveLetter(ctx context.Context, userID uuid.UUID, jobID int64, l documents.Letter) error
	ResetLetter(ctx context.Context, userID uuid.UUID, jobID int64) error
	// Sent is what an application went out with.
	Sent(ctx context.Context, userID, appID uuid.UUID) (documents.Sent, error)
	// Match compares a posting with the user, point by point.
	Match(ctx context.Context, userID uuid.UUID, jobID int64) (documents.Matching, error)
}

// Mail is the post between the companies and the user (tracking.Service).
type Mail interface {
	// Address is the user's own address for applications, "" without one, and whether forms get it.
	Address(ctx context.Context, userID uuid.UUID) (string, bool, error)
	AddressSettings(ctx context.Context, userID uuid.UUID) (tracking.Address, error)
	SetAddress(ctx context.Context, userID uuid.UUID, inForms, autoFollowUp bool) error
	// Thread is the exchange about an application, the oldest first.
	Thread(ctx context.Context, userID, appID uuid.UUID) ([]tracking.Message, error)
	// Open are the mails that need a word of the user before they change anything.
	Open(ctx context.Context, userID uuid.UUID) ([]tracking.Message, error)
	// CountOpen is how many mails Open lists, without opening one.
	CountOpen(ctx context.Context, userID uuid.UUID) (int, error)
	Assign(ctx context.Context, userID, id, appID uuid.UUID) error
	SetKind(ctx context.Context, userID, id uuid.UUID, k tracking.Category) error
	Undo(ctx context.Context, userID, id uuid.UUID) error
	Draft(ctx context.Context, userID, id uuid.UUID, k tracking.DraftKind, times []time.Time) (string, error)
	Reply(ctx context.Context, userID, appID uuid.UUID, text string) error
	Accept(ctx context.Context, userID, id uuid.UUID, at time.Time, text string) error
	Agree(ctx context.Context, userID, id uuid.UUID, at time.Time) error
	Withdraw(ctx context.Context, userID, appID uuid.UUID, text string) error
	Calendar(ctx context.Context, userID, id uuid.UUID) ([]byte, error)
	FollowUps(ctx context.Context, userID uuid.UUID) ([]tracking.FollowUp, error)
	// Silent is the application to ask about next, without those the user put off.
	Silent(ctx context.Context, userID uuid.UUID, putOff func(uuid.UUID) bool) (uuid.UUID, bool, error)
	SendFollowUp(ctx context.Context, userID, appID uuid.UUID, text string) error
}

// SiteAccounts are the accounts the agent opened at employers (portals.Sites).
type SiteAccounts interface {
	// List has the passwords, for the user themselves.
	List(ctx context.Context, userID uuid.UUID) ([]portals.SiteAccount, error)
	// Forget deletes what is known of an account; it stays at the employer.
	Forget(ctx context.Context, userID uuid.UUID, site string) error
}

// Wishes carries out what the user says in a sentence (wishes.Service).
type Wishes interface {
	Tell(ctx context.Context, userID uuid.UUID, said string, loc *time.Location) (wishes.Entry, error)
	Undo(ctx context.Context, userID, id uuid.UUID) error
	List(ctx context.Context, userID uuid.UUID, limit int) ([]wishes.Entry, error)
}
