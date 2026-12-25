package pgstore_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/documents/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// source is the profile and the posting the other modules hold.
type source struct{}

func (source) Person(context.Context, uuid.UUID) (documents.Person, error) {
	return documents.Person{FirstName: "Max", LastName: "Mustermann", Title: "Backend Engineer", Skills: []string{"Java", "Go"},
		Work: []documents.Station{{Company: "Nordwind GmbH", Title: "Backend Engineer", Start: "2021-01", Current: true, Lines: []string{"Built services in Java", "Built payment services in Go"}}}}, nil
}

func (source) Posting(context.Context, int64) (documents.Posting, error) {
	return documents.Posting{Company: "Example Ltd", Title: "Go Developer", Location: "Berlin", Text: "Requirements\n- Experience with Go and payments"}, nil
}

// mark seals by turning the text round, bound to user and purpose.
type mark struct{}

func (mark) Seal(_ context.Context, u uuid.UUID, purpose string, b []byte) ([]byte, error) {
	return append([]byte(u.String()+purpose+"|"), reversed(b)...), nil
}

func (mark) Open(_ context.Context, u uuid.UUID, purpose string, b []byte) ([]byte, error) {
	rest, ok := bytes.CutPrefix(b, []byte(u.String()+purpose+"|"))
	if !ok {
		return nil, errors.New("sealed for somebody else")
	}
	return reversed(rest), nil
}

func reversed(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[len(b)-1-i] = c
	}
	return out
}

func TestService(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	id := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql, args...).Scan(&id) }); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	maxID, erika := id("INSERT INTO users (email) VALUES ('max@example.org') RETURNING id"), id("INSERT INTO users (email) VALUES ('erika@example.org') RETURNING id")
	var job int64
	ok(db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
			VALUES ('f', 'f', 'x', 'f', 'Example Ltd', 'Go Developer', 'https://jobs.example.org/1', 'v1', now(), now()) RETURNING id`).Scan(&job)
	}))
	app := id("INSERT INTO applications (user_id, job_id, state, created_at, updated_at) VALUES ($1, $2, 'queued', now(), now()) RETURNING id", maxID, job)
	svc := documents.NewService(pgstore.New(pool), source{}, mark{})

	if o, err := svc.Options(ctx, maxID); err != nil || o != (documents.Options{}) {
		t.Errorf("before any choice: %+v, %v", o, err)
	}
	ok(svc.SetOptions(ctx, maxID, documents.Options{Letters: true}))
	ok(svc.SetOptions(ctx, maxID, documents.Options{Letters: true, TailorCV: true}))
	if o, err := svc.Options(ctx, maxID); err != nil || !o.Letters || !o.TailorCV {
		t.Errorf("%+v, %v", o, err)
	}

	written, err := svc.Letter(ctx, maxID, job)
	if err != nil || !strings.Contains(written.Body, "payment services in Go") {
		t.Fatalf("%v\n%s", err, written.Body)
	}
	own := documents.Letter{Language: "en", Subject: "Hello", Body: "My own words.\r\n\r\nMax"}
	ok(svc.SaveLetter(ctx, maxID, job, own))
	own.Body = "My own words.\n\nMax"
	if l, err := svc.Letter(ctx, maxID, job); err != nil || l != own {
		t.Errorf("%+v, %v", l, err)
	}
	if l, err := svc.Letter(ctx, erika, job); err != nil || strings.Contains(l.Body, "own words") {
		t.Errorf("another user sees %+v, %v", l, err)
	}
	if err := svc.SaveLetter(ctx, maxID, job, documents.Letter{Language: "en"}); !errors.Is(err, documents.ErrLetter) {
		t.Errorf("an empty letter: %v", err)
	}
	ok(svc.ResetLetter(ctx, maxID, job))
	if l, err := svc.Letter(ctx, maxID, job); err != nil || l != written {
		t.Errorf("after the reset: %+v, %v", l, err)
	}

	cv, err := svc.CV(ctx, maxID, job)
	if err != nil || cv.Name != "CV_Max_Mustermann.pdf" || strings.Index(cv.HTML, "payment services") > strings.Index(cv.HTML, "services in Java") || len(cv.Changes) == 0 {
		t.Errorf("%+v, %v", cv, err)
	}

	if _, err := svc.Sent(ctx, maxID, app); !errors.Is(err, documents.ErrNotFound) {
		t.Errorf("before a run: %v", err)
	}
	ok(svc.Keep(ctx, erika, app, documents.Sent{CVName: "not hers"})) // somebody else's application keeps nothing
	if _, err := svc.Sent(ctx, erika, app); !errors.Is(err, documents.ErrNotFound) {
		t.Errorf("another user's application: %v", err)
	}
	ok(svc.Keep(ctx, maxID, app, documents.Sent{CVName: "first"}))
	ok(svc.Keep(ctx, maxID, app, documents.Sent{Letter: &written, CV: &cv}))
	if s, err := svc.Sent(ctx, maxID, app); err != nil || s.Letter == nil || *s.Letter != written || s.CV.HTML != cv.HTML || s.CVName != "" || s.At.IsZero() {
		t.Errorf("%+v, %v", s, err)
	}
}
