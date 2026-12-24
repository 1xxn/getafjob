package pgstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/notify/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

func user(t *testing.T, pool *pgxpool.Pool, email string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), "INSERT INTO users (email) VALUES ($1) RETURNING id", email).Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func job(t *testing.T, pool *pgxpool.Pool, company, title string) int64 {
	t.Helper()
	var id int64
	now := time.Now()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url,
			content_hash, first_seen, last_seen) VALUES ($1, $2, 'test', $1, $3, $4, 'https://example.org', 'hash', $5, $5)
			RETURNING id`, uuid.NewString(), company+"|"+title, company, title, now).Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func application(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, jobID int64, state string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	now := time.Now()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `INSERT INTO applications (user_id, job_id, state, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $4) RETURNING id`, userID, jobID, state, now).Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func submitAttempt(t *testing.T, pool *pgxpool.Pool, userID, appID uuid.UUID, startedAt time.Time) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO submit_attempts (application_id, user_id, started_at)
			VALUES ($1, $2, $3)`, appID, userID, startedAt)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func suggestion(t *testing.T, pool *pgxpool.Pool, userID, appID uuid.UUID, cat string, createdAt time.Time) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO tracking_suggestions
			(id, user_id, application_id, message_uid, message_from, message_subject, message_date, category, suggested_state, status, created_at, updated_at)
			VALUES ($1, $2, $3, 100, 'hr@example.org', 'Update', $4, $5, 'confirmed', 'pending', $4, $4)`,
			uuid.New(), userID, appID, createdAt, cat)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPgstoreNotify(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)

	u1 := user(t, pool, "user1@example.org")
	u2 := user(t, pool, "user2@example.org")

	// 1. Get user email
	email, err := st.GetUserEmail(ctx, u1)
	if err != nil || email != "user1@example.org" {
		t.Fatalf("GetUserEmail = %s, err = %v", email, err)
	}

	// 2. Save and Get Preferences
	p1 := notify.Preferences{
		UserID:              u1,
		EmailEnabled:        true,
		EmailNeedsInput:     true,
		EmailApprovals:      true,
		EmailDailySummary:   true,
		EmailAddress:        "notifications@user1.example.org",
		WebPushEnabled:      true,
		NtfyEnabled:         true,
		NtfyURL:             "https://ntfy.sh",
		NtfyTopic:           "alerts-user1",
		NtfyToken:           "my-token",
		DailySummaryEnabled: true,
		DailySummaryTime:    "19:00",
		QuietHoursEnabled:   true,
		QuietHoursStart:     "23:00",
		QuietHoursEnd:       "07:00",
	}

	if err := st.SavePreferences(ctx, p1); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}

	got, err := st.GetPreferences(ctx, u1)
	if err != nil {
		t.Fatalf("GetPreferences: %v", err)
	}
	if got.EmailAddress != "notifications@user1.example.org" || got.NtfyTopic != "alerts-user1" || got.DailySummaryTime != "19:00" ||
		!got.EmailNeedsInput || !got.EmailApprovals || got.EmailSearchAlerts || !got.EmailDailySummary {
		t.Errorf("GetPreferences = %+v", got)
	}

	// 3. ListDailySummaryCandidates
	candidates, err := st.ListDailySummaryCandidates(ctx)
	if err != nil {
		t.Fatalf("ListDailySummaryCandidates: %v", err)
	}
	foundU1 := false
	for _, c := range candidates {
		if c.UserID == u1 {
			foundU1 = true
			break
		}
	}
	if !foundU1 {
		t.Errorf("expected u1 in candidates")
	}

	// 4. UpdateLastSummaryAt
	now := time.Now()
	if err := st.UpdateLastSummaryAt(ctx, u1, now); err != nil {
		t.Fatalf("UpdateLastSummaryAt: %v", err)
	}
	got2, _ := st.GetPreferences(ctx, u1)
	if got2.LastSummaryAt == nil {
		t.Errorf("expected LastSummaryAt updated")
	}

	// 5. Daily Stats
	j1 := job(t, pool, "Acme Inc", "Go Developer")
	app1 := application(t, pool, u1, j1, "needs_input")
	submitAttempt(t, pool, u1, app1, now.Add(-2*time.Hour))
	suggestion(t, pool, u1, app1, "invitation", now.Add(-1*time.Hour))

	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO matches (user_id, job_id, score, decision, rules, computed_at) VALUES ($1, $2, 80, 'match', 0, now())`, u1, j1)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	stats, err := st.DailyStats(ctx, u1, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("DailyStats: %v", err)
	}
	if stats.NewJobs != 1 {
		t.Errorf("stats.NewJobs = %d, want 1", stats.NewJobs)
	}
	if stats.SubmittedCount != 1 {
		t.Errorf("stats.SubmittedCount = %d, want 1", stats.SubmittedCount)
	}
	if stats.NeedsInputCount != 1 {
		t.Errorf("stats.NeedsInputCount = %d, want 1", stats.NeedsInputCount)
	}
	if stats.Invitations != 1 {
		t.Errorf("stats.Invitations = %d, want 1", stats.Invitations)
	}

	// 6. RLS: user2 must not see user1's preferences
	_, err = st.GetPreferences(ctx, u2)
	if err == nil {
		t.Errorf("expected error or not found for u2 querying u1 without preferences")
	}
}

func event(t *testing.T, pool *pgxpool.Pool, userID, appID uuid.UUID, from, to string, at time.Time) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, at)
			VALUES ($1, $2, 'transition', $3, $4, 'worker', $5)`, appID, userID, from, to, at)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// The feed holds the notable state changes and mail suggestions of the user only, newest first; the read mark moves
// forward only.
func TestPgstoreActivity(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	u, other := user(t, pool, "feed@example.org"), user(t, pool, "other@example.org")
	app := application(t, pool, u, job(t, pool, "Muster GmbH", "Platform Engineer"), "submitted")
	otherApp := application(t, pool, other, job(t, pool, "Beispiel AG", "Backend Developer"), "submitted")
	t0 := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	event(t, pool, u, app, "queued", "running", t0)                             // not notable
	event(t, pool, u, app, "running", "needs_input", t0.Add(time.Minute))       // notable
	event(t, pool, u, app, "needs_input", "needs_input", t0.Add(2*time.Minute)) // no change
	event(t, pool, u, app, "submitting", "submitted", t0.Add(3*time.Minute))
	event(t, pool, other, otherApp, "submitting", "submitted", t0.Add(4*time.Minute))
	suggestion(t, pool, u, app, "confirmation", t0.Add(5*time.Minute))

	items, err := st.Activity(ctx, u, t0.Add(time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].Kind != notify.KindSuggestion || items[1].State != "submitted" || items[2].State != "needs_input" ||
		items[1].Title != "Platform Engineer" || items[1].Company != "Muster GmbH" || items[1].ApplicationID != app {
		t.Fatalf("items = %+v", items)
	}
	if older, _ := st.Activity(ctx, u, items[1].At, 10); len(older) != 1 || older[0].State != "needs_input" {
		t.Errorf("page before %v = %+v", items[1].At, older)
	}
	if seen, err := st.SeenAt(ctx, u); err != nil || !seen.IsZero() {
		t.Fatalf("seen before marking = %v, %v", seen, err)
	}
	if n, _ := st.CountActivitySince(ctx, u, time.Time{}); n != 3 {
		t.Errorf("unread = %d", n)
	}
	if err := st.MarkSeen(ctx, u, t0.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	_ = st.MarkSeen(ctx, u, t0) // never back
	seen, _ := st.SeenAt(ctx, u)
	if n, _ := st.CountActivitySince(ctx, u, seen); n != 1 || !seen.Equal(t0.Add(4*time.Minute)) {
		t.Errorf("unread after mark = %d, seen %v", n, seen)
	}
	if l, err := st.UserLocale(ctx, u); err != nil || l != "en" {
		t.Errorf("locale %q %v", l, err)
	}
}

// A park that only waits for the approval asked right before, or that the user did, is no news; other parks are.
func TestPgstoreActivityQuietParks(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	u := user(t, pool, "parks@example.org")
	app := application(t, pool, u, job(t, pool, "Muster GmbH", "Platform Engineer"), "parked")
	t0 := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	for i, reason := range []string{"waiting for your approval", "parked by user", "answered without active session", "captcha needs a human"} {
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, detail, at)
				VALUES ($1, $2, 'park', 'needs_input', 'parked', 'runner', jsonb_build_object('reason', $3::text), $4)`,
				app, u, reason, t0.Add(time.Duration(i)*time.Minute))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := st.Activity(ctx, u, t0.Add(time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].At.Equal(t0.Add(3*time.Minute)) {
		t.Fatalf("items = %+v", items)
	}
	if n, _ := st.CountActivitySince(ctx, u, time.Time{}); n != 1 {
		t.Errorf("unread = %d, want 1", n)
	}
}

func TestPgstoreEmailBundles(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	u := user(t, pool, "bundle@example.org")
	t0 := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		if err := st.EnqueuePendingEmail(ctx, notify.PendingEmail{
			UserID: u, Kind: notify.EmailKindApprovals, Title: "Role", Body: "Ready", URL: "/approvals", CreatedAt: t0.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Only 5 minutes elapsed -> not due yet for 15-minute window
	if due, err := st.ListDueEmailBundles(ctx, t0.Add(-10*time.Minute)); err != nil || len(due) != 0 {
		t.Fatalf("before 15m: due=%v, err=%v", due, err)
	}

	// At t0+15m -> readyBefore is t0
	due, err := st.ListDueEmailBundles(ctx, t0)
	if err != nil || len(due) != 1 || len(due[0].Items) != 3 {
		t.Fatalf("at 15m: due=%+v, err=%v", due, err)
	}
	if err := st.MarkEmailBundleSent(ctx, u, notify.EmailKindApprovals, due[0].Items[2].ID, t0.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Next item queued at t0+16m is suppressed until t0+31m
	if err := st.EnqueuePendingEmail(ctx, notify.PendingEmail{
		UserID: u, Kind: notify.EmailKindApprovals, Title: "Role 4", Body: "Ready", URL: "/approvals", CreatedAt: t0.Add(16 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if due, err := st.ListDueEmailBundles(ctx, t0.Add(10*time.Minute)); err != nil || len(due) != 0 {
		t.Fatalf("during cooldown: due=%v, err=%v", due, err)
	}
	if due, err := st.ListDueEmailBundles(ctx, t0.Add(16*time.Minute)); err != nil || len(due) != 1 || len(due[0].Items) != 1 {
		t.Fatalf("after cooldown: due=%+v, err=%v", due, err)
	}
}

// The alert switches are stored, and how far a user's alerts on new jobs got only moves forward (#717).
func TestPgstoreNewJobs(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	u := user(t, pool, "newjobs@example.org")
	p := notify.DefaultPreferences(u, "")
	p.NewJobs, p.EmailNewJobs = false, true
	if err := st.SavePreferences(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetPreferences(ctx, u); err != nil || got.NewJobs || !got.EmailNewJobs {
		t.Fatalf("preferences = %+v, %v", got, err)
	}
	if n, err := st.NewJobsThrough(ctx, u); err != nil || n != 0 {
		t.Fatalf("before any alert: %d, %v", n, err)
	}
	for _, n := range []int64{40, 25} {
		if err := st.SaveNewJobsThrough(ctx, u, n); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := st.NewJobsThrough(ctx, u); err != nil || n != 40 {
		t.Fatalf("through = %d, %v, want 40", n, err)
	}
}
