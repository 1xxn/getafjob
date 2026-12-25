package app

import (
	"bytes"
	"encoding/base64"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/matching"
	matchingstore "github.com/1xxn/getafjob/internal/matching/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/profile"
	profilestore "github.com/1xxn/getafjob/internal/profile/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/wishes"
	wishesstore "github.com/1xxn/getafjob/internal/wishes/adapters/pgstore"
)

// A sentence reaches everything it is about, and taking it back restores it.
func TestWishReachesSearchAndSettings(t *testing.T) {
	pool, ctx := dbtest.AppPool(t), t.Context()
	ring, err := crypto.NewKeyring(config.Secret(base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))), "")
	if err != nil {
		t.Fatal(err)
	}
	env := crypto.NewEnvelope(ring, pool)
	var u uuid.UUID
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "INSERT INTO users (email) VALUES ('max@example.org') RETURNING id").Scan(&u)
	}); err != nil {
		t.Fatal(err)
	}
	profiles := profile.NewService(profilestore.New(pool), env)
	apps := application.NewService(applicationstore.New(pool).WithSealer(env))
	who := invented()
	who.Preferences.Locations, who.Preferences.Remote = []string{"Berlin"}, true
	if err := profiles.SaveProfile(ctx, u, who.Profile, 0); err != nil {
		t.Fatal(err)
	}
	if err := profiles.SavePreferences(ctx, u, who.Preferences); err != nil {
		t.Fatal(err)
	}
	if err := apps.SaveSettings(ctx, u, application.Settings{Level: application.LevelAutonomous, MinScore: 65, DailyLimit: 10, Mandate: new(time.Now())}); err != nil {
		t.Fatal(err)
	}
	looks := userLooks{profiles: profiles, apps: apps, blocked: matching.NewListings(matchingstore.New(pool)), now: time.Now}
	svc := wishes.NewService(wishesstore.New(pool), looks, env)
	start, err := looks.Look(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	e, err := svc.Tell(ctx, u, "Lieber Leipzig als Berlin, ab 90k, höchstens 20 % Reisen, keine Beratungen, nicht bei Acme, 5 Bewerbungen am Tag. Pause bis Montag", time.UTC)
	if err != nil || len(e.Unknown) > 0 || len(e.Done) != 8 {
		t.Fatalf("%+v, %v", e, err)
	}
	snap, err := profiles.Get(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	pr := snap.Preferences
	if !slices.Equal(pr.Locations, []string{"Leipzig"}) || pr.MinSalary != 90000 || snap.Profile.Work.Travel != "20" || !slices.Equal(pr.NotKinds, []string{"consulting"}) {
		t.Errorf("preferences %+v, travel %q", pr, snap.Profile.Work.Travel)
	}
	st, err := apps.Settings(ctx, u)
	if err != nil || st.DailyLimit != 5 || st.Paused == nil || st.PausedUntil == nil || st.MinScore != 65 || st.Mandate == nil {
		t.Errorf("settings %+v, %v", st, err)
	}
	if now, err := looks.Look(ctx, u); err != nil || !slices.Equal(now.NotCompanies, []string{"Acme"}) {
		t.Errorf("left out %v, %v", now.NotCompanies, err)
	}
	if err := svc.Undo(ctx, u, e.ID); err != nil {
		t.Fatal(err)
	}
	if now, err := looks.Look(ctx, u); err != nil {
		t.Error(err)
	} else if _, diff := wishes.Apply(now, e.Done); len(diff) != len(e.Done) || !slices.Equal(now.Places, start.Places) || now.MinSalary != start.MinSalary || now.Paused {
		t.Errorf("after taking it back %+v, at the start %+v", now, start)
	}
	if out, err := (exportedWishes{svc}).Wishes(ctx, u); err != nil || len(out) != 1 || !out[0].Undone || out[0].Said == "" {
		t.Errorf("export %+v, %v", out, err)
	}
}
