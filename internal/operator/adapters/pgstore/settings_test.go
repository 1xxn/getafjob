package pgstore_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/operator/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

var start = time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	at   time.Time
	svc  *operator.Service
}

func newEnv(t *testing.T, change ...func(*operator.Options)) *env {
	e := &env{t: t, pool: dbtest.AppPool(t), at: start}
	stop := func(reason string) string { // like application.StopOf
		if strings.HasPrefix(reason, "waiting") {
			return "answers"
		}
		return "form"
	}
	o := operator.Options{Mail: true, Stop: stop, Use: func(ctx context.Context, id uuid.UUID) (n, limit int, err error) {
		err = db.InSystemTx(ctx, e.pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM submit_attempts WHERE user_id = $1", id).Scan(&n)
		})
		return n, 10, err
	}, Version: "v1", Now: func() time.Time { return e.at },
		Names: map[string]string{"sign_up": "GETAFJOB_SIGNUP"}, Defaults: operator.Settings{SignUp: operator.SignUpOpen, FreePerMonth: 5, FirstMonth: 10, ContractYears: 8,
			Sources:  map[string]bool{"xing": true},
			Operator: operator.Texts{Name: "Max Mustermann", Address: "Musterweg 1", Email: "ops@example.org"}}}
	for _, c := range change {
		c(&o)
	}
	e.svc = operator.New(pgstore.New(e.pool), o)
	return e
}

func (e *env) sql(query string, args ...any) {
	e.t.Helper()
	if err := db.InSystemTx(e.t.Context(), e.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.t.Context(), query, args...)
		return err
	}); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

func (e *env) read(query string, args []any, to ...any) {
	e.t.Helper()
	if err := db.InSystemTx(e.t.Context(), e.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(e.t.Context(), query, args...).Scan(to...)
	}); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

func (e *env) user(email, role string) uuid.UUID {
	id := uuid.New()
	e.sql("INSERT INTO users (id, email, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5)", id, email, strings.Split(email, "@")[0], role, e.at)
	return id
}

func (e *env) ok(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestSettingsWinOverTheEnvironmentAndAreLogged(t *testing.T) {
	e := newEnv(t)
	ctx, owner := t.Context(), e.user("owner@example.org", "owner")
	c, err := e.svc.Current(ctx)
	e.ok(err)
	if !c.Sources["xing"] || c.Sources["linkedin"] || c.FreePerMonth != 5 || c.Rows[0].Env != "GETAFJOB_SIGNUP" || c.Rows[0].Changed != nil {
		t.Fatalf("defaults %+v", c)
	}
	e.ok(e.svc.Change(ctx, owner, func(x *operator.Settings) error {
		x.SignUp, x.Sources["xing"], x.Features[operator.FeatureNtfy] = operator.SignUpWaitlist, false, true
		x.Operator.Address = "Musterweg 2"
		return nil
	}))
	// Another process sees it after its cache has run out, this one at once.
	c, err = e.svc.Current(ctx)
	e.ok(err)
	if c.SignUp != operator.SignUpWaitlist || c.Sources["xing"] || !c.Features[operator.FeatureNtfy] || c.Rows[0].Changed == nil ||
		c.Rows[0].Changed.Name != "owner" || c.Rows[0].Default != operator.SignUpOpen || c.Rows[1].Changed != nil {
		t.Fatalf("changed %+v", c)
	}
	// Changing nothing writes nothing.
	e.ok(e.svc.Change(ctx, owner, func(*operator.Settings) error { return nil }))
	e.ok(e.svc.Reset(ctx, owner, "sign_up"))
	if x, _ := e.svc.Settings(ctx); x.SignUp != operator.SignUpOpen || x.Sources["xing"] {
		t.Fatalf("after reset %+v", x)
	}
	log, _, err := e.svc.Entries(ctx, operator.EntryFilter{})
	e.ok(err)
	if len(log) != 2 || log[1].Code != operator.CodeSettings || log[1].ActorEmail != "owner@example.org" || log[1].Details["operator.address"] != "changed" {
		t.Fatalf("log %+v", log)
	}
}

func TestSettingsRefuseWhatCannotWork(t *testing.T) {
	e := newEnv(t, func(o *operator.Options) { o.Mail, o.Defaults.SignUp = false, operator.SignUpClosed })
	for name, c := range map[string]struct {
		change func(*operator.Settings)
		reason string
	}{
		"open without mail":        {func(x *operator.Settings) { x.SignUp = "open" }, operator.ReasonMail},
		"open without an operator": {func(x *operator.Settings) { x.SignUp, x.Operator.Name = "waitlist", "" }, operator.ReasonOperator},
		"unknown way":              {func(x *operator.Settings) { x.SignUp = "sometimes" }, operator.ReasonUnknown},
		"unknown source":           {func(x *operator.Settings) { x.Sources["example"] = true }, operator.ReasonUnknown},
		"negative":                 {func(x *operator.Settings) { x.MaxAccounts = -1 }, operator.ReasonRange},
	} {
		var bad *operator.InvalidError
		if err := e.svc.Change(t.Context(), uuid.Nil, func(x *operator.Settings) error { c.change(x); return nil }); !errors.As(err, &bad) || bad.Reason != c.reason {
			t.Errorf("%s: %v", name, err)
		}
	}
	if log, _, err := e.svc.Entries(t.Context(), operator.EntryFilter{}); err != nil || len(log) != 0 {
		t.Errorf("a refused change is logged: %v, %v", log, err)
	}
}

func TestLogOutlivesTheAccounts(t *testing.T) {
	e := newEnv(t)
	ctx, owner, max := t.Context(), e.user("owner@example.org", "owner"), e.user("max@example.org", "user")
	e.ok(e.svc.Record(ctx, operator.Entry{Actor: &owner, Code: "admin.user_disabled", Subject: &max, Details: map[string]any{"note": "wrote from max@example.org twice"}}))
	e.ok(e.svc.Record(ctx, operator.Entry{Code: "admin.maintenance_on", ActorName: "leiter"}))
	list, _, err := e.svc.Entries(ctx, operator.EntryFilter{Query: "MAX@"})
	e.ok(err)
	if len(list) != 1 || list[0].SubjectName != "max@example.org" || list[0].Details["note"] != "wrote from [address] twice" || list[0].Source != operator.FromConsole {
		t.Fatalf("found %+v", list)
	}
	e.sql("DELETE FROM users")
	list, next, err := e.svc.Entries(ctx, operator.EntryFilter{Limit: 1})
	e.ok(err)
	if len(list) != 1 || next == "" || list[0].Source != operator.FromCommand {
		t.Fatalf("first page %+v, %q", list, next)
	}
	list, next, err = e.svc.Entries(ctx, operator.EntryFilter{Limit: 1, Cursor: next})
	e.ok(err)
	if len(list) != 1 || next != "" || list[0].ActorEmail != "owner@example.org" || *list[0].Subject != max || list[0].SubjectName != "" {
		t.Fatalf("after deletion %+v, %q", list, next)
	}
	for _, q := range []string{"DELETE FROM operator_log", "UPDATE operator_log SET code = 'admin.x'"} {
		if err := db.InSystemTx(ctx, e.pool, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, q); return err }); err == nil {
			t.Errorf("%s works", q)
		}
	}
	var csv strings.Builder
	e.ok(e.svc.ExportEntries(ctx, operator.EntryFilter{}, &csv))
	if lines := strings.Split(strings.TrimSpace(csv.String()), "\n"); len(lines) != 3 || !strings.Contains(lines[2], "owner@example.org") {
		t.Errorf("export %s", csv.String())
	}
}
