package pgstore_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

func TestFiguresAreCountedFromTheFirstDayOn(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	max := e.user("max@example.org", "user")
	e.agent(max, "autonomous")
	e.application(max, "greenhouse", "confirmed", "")
	e.application(max, "personio", "parked", "the form did not move on")
	e.application(max, "personio", "parked", "waiting for your answers")
	e.contract(max, "plus", "active")
	e.at = e.at.AddDate(0, 0, 1)
	e.application(max, "personio", "submitted", "")
	e.svc.AddFigures(func(context.Context, time.Time, time.Time) (map[string]int, error) {
		return map[string]int{operator.FigureFirstAnswer: 30}, nil
	})
	e.at = e.at.AddDate(0, 0, 2)
	e.svc.Count(operator.FigureVisits)
	e.svc.Count(operator.FigureVisits)
	e.ok(e.svc.FlushCounts(ctx))
	for range 2 { // counting again changes nothing
		e.ok(e.svc.CountDays(ctx))
	}
	days, err := e.svc.Days(ctx, start, e.at)
	e.ok(err)
	if len(days) != 4 {
		t.Fatalf("%d days", len(days))
	}
	check := func(day int, want map[string]int) {
		t.Helper()
		for k, v := range want {
			if got := days[day].Figures[k]; got != v || !days[day].Known(k) {
				t.Errorf("day %d: %s is %d (%v), want %d", day, k, got, days[day].Known(k), v)
			}
		}
	}
	check(0, map[string]int{operator.FigureSignUps: 1, operator.FigureActivated: 1, operator.FigureSent: 1, operator.FigureFirstSent: 1, operator.FigureConfirmed: 1,
		operator.FigureStopped: 1, operator.FigureAccounts: 1, operator.FigurePaying: 1, operator.FigureRevenue: 1900, operator.FigureToSent: 120, operator.FigureFast: 1})
	check(1, map[string]int{operator.FigureSent: 1, operator.FigureFirstSent: 0, operator.FigureSignUps: 0})
	check(3, map[string]int{operator.FigureVisits: 2, operator.FigureAgents: 1, operator.FigureFirstAnswer: 30})
	if days[0].Known(operator.FigureAgents) || days[2].Known(operator.FigureToSent) || days[0].Known(operator.FigureVisits) {
		t.Errorf("figures nobody measured: %+v", days)
	}

	systems, err := e.svc.Systems(ctx, start, e.at)
	e.ok(err)
	if len(systems) != 2 || systems[0].Name != "personio" || systems[0].Reached != 3 || systems[0].Sent != 1 || systems[0].Stopped != 1 ||
		!slices.Equal(systems[0].Why, []operator.Cause{{Code: "form", Count: 1}}) || systems[1].Confirmed != 1 || systems[1].Filled != 1 {
		t.Errorf("systems %+v", systems)
	}
	list, _, err := e.svc.Applications(ctx, operator.ApplicationFilter{Failed: true, System: "personio"})
	e.ok(err)
	if len(list) != 1 || list[0].Reason != "form" {
		t.Errorf("failed %+v", list)
	}

	// Of the four jobs the agent chose the user approves one and throws one out themselves.
	e.sql(`INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, detail, at)
		SELECT id, user_id, CASE n WHEN 1 THEN 'requeue' ELSE 'skip' END, state, state, 'user', CASE n WHEN 1 THEN '{"via": "approval"}'::jsonb ELSE '{}'::jsonb END, $1
		FROM (SELECT id, user_id, state, row_number() OVER (ORDER BY id) AS n FROM applications WHERE wanted_at IS NULL) x WHERE n <= 2`, e.at)
	e.ok(e.svc.CountDays(ctx))
	quality, err := e.svc.Quality(ctx)
	e.ok(err)
	q := map[string]operator.Quality{}
	for _, x := range quality {
		q[x.Code] = x
	}
	if q["confirmed"].Value != 50 || q["confirmed"].Of != 2 || q["matches_fitting"].Value != 50 || q["matches_fitting"].Of != 2 || q["forms_wrong"].Measured || !q["first_answer"].Measured || q["sent_twice"].Value != 0 {
		t.Errorf("quality %+v", quality)
	}
}

func TestFaultsAreGroupedWithoutPersonalData(t *testing.T) {
	e := newEnv(t)
	ctx, max := t.Context(), e.user("max@example.org", "user")
	for i, who := range []uuid.UUID{max, uuid.Nil} {
		e.ok(e.svc.Fail(ctx, operator.Failure{Kind: operator.FaultPage, Place: "GET /me", Number: fmt.Sprintf("AAAA-%04d", i), UserID: who,
			Err: fmt.Errorf(`user %s: cannot read "Max Mustermann" of max%d@example.org at https://example.org/x?id=%d`, uuid.New(), i, i)}))
	}
	e.ok(e.svc.Fail(ctx, operator.Failure{Kind: operator.FaultJob, Place: "crawl", Err: errors.New("timeout")}))
	list, next, err := e.svc.Faults(ctx, operator.FaultFilter{Limit: 1})
	e.ok(err)
	more, _, err := e.svc.Faults(ctx, operator.FaultFilter{Cursor: next})
	e.ok(err)
	if list = append(list, more...); len(list) != 2 || list[1].Count != 2 || list[1].People != 1 || list[1].Cause != "user [id]: cannot read [text] of [address] at [link]" {
		t.Fatalf("faults %+v", list)
	}
	e.ok(e.svc.Solve(ctx, uuid.Nil, list[1].ID))
	open := func(want int) {
		t.Helper()
		list, _, err := e.svc.Faults(ctx, operator.FaultFilter{Open: true, Kind: operator.FaultPage})
		e.ok(err)
		if len(list) != want {
			t.Errorf("%d open, want %d", len(list), want)
		}
	}
	open(0)
	e.ok(e.svc.Fail(ctx, operator.Failure{Kind: operator.FaultPage, Place: "GET /me", Err: errors.New(`user 1: x`)}))
	open(1)
}

func TestMailsRunnersAndCleaning(t *testing.T) {
	e := newEnv(t)
	ctx, max := t.Context(), e.user("max@example.org", "user")
	e.ok(e.svc.MailDone(ctx, "magic_link", "Max@example.org", "<1@post.example>", nil))
	e.ok(e.svc.MailDone(ctx, "signup", "nobody@example.org", "2@post.example", errors.New("mail: recipient: 550 5.1.1 no such user")))
	if ok, err := e.svc.Bounced(ctx, "1@post.example", "5.1.1"); err != nil || !ok {
		t.Errorf("bounce %v, %v", ok, err)
	}
	if ok, err := e.svc.Bounced(ctx, "stranger@post.example", "5.1.1"); err != nil || ok {
		t.Errorf("a strange bounce %v, %v", ok, err)
	}
	list, _, err := e.svc.Mails(ctx, operator.MailFilter{Bad: true})
	e.ok(err)
	if len(list) != 2 || list[0].Result != operator.MailRefused || list[0].Detail != "550" || list[0].UserID != nil || list[1].Result != operator.MailBounced || *list[1].UserID != max {
		t.Errorf("mails %+v", list)
	}
	e.ok(e.svc.CountDays(ctx))
	if c, err := e.svc.Customer(ctx, max); err != nil || c.Help != operator.HelpMail || len(c.Mails) != 1 {
		t.Errorf("customer %+v, %v", c, err)
	}

	e.ok(e.svc.Sign(ctx, operator.RunnerSign{ID: "runner-1", Kind: "server", Version: "v2", Places: 3}))
	e.at = e.at.Add(time.Minute)
	e.ok(e.svc.Sign(ctx, operator.RunnerSign{ID: "runner-1", Kind: "server"})) // after a restart of the server
	e.at = e.at.Add(10 * time.Minute)
	runners, err := e.svc.Runners(ctx)
	e.ok(err)
	if len(runners) != 1 || runners[0].Version != "v2" || runners[0].Places != 3 || !runners[0].Silent {
		t.Errorf("runners %+v", runners)
	}
	e.at = e.at.AddDate(0, 0, 31)
	e.ok(e.svc.Clean(ctx))
	if n := e.number("SELECT (SELECT count(*) FROM mail_log) + (SELECT count(*) FROM runners)"); n != 0 {
		t.Errorf("%d rows left after a month", n)
	}
}

func TestUrgentAlertsAreToldOnceADay(t *testing.T) {
	e := newEnv(t)
	ctx, max := t.Context(), e.user("max@example.org", "user")
	e.user("owner@example.org", "owner")
	e.agent(max, "autonomous")
	e.application(max, "greenhouse", "queued", "")
	e.sql("INSERT INTO backups (bytes, finished_at) VALUES (1, $1)", e.at)
	e.ok(e.svc.Sign(ctx, operator.RunnerSign{ID: "runner-1", Kind: "server"}))
	e.at = e.at.Add(3 * time.Hour)
	var told []string
	send := func(_ context.Context, list []operator.Alert) error {
		for _, a := range list {
			told = append(told, a.Code)
		}
		return nil
	}
	down := func(context.Context, []operator.Alert) error { return errors.New("no mail") }
	if err := e.svc.TellUrgent(ctx, down); err == nil {
		t.Error("a mail that failed is no error")
	}
	e.ok(e.svc.TellUrgent(ctx, send))
	e.ok(e.svc.TellUrgent(ctx, send))
	slices.Sort(told)
	if !slices.Equal(told, []string{operator.AlertNothingSent, operator.AlertRunner}) {
		t.Fatalf("told %v", told)
	}
	e.at = e.at.AddDate(0, 0, 1)
	e.ok(e.svc.TellUrgent(ctx, send))
	if len(told) != 4 {
		t.Errorf("the next day %v", told)
	}
	// A source of another package that fails hides nothing.
	e.svc.AddAlerts(func(context.Context) ([]operator.Alert, error) { return nil, errors.New("down") })
	e.svc.AddAlerts(func(context.Context) ([]operator.Alert, error) {
		return []operator.Alert{{Code: "messages_waiting", Severity: operator.Urgent}}, nil
	})
	list, err := e.svc.Alerts(ctx)
	if err == nil || len(list) < 3 || list[0].Severity != operator.Urgent || !slices.ContainsFunc(list, func(a operator.Alert) bool { return a.Code == "messages_waiting" }) {
		t.Errorf("alerts %+v, %v", list, err)
	}
}

func TestAnnouncements(t *testing.T) {
	e := newEnv(t)
	ctx, owner := t.Context(), e.user("owner@example.org", "owner")
	ids := map[string]uuid.UUID{}
	for i := range 5 {
		n := fmt.Sprintf("u%d", i)
		ids[n] = e.user(n+"@example.org", "user")
	}
	e.contract(ids["u0"], "plus", "active")
	e.sql("INSERT INTO notify_preferences (user_id, email_news, created_at, updated_at) VALUES ($1, false, $2, $2)", ids["u1"], e.at)
	e.sql("UPDATE users SET locale = 'de' WHERE id = $1", ids["u2"])
	title, text := map[string]string{"en": "News", "de": "Neues"}, map[string]string{"en": "Hello", "de": "Hallo"}
	var got []operator.AnnouncementMail
	send := func(_ context.Context, m operator.AnnouncementMail) error {
		got = append(got, m)
		if m.Email == "u3@example.org" {
			return errors.New("refused")
		}
		return nil
	}
	all := func() {
		t.Helper()
		got = nil
		for range 10 {
			more, err := e.svc.SendAnnouncements(ctx, 2, send)
			e.ok(err)
			if !more && len(got) == 0 {
				return
			}
		}
	}

	var bad *operator.InvalidError
	if err := e.svc.Announce(ctx, owner, operator.Announcement{Mail: true, Title: map[string]string{"en": "News"}, Text: text}); !errors.As(err, &bad) || bad.Field != "title.de" {
		t.Errorf("only one language: %v", err)
	}
	if err := e.svc.Announce(ctx, owner, operator.Announcement{Kind: operator.KindTerms, Mail: true, Title: title, Text: text, Effective: e.at.AddDate(0, 0, 10)}); !errors.As(err, &bad) || bad.Field != "effective" {
		t.Errorf("new terms at short notice: %v", err)
	}

	e.ok(e.svc.Announce(ctx, owner, operator.Announcement{Mail: true, Banner: true, Title: title, Text: text}))
	all()
	seen := map[string]int{}
	for _, m := range got {
		if seen[m.Email]++; seen[m.Email] > 1 || m.Email == "u1@example.org" || (m.Email == "u2@example.org") != (m.Title == "Neues") {
			t.Errorf("mail %+v", m)
		}
	}
	list, err := e.svc.Announcements(ctx)
	e.ok(err)
	if len(seen) != 5 || list[0].Mailed != 4 || list[0].Failed != 1 || list[0].People != 5 || list[0].By != "owner" {
		t.Errorf("%d people, %+v", len(seen), list)
	}
	banners := func(who string, want int) {
		t.Helper()
		if b, err := e.svc.Banners(ctx, ids[who], "de"); err != nil || len(b) != want {
			t.Errorf("%s sees %+v, %v", who, b, err)
		}
	}
	banners("u1", 1)
	e.ok(e.svc.CloseBanner(ctx, ids["u1"], list[0].ID))
	banners("u1", 0)
	e.ok(e.svc.StopAnnouncement(ctx, owner, list[0].ID))
	banners("u2", 0)

	// Terms go to everybody, also to those who want no news; a plan's only to its customers.
	e.ok(e.svc.Announce(ctx, owner, operator.Announcement{Kind: operator.KindTerms, Mail: true, Title: title, Text: text, Effective: e.at.AddDate(0, 0, 31)}))
	all()
	if len(got) != 6 {
		t.Errorf("terms went to %d", len(got))
	}
	e.ok(e.svc.Announce(ctx, owner, operator.Announcement{Mail: true, Audience: "plus", Title: title, Text: text}))
	all()
	if len(got) != 1 || got[0].Email != "u0@example.org" {
		t.Errorf("customers of plus: %+v", got)
	}

	// Stopped in the middle: what is left never goes out.
	e.ok(e.svc.Announce(ctx, owner, operator.Announcement{Mail: true, Title: title, Text: text}))
	got = nil
	_, err = e.svc.SendAnnouncements(ctx, 2, send)
	e.ok(err)
	list, err = e.svc.Announcements(ctx)
	e.ok(err)
	e.ok(e.svc.StopAnnouncement(ctx, owner, list[0].ID))
	_, err = e.svc.SendAnnouncements(ctx, 10, send)
	e.ok(err)
	if len(got) != 2 {
		t.Errorf("%d mails, want 2", len(got))
	}
}

// A table that cannot be read hides one alert, not all of them.
func TestOneBrokenQuestionDoesNotHideTheOtherAlerts(t *testing.T) {
	e := newEnv(t)
	owner, err := pgxpool.New(t.Context(), dbtest.Owner(t, e.pool))
	e.ok(err)
	defer owner.Close()
	_, err = owner.Exec(t.Context(), "ALTER TABLE mail_log RENAME TO mail_log_gone")
	e.ok(err)
	list, err := e.svc.Alerts(t.Context())
	if err == nil || !slices.ContainsFunc(list, func(a operator.Alert) bool { return a.Code == operator.AlertBackup }) {
		t.Errorf("alerts %+v, %v", list, err)
	}
}
