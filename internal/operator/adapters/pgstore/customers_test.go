package pgstore_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/operator"
)

// job adds a posting and returns its ID.
func (e *env) job(company string) int64 {
	e.sql(`INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
		VALUES ($1::text, $1::text, 'greenhouse', $1::text, $2, 'Go Developer', 'https://example.org/' || $1::text, 'x', $3, $3)`, uuid.NewString(), company, e.at.Add(-2*time.Hour))
	return e.number("SELECT max(id) FROM jobs")
}

func (e *env) number(query string, args ...any) (n int64) {
	e.t.Helper()
	e.read(query, args, &n)
	return n
}

// application adds one that ended in state for reason, with a run of system.
func (e *env) application(user uuid.UUID, system, state, reason string) uuid.UUID {
	id, run := uuid.New(), uuid.New()
	e.sql(`INSERT INTO applications (id, user_id, job_id, state, created_at, updated_at, place_at) VALUES ($1, $2, $3, $4, $5, $5, CASE WHEN $4 = 'queued' THEN $5::timestamptz END)`, id, user, e.job("Muster GmbH"), state, e.at)
	outcome := "parked"
	if state == "submitted" || state == "confirmed" {
		outcome = "submitted"
		e.sql(`INSERT INTO submit_attempts (application_id, user_id, started_at, finished_at, outcome) VALUES ($1, $2, $3, $3, 'submitted')`, id, user, e.at)
		e.event(id, user, "running", "submitting", "")
	}
	e.sql(`INSERT INTO runs (id, application_id, user_id, runner_id, host, token_hash, leased_at, expires_at, finished_at, outcome, adapter)
		VALUES ($1, $2, $3, 'runner-1', 'example.org', sha256($1::uuid::text::bytea), $4, $4, $4, $5, $6)`, run, id, user, e.at, outcome, system)
	e.sql(`INSERT INTO run_checkpoints (run_id, user_id, step, page, url, at) VALUES ($1, $2, 'execute', 1, 'https://example.org', $3)`, run, user, e.at)
	if state == "confirmed" {
		e.event(id, user, "submitting", "submitted", "")
		e.event(id, user, "submitted", "confirmed", "")
	} else {
		e.event(id, user, "running", state, reason)
	}
	return id
}

func (e *env) event(id, user uuid.UUID, from, to, reason string) {
	e.sql(`INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, detail, at)
		VALUES ($1, $2, 'x', $3, $4, 'runner', jsonb_build_object('reason', $5::text), $6)`, id, user, from, to, reason, e.at)
}

func (e *env) agent(user uuid.UUID, level string) {
	e.sql(`INSERT INTO autonomy_settings (user_id, level, daily_limit, updated_at, mandate_at) VALUES ($1, $2, 5, $3, $3)`, user, level, e.at)
}

func (e *env) contract(user uuid.UUID, plan, status string) {
	e.sql(`INSERT INTO billing_subscriptions (user_id, subscription_id, plan, granted, granted_version, price_cents, status, started_at, period_start, period_end, synced_at)
		VALUES ($1::uuid, $1::uuid::text, $2, $2, 1, 1900, $3, $4, $4, $4::timestamptz + interval '30 days', $4)`, user, plan, status, e.at)
}

func TestCustomerListFiltersAndPages(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	ids := map[string]uuid.UUID{}
	for i, n := range []string{"anna", "ben", "cem", "dana"} {
		e.at = start.Add(time.Duration(i) * time.Minute)
		ids[n] = e.user(n+"@example.org", "user")
	}
	e.at = start.Add(time.Hour)
	e.agent(ids["anna"], "autonomous")
	e.agent(ids["ben"], "autonomous")
	e.contract(ids["ben"], "plus", "past_due")
	e.sql("UPDATE autonomy_settings SET paused_at = $2 WHERE user_id = $1", ids["ben"], e.at)
	e.sql("UPDATE users SET disabled_at = now() WHERE id = $1", ids["cem"])
	e.sql("INSERT INTO waitlist (email, locale, created_at) VALUES ('warte@example.org', 'de', now())")
	e.application(ids["anna"], "greenhouse", "submitted", "")
	for range 3 {
		e.application(ids["dana"], "personio", "parked", "the form did not move on")
	}
	e.ok(e.svc.CountDays(ctx))

	names := func(f operator.CustomerFilter) (out []string, p operator.CustomerPage) {
		t.Helper()
		p, err := e.svc.Customers(ctx, f)
		e.ok(err)
		for _, r := range p.Rows {
			out = append(out, r.Email[:len(r.Email)-len("@example.org")])
		}
		return out, p
	}
	for _, c := range []struct {
		f    operator.CustomerFilter
		want []string
	}{
		{operator.CustomerFilter{}, []string{"dana", "cem", "ben", "anna"}},
		{operator.CustomerFilter{Sort: operator.SortSent}, []string{"anna"}},
		{operator.CustomerFilter{Sort: operator.SortSeen}, []string{"dana"}},
		{operator.CustomerFilter{Query: "ANN"}, []string{"anna"}},
		{operator.CustomerFilter{Query: "a_n"}, nil},
		{operator.CustomerFilter{Query: ids["ben"].String()}, []string{"ben"}},
		{operator.CustomerFilter{Plan: "plus"}, []string{"ben"}},
		{operator.CustomerFilter{Plan: operator.PlanFree}, []string{"dana", "cem", "anna"}},
		{operator.CustomerFilter{State: operator.StateRunning}, []string{"anna"}},
		{operator.CustomerFilter{State: operator.StatePaused}, []string{"ben"}},
		{operator.CustomerFilter{State: operator.StateBlocked}, []string{"cem"}},
		{operator.CustomerFilter{State: operator.StateOff}, []string{"dana"}},
		{operator.CustomerFilter{State: operator.StateHelp}, []string{"dana", "ben"}},
		{operator.CustomerFilter{State: operator.StateWaitlist}, []string{"warte"}},
	} {
		got, p := names(c.f)
		if len(got) < len(c.want) || c.want == nil && len(got) > 0 {
			t.Errorf("%+v: %v", c.f, got)
			continue
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Errorf("%+v: %v, want %v", c.f, got, c.want)
				break
			}
		}
		if c.f.Sort == "" && (len(got) != len(c.want) || p.Total != len(c.want)) {
			t.Errorf("%+v: %v of %d, want %v", c.f, got, p.Total, c.want)
		}
	}
	for _, sort := range []string{operator.SortNew, operator.SortSeen, operator.SortSent} {
		seen := map[string]bool{}
		f := operator.CustomerFilter{Sort: sort, Limit: 1}
		for range 10 {
			got, p := names(f)
			for _, n := range got {
				if seen[n] {
					t.Errorf("%s: %s twice", sort, n)
				}
				seen[n] = true
			}
			if f.Cursor = p.Next; p.Next == "" {
				break
			}
		}
		if len(seen) != 4 {
			t.Errorf("%s: pages show %v", sort, seen)
		}
	}
	if _, p := names(operator.CustomerFilter{State: operator.StateHelp}); p.Rows[0].Help != operator.HelpFailing || p.Rows[1].Help != operator.HelpPayment {
		t.Errorf("help %+v", p.Rows)
	}
}

func TestOneCustomerSaysWhyNothingGoesOut(t *testing.T) {
	e := newEnv(t)
	ctx, owner, max := t.Context(), e.user("owner@example.org", "owner"), e.user("max@example.org", "user")
	c, err := e.svc.Customer(ctx, max)
	e.ok(err)
	if len(c.Agent.Reasons) != 1 || c.Agent.Reasons[0] != operator.WhyOff || c.Limit != 10 || c.Contract != nil {
		t.Fatalf("fresh %+v", c)
	}
	e.agent(max, "autonomous")
	for range 10 {
		e.application(max, "greenhouse", "submitted", "")
	}
	app := e.application(max, "personio", "parked", `field "salary" of max@example.org did not take 70000`)
	c, err = e.svc.Customer(ctx, max)
	e.ok(err)
	if c.Used != 10 || len(c.Agent.Reasons) < 2 || c.Agent.Reasons[0] != operator.WhyPlanUsed || c.Agent.Reasons[1] != operator.WhyDaily || len(c.Applications) != 11 {
		t.Fatalf("used up %+v", c)
	}
	// The reason as the runner wrote it holds what the customer typed: only its code comes out.
	a, err := e.svc.Application(ctx, app)
	e.ok(err)
	if a.Reason != "form" || a.Events[0].Reason != "form" || a.Step != "execute" || len(a.Runs) != 1 || a.System != "personio" {
		t.Fatalf("application %+v", a)
	}

	// A gift needs a reason, wins over the contract while it lasts, and then the contract's allowance is back.
	e.contract(max, "plus", "active")
	allowed := func(want int, source string) {
		t.Helper()
		var n int
		var by string
		e.read("SELECT per_month, source FROM user_plans WHERE user_id = $1", []any{max}, &n, &by)
		if n != want || by != source {
			t.Errorf("allowance %d from %s, want %d from %s", n, by, want, source)
		}
	}
	until := e.at.AddDate(0, 0, 7)
	var bad *operator.InvalidError
	if err := e.svc.Give(ctx, owner, max, operator.Gift{PerMonth: 500}); !errors.As(err, &bad) || bad.Field != "reason" {
		t.Errorf("a gift without a reason: %v", err)
	}
	e.ok(e.svc.Give(ctx, owner, max, operator.Gift{PerMonth: 500, Reason: "outage in January", Until: &until}))
	allowed(500, "admin")
	c, err = e.svc.Customer(ctx, max)
	e.ok(err)
	if c.Gift == nil || c.Gift.By != "owner" || len(c.History) != 1 || c.History[0].Code != operator.CodeGift {
		t.Errorf("gift %+v, history %+v", c.Gift, c.History)
	}
	e.at = until.Add(time.Minute)
	e.ok(e.svc.CountDays(ctx))
	allowed(60, "billing")
	e.ok(e.svc.Give(ctx, owner, max, operator.Gift{PerMonth: 0, Reason: "friend of the house"}))
	e.ok(e.svc.TakeBack(ctx, owner, max))
	allowed(60, "billing")
	if err := e.svc.TakeBack(ctx, owner, max); !errors.Is(err, operator.ErrNotFound) {
		t.Errorf("taken back twice: %v", err)
	}
	if _, err := e.svc.Customer(ctx, uuid.New()); !errors.Is(err, operator.ErrNotFound) {
		t.Errorf("nobody: %v", err)
	}
}

func TestSignUpsTurnToTheWaitlistAtTheCap(t *testing.T) {
	e := newEnv(t, func(o *operator.Options) { o.Defaults.MaxAccounts = 2 })
	now := func(want string) {
		t.Helper()
		got, err := e.svc.SignUpNow(t.Context())
		e.ok(err)
		if got != want {
			t.Errorf("sign-up %s, want %s", got, want)
		}
	}
	e.user("a@example.org", "user")
	now(operator.SignUpOpen)
	// A link that was sent counts: whoever has it gets in.
	e.sql(`INSERT INTO invitations (email, token_hash, created_at, expires_at) VALUES ('b@example.org', sha256('b'), $1::timestamptz, $1::timestamptz + interval '1 day')`, e.at)
	now(operator.SignUpWaitlist)
	list, err := e.svc.Alerts(t.Context())
	e.ok(err)
	found := false
	for _, a := range list {
		found = found || a.Code == operator.AlertAccounts
	}
	if !found {
		t.Errorf("no alert: %+v", list)
	}
	e.at = e.at.AddDate(0, 0, 2)
	now(operator.SignUpOpen)
	e.ok(e.svc.Change(t.Context(), uuid.Nil, func(x *operator.Settings) error { x.MaxAccounts, x.SignUpsPerDay = 0, 1; return nil }))
	now(operator.SignUpOpen)
	e.user("c@example.org", "user")
	now(operator.SignUpWaitlist)
}
