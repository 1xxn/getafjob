package app

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	documentstore "github.com/1xxn/getafjob/internal/documents/adapters/pgstore"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// newDocuments returns the service that writes letters and arranges CVs from what data holds.
func newDocuments(pool *pgxpool.Pool, env *crypto.Envelope, data runData) *documents.Service {
	return documents.NewService(documentstore.New(pool), documentSource{data}, env)
}

// documentSource reads people and postings for the documents.
type documentSource struct{ data runData }

func (s documentSource) Person(ctx context.Context, userID uuid.UUID) (documents.Person, error) {
	a, err := s.data.applicant(ctx, userID)
	return a.person(), err
}

func (s documentSource) Posting(ctx context.Context, jobID int64) (documents.Posting, error) {
	job, err := s.data.jobs.Job(ctx, jobID)
	return posting(job, ""), err
}

func posting(job application.Job, language string) documents.Posting {
	return documents.Posting{Company: job.Company, Title: job.Title, Location: job.Location, Text: job.Description, Language: language}
}

// person is what the documents may say about the user.
func (a applicant) person() documents.Person {
	p, w := a.Profile.Personal, a.Profile.Work
	out := documents.Person{FirstName: p.FirstName, LastName: p.LastName, Email: p.Email, Phone: p.Phone, Street: p.Street, PostalCode: p.PostalCode, City: p.City, Country: p.Country,
		LinkedIn: p.LinkedIn, GitHub: p.GitHub, Website: p.Website, Salutation: p.Salutation, Title: w.CurrentTitle, Summary: a.Profile.Summary, YearsTotal: w.YearsTotal,
		Skills: a.Profile.Skills, SkillYears: a.Profile.SkillYears, Certificates: a.Profile.Certifications, Start: w.EarliestStart, Notice: w.NoticePeriod, Salary: w.SalaryExpectation}
	if c := a.Preferences.CoverLetterLang; c != "auto" {
		out.DocumentLanguage = c
	}
	for _, l := range a.Profile.Languages {
		out.Languages = append(out.Languages, documents.Language{Name: l.Name, Level: l.Level})
	}
	for _, s := range a.work {
		out.Work = append(out.Work, documents.Station{Company: s.Company, Title: s.Title, Location: s.Location, Start: s.StartDate, End: s.EndDate, Current: s.IsCurrent, Lines: s.DescriptionBullets})
	}
	for _, s := range a.edu {
		out.Education = append(out.Education, documents.School{Institution: s.Institution, Degree: s.Degree, Field: s.FieldOfStudy, Start: s.StartDate, End: s.EndDate, Grade: s.Grade, Current: s.IsCurrent})
	}
	for _, s := range a.Profile.Stories {
		out.Stories = append(out.Stories, documents.Story{Topic: s.Topic, Language: s.Language, Text: s.Text})
	}
	return out
}

// Written documents have the ID of their application with the last byte changed, so that the runner fetches what was kept for
// it and every value keeps a source.
const (
	writtenLetter = 0x01
	writtenCV     = 0x02
)

func writtenID(appID uuid.UUID, kind byte) uuid.UUID {
	appID[15] ^= kind
	return appID
}

// write adds what the agent writes for a job, as far as the user allows it: a letter unless they have their own text for it,
// and the CV arranged for the job unless they chose a file. It returns what the application goes out with. Without an
// application (a form checked ahead) no page is made: the form only has to see that there is a file.
func (a applicant) write(run *runnerv1.Run, job application.Job, appID, picked uuid.UUID) documents.Sent {
	ahead := appID == uuid.Nil
	var sent documents.Sent
	if i := slices.IndexFunc(a.docs, func(d profile.Document) bool { return d.ID.String() == run.GetCvDocumentId() }); i >= 0 {
		sent.CVDocument, sent.CVName = a.docs[i].ID, a.docs[i].Name
	}
	if a.desk != nil && job.Description != "" {
		p := posting(job, run.GetLanguage())
		if letter, edited := a.desk.Letter(job.ID, p); edited || a.desk.Options.Letters && !hasLetter(run) {
			page := documents.HTMLDoc{Name: "cover-letter.pdf"}
			if !ahead {
				page = a.desk.LetterPage(letter, p)
			}
			id := writtenID(appID, writtenLetter).String()
			sent.Letter, sent.LetterPage = &letter, &page
			run.Texts = slices.Insert(run.Texts, 0, &runnerv1.Text{Id: id, Name: "Cover letter", Language: letter.Language, Body: letter.Body})
			run.Documents = append(run.Documents, &runnerv1.Document{Id: id, FileName: page.Name, Kind: "cover_letter", Language: letter.Language})
		}
		if a.desk.Options.TailorCV && picked == uuid.Nil && len(a.work)+len(a.edu) > 0 {
			cv := documents.HTMLDoc{Name: "cv.pdf", Language: run.GetLanguage()}
			if !ahead {
				cv = a.desk.CV(p)
			}
			id := writtenID(appID, writtenCV).String()
			run.Documents = slices.DeleteFunc(run.Documents, func(d *runnerv1.Document) bool { return d.GetKind() == profile.KindCV })
			run.Documents = append(run.Documents, &runnerv1.Document{Id: id, FileName: cv.Name, Kind: profile.KindCV, Language: cv.Language})
			run.CvDocumentId = id
			sent.CV, sent.CVDocument, sent.CVName = &cv, uuid.Nil, ""
		}
	}
	if sent.Letter == nil {
		k := planner.FromRun(run)
		if t, ok := k.LetterText(); ok {
			sent.Letter = &documents.Letter{Language: run.GetLanguage(), Body: t.Body}
		}
	}
	return sent
}

// hasLetter reports a letter of the user's own in the language of the application.
func hasLetter(run *runnerv1.Run) bool {
	k := planner.FromRun(run)
	_, ok := k.LetterText()
	return ok
}

// written returns the page of a document the agent wrote for an application.
func (d runData) written(ctx context.Context, userID, id uuid.UUID) ([]byte, error) {
	if d.made == nil {
		return nil, profile.ErrNotFound
	}
	if s, err := d.made.Sent(ctx, userID, writtenID(id, writtenLetter)); err == nil && s.LetterPage != nil {
		return []byte(s.LetterPage.HTML), nil
	}
	s, err := d.made.Sent(ctx, userID, writtenID(id, writtenCV))
	if err != nil || s.CV == nil {
		return nil, profile.ErrNotFound
	}
	return []byte(s.CV.HTML), nil
}

// desk prepares writing for a user.
func (d runData) desk(ctx context.Context, userID uuid.UUID, a applicant) (*documents.Desk, error) {
	if d.made == nil {
		return nil, nil
	}
	return d.made.Desk(ctx, userID, a.person())
}
