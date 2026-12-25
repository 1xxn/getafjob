package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// madeStore keeps documents in memory, unsealed.
type madeStore struct {
	documents.Store
	options documents.Options
	edits   map[int64][]byte
	sent    map[uuid.UUID][]byte
}

func (s *madeStore) Options(context.Context, uuid.UUID) (documents.Options, error) {
	return s.options, nil
}
func (s *madeStore) Edits(context.Context, uuid.UUID) (map[int64][]byte, error) { return s.edits, nil }
func (s *madeStore) SaveEdit(_ context.Context, _ uuid.UUID, job int64, b []byte, _ time.Time) error {
	s.edits = map[int64][]byte{job: b}
	return nil
}

func (s *madeStore) Keep(_ context.Context, _, app uuid.UUID, b []byte, _ time.Time) error {
	s.sent = map[uuid.UUID][]byte{app: b}
	return nil
}

func (s *madeStore) Sent(_ context.Context, _, app uuid.UUID) ([]byte, time.Time, error) {
	if b, ok := s.sent[app]; ok {
		return b, time.Now(), nil
	}
	return nil, time.Time{}, documents.ErrNotFound
}

func (*madeStore) Seal(_ context.Context, _ uuid.UUID, _ string, b []byte) ([]byte, error) {
	return b, nil
}
func (*madeStore) Open(_ context.Context, _ uuid.UUID, _ string, b []byte) ([]byte, error) {
	return b, nil
}

func TestWrittenDocuments(t *testing.T) {
	ctx, user, app, file := t.Context(), uuid.New(), uuid.Must(uuid.NewV7()), uuid.New()
	job := application.Job{ID: 7, Company: "Example Ltd", Title: "Go Developer", Location: "Berlin", Description: "What you bring\n- Experience with Go and PostgreSQL, and good English"}
	store := &madeStore{}
	made := documents.NewService(store, nil, store)
	data := runData{made: made}
	base := applicant{Snapshot: profile.Snapshot{Profile: profile.Profile{Personal: profile.Personal{FirstName: "Max", LastName: "Mustermann"}, Skills: []string{"Go", "PostgreSQL"}}},
		work: []profile.WorkExperience{{Company: "Nordwind GmbH", Title: "Backend Engineer", StartDate: "2021-01", IsCurrent: true, DescriptionBullets: []string{"Built payment services in Go"}}},
		docs: []profile.Document{{ID: file, Kind: profile.KindCV, Name: "cv.pdf"}}}
	write := func(a applicant, picked uuid.UUID) (*runnerv1.Run, documents.Sent) {
		t.Helper()
		var err error
		if a.desk, err = data.desk(ctx, user, a); err != nil {
			t.Fatal(err)
		}
		run := a.run(job, app.String(), picked, time.Now())
		sent := a.write(run, job, app, picked)
		if err := made.Keep(ctx, user, app, sent); err != nil {
			t.Fatal(err)
		}
		return run, sent
	}

	// Nothing is written before the user allows it; their own file goes out.
	run, sent := write(base, uuid.Nil)
	if len(run.GetTexts()) != 0 || len(run.GetDocuments()) != 1 || run.GetCvDocumentId() != file.String() || sent.Letter != nil || sent.CVDocument != file || sent.CVName != "cv.pdf" {
		t.Errorf("without options: %v %+v", run, sent)
	}

	store.options = documents.Options{Letters: true, TailorCV: true}
	run, sent = write(base, uuid.Nil)
	if len(run.GetTexts()) != 1 || len(run.GetDocuments()) != 2 || sent.Letter == nil || sent.CV == nil || sent.CVDocument != uuid.Nil {
		t.Fatalf("with options: %v %+v", run, sent)
	}
	k := planner.FromRun(run)
	if _, ok := k.LetterText(); ok {
		t.Error("the runner would print a second letter")
	}
	for _, d := range run.GetDocuments() {
		id := uuid.MustParse(d.GetId())
		page, err := data.written(ctx, user, id)
		if err != nil || !strings.HasPrefix(string(page), "<!doctype html>") || !strings.Contains(string(page), "Nordwind") || !strings.HasSuffix(d.GetFileName(), "Max_Mustermann.pdf") {
			t.Errorf("%s %q: %v %.60s", d.GetKind(), d.GetFileName(), err, page)
		}
	}
	if _, err := data.written(ctx, user, app); !errors.Is(err, profile.ErrNotFound) {
		t.Errorf("the application itself is no document: %v", err)
	}

	// A file picked for this job stays, and so does a letter of their own.
	own := base
	own.texts = []profile.TextBlock{{ID: uuid.New(), Name: "Cover letter", Language: "en", Body: "My standard letter"}}
	run, sent = write(own, file)
	if run.GetCvDocumentId() != file.String() || sent.CV != nil || len(run.GetTexts()) != 1 || sent.Letter == nil || sent.Letter.Body != "My standard letter" {
		t.Errorf("own file and letter: %v %+v", run, sent)
	}
	// Their version for this job comes before both, whatever the options say.
	if err := made.SaveLetter(ctx, user, job.ID, documents.Letter{Language: "en", Subject: "Hello", Body: "For this job"}); err != nil {
		t.Fatal(err)
	}
	store.options = documents.Options{}
	run, sent = write(own, uuid.Nil)
	if run.GetTexts()[0].GetBody() != "For this job" || sent.Letter.Body != "For this job" {
		t.Errorf("edited letter: %v %+v", run, sent)
	}
}
