package app

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/jobkind"
	"github.com/1xxn/getafjob/internal/privacy"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/wishes"
)

// Scores from which the agent applies: strong fits only, or good ones too.
const (
	strongScore = 80
	goodScore   = 60
)

// blocklist holds the employers the user left out.
type blocklist interface {
	Blocklist(ctx context.Context, userID uuid.UUID) ([]matching.BlocklistItem, error)
	AddBlocklist(ctx context.Context, userID uuid.UUID, kind, pattern string) error
	RemoveBlocklistByPattern(ctx context.Context, userID uuid.UUID, kind, pattern string) error
}

// userLooks implements wishes.Looks: what the agent looks for is spread over preferences, profile, settings and the
// employers left out.
type userLooks struct {
	profiles *profile.Service
	apps     *application.Service
	blocked  blocklist
	now      func() time.Time
}

var _ wishes.Looks = userLooks{}

const blockedCompany = "company"

// Look implements wishes.Looks.
func (u userLooks) Look(ctx context.Context, userID uuid.UUID) (wishes.Look, error) {
	snap, err := u.profiles.Get(ctx, userID)
	if err != nil {
		return wishes.Look{}, err
	}
	st, err := u.apps.Settings(ctx, userID)
	if err != nil {
		return wishes.Look{}, err
	}
	blocked, err := u.blocked.Blocklist(ctx, userID)
	if err != nil {
		return wishes.Look{}, err
	}
	l := lookOf(snap, st)
	for _, b := range blocked {
		if b.Kind == blockedCompany {
			l.NotCompanies = append(l.NotCompanies, b.Pattern)
		}
	}
	return l, nil
}

func lookOf(snap profile.Snapshot, st application.Settings) wishes.Look {
	pr, w, s := snap.Preferences, snap.Profile.Work, snap.Profile.Statements
	l := wishes.Look{Titles: slices.Clone(pr.Titles), Places: slices.Clone(pr.Locations), Remote: pr.Remote, Regions: slices.Clone(pr.RemoteRegions),
		OfficeDays: number(w.OfficeDays), Travel: number(w.Travel), MinSalary: pr.MinSalary, NotTitles: slices.Clone(pr.ExcludeTitles),
		Language: pr.Language, Contract: s.Contract, Time: s.WorkingTime, Strict: st.MinScore >= strongScore, PerDay: st.DailyLimit, Paused: st.Paused != nil}
	for _, k := range pr.NotKinds {
		l.NotKinds = append(l.NotKinds, jobkind.Kind(k))
	}
	if st.Paused != nil && st.PausedUntil != nil {
		l.PausedUntil = *st.PausedUntil
	}
	return l
}

func number(s string) *int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &n
}

func numeral(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

// SaveLook implements wishes.Looks. Employers come first: should a later part fail, nobody is applied to who was just
// left out.
func (u userLooks) SaveLook(ctx context.Context, userID uuid.UUID, before, after wishes.Look) error {
	for _, c := range after.NotCompanies {
		if !slices.Contains(before.NotCompanies, c) {
			if err := u.blocked.AddBlocklist(ctx, userID, blockedCompany, c); err != nil {
				return err
			}
		}
	}
	for _, c := range before.NotCompanies {
		if !slices.Contains(after.NotCompanies, c) {
			if err := u.blocked.RemoveBlocklistByPattern(ctx, userID, blockedCompany, c); err != nil {
				return err
			}
		}
	}
	st, err := u.apps.Settings(ctx, userID)
	if err != nil {
		return err
	}
	if next := withLook(st, before, after, u.now()); !reflect.DeepEqual(next, st) {
		if err := u.apps.SaveSettings(ctx, userID, next); err != nil {
			return err
		}
	}
	snap, err := u.profiles.Get(ctx, userID)
	if err != nil {
		return err
	}
	p, pr := snap.Profile, snap.Preferences
	pr.Titles, pr.ExcludeTitles, pr.Locations, pr.Remote = after.Titles, after.NotTitles, after.Places, after.Remote
	pr.RemoteRegions, pr.MinSalary, pr.Language, pr.NotKinds = after.Regions, after.MinSalary, after.Language, nil
	for _, k := range after.NotKinds {
		pr.NotKinds = append(pr.NotKinds, string(k))
	}
	p.Work.OfficeDays, p.Work.Travel = numeral(after.OfficeDays), numeral(after.Travel)
	p.Statements.Contract, p.Statements.WorkingTime = after.Contract, after.Time
	if !reflect.DeepEqual(p, snap.Profile) {
		if err := u.profiles.SaveProfile(ctx, userID, p, snap.Version); err != nil {
			return err
		}
	}
	if reflect.DeepEqual(lookOf(profile.Snapshot{Preferences: pr}, st), lookOf(profile.Snapshot{Preferences: snap.Preferences}, st)) {
		return nil
	}
	return u.profiles.SavePreferences(ctx, userID, pr)
}

// withLook changes the settings only where the wish did: a score or limit the user chose elsewhere stays.
func withLook(st application.Settings, before, after wishes.Look, now time.Time) application.Settings {
	if before.Strict != after.Strict {
		st.MinScore = goodScore
		if after.Strict {
			st.MinScore = strongScore
		}
	}
	if before.PerDay != after.PerDay {
		st.DailyLimit = min(after.PerDay, application.MaxDailyLimit)
	}
	if before.Paused != after.Paused || !before.PausedUntil.Equal(after.PausedUntil) {
		st.Paused, st.PausedUntil = nil, nil
		if after.Paused {
			st.Paused = &now
			if !after.PausedUntil.IsZero() {
				st.PausedUntil = &after.PausedUntil
			}
		}
	}
	return st
}

// exportedWishes hands what the user said to the data export.
type exportedWishes struct{ svc *wishes.Service }

func (e exportedWishes) Wishes(ctx context.Context, userID uuid.UUID) ([]privacy.WishSummary, error) {
	list, err := e.svc.List(ctx, userID, 1000)
	out := make([]privacy.WishSummary, len(list))
	for i, w := range list {
		out[i] = privacy.WishSummary{Said: w.Said, At: w.At, Undone: w.Undone}
	}
	return out, err
}
