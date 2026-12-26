package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/gateway"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/runner/ats"
)

// jobReader reads jobs for runs.
type jobReader interface {
	Job(ctx context.Context, id int64) (application.Job, error)
}

type appReader interface {
	ByJob(ctx context.Context, userID uuid.UUID, jobID int64) (application.App, error)
	Kept(ctx context.Context, userID, appID uuid.UUID) ([]application.Kept, error)
}

type portalProvider interface {
	CanApply(ctx context.Context, userID uuid.UUID, portal string) (bool, string, error)
	GetDecryptedCookies(ctx context.Context, userID uuid.UUID, portal string) ([]byte, error)
	RecordUsed(ctx context.Context, userID uuid.UUID, portal string) error
}

// runData assembles what a run needs from the user's profile, answers, texts and documents.
type runData struct {
	profiles *profile.Service
	items    *profile.Items
	docs     *profile.Documents
	stations *profile.Stations
	jobs     jobReader
	apps     appReader
	portals  portalProvider
	mails    mailAddresses      // nil: forms get the user's own address
	made     *documents.Service // nil: nothing is written for the user
	now      func() time.Time
	// fixture is the host of the development fixture site; its plain http origin may take values (dev only).
	fixture string
}

var _ gateway.Data = runData{}

// mailAddresses gives the address employers write to and whether forms get it.
type mailAddresses interface {
	Address(ctx context.Context, userID uuid.UUID) (string, bool, error)
}

// applicant is all a form may be filled from, as the user gave it.
type applicant struct {
	profile.Snapshot
	answers []profile.Answer
	texts   []profile.TextBlock
	docs    []profile.Document
	work    []profile.WorkExperience
	edu     []profile.EducationStation
	desk    *documents.Desk // writes letters and arranges the CV; nil: neither
}

// applicant loads what the user gave.
func (d runData) applicant(ctx context.Context, userID uuid.UUID) (a applicant, err error) {
	if a.Snapshot, err = d.profiles.Get(ctx, userID); err != nil {
		return a, err
	}
	if d.mails != nil { // an error stops the run: it must not fall back to the private address
		addr, on, err := d.mails.Address(ctx, userID)
		if err != nil {
			return a, err
		}
		if on {
			a.Profile.Personal.Email = addr
		}
	}
	if a.answers, err = d.items.Answers(ctx, userID); err != nil {
		return a, err
	}
	if a.texts, err = d.items.TextBlocks(ctx, userID); err != nil {
		return a, err
	}
	if a.docs, err = d.docs.List(ctx, userID); err != nil {
		return a, err
	}
	if d.stations == nil {
		return a, nil
	}
	if a.work, err = d.stations.WorkExperiences(ctx, userID); err != nil {
		return a, err
	}
	a.edu, err = d.stations.Educations(ctx, userID)
	return a, err
}

// RunData returns the run's data without ID and token.
func (d runData) RunData(ctx context.Context, userID uuid.UUID, jobID int64) (*runnerv1.Run, error) {
	job, err := d.jobs.Job(ctx, jobID)
	if err != nil {
		return nil, err
	}
	a, err := d.applicant(ctx, userID)
	if err != nil {
		return nil, err
	}
	var kept []*runnerv1.Answer // typed by the user into the form of an earlier run; first, because it is for this very form
	appKey, cv := "", uuid.Nil  // consent answers fill only their own application (#625)
	if d.apps != nil {
		if app, err := d.apps.ByJob(ctx, userID, jobID); err == nil {
			appKey = app.ID.String()
			if app.CvDocumentID != nil {
				cv = *app.CvDocumentID
			}
			list, err := d.apps.Kept(ctx, userID, app.ID)
			if err != nil {
				return nil, err
			}
			for _, k := range list {
				kept = append(kept, &runnerv1.Answer{Question: k.Question, Answer: k.Answer})
			}
		}
	}
	if a.desk, err = d.desk(ctx, userID, a); err != nil {
		return nil, err
	}
	run := a.run(job, appKey, cv, d.now())
	run.Answers = append(kept, run.Answers...)
	if appID, err := uuid.Parse(appKey); err == nil && d.made != nil { // only an application can keep what it goes out with
		if err := d.made.Keep(ctx, userID, appID, a.write(run, job, appID, cv)); err != nil {
			return nil, err
		}
	}
	run.StartUrl, run.Origins = startOf(job), d.origins(job)
	if p := portalOf(job, run.StartUrl); p != "" && d.portals != nil {
		run.Portal = p
		if can, _, err := d.portals.CanApply(ctx, userID, p); err == nil && can {
			if cookies, err := d.portals.GetDecryptedCookies(ctx, userID, p); err == nil {
				run.SessionCookiesJson = cookies
				_ = d.portals.RecordUsed(ctx, userID, p)
			}
		}
	}
	return run, nil
}

func startOf(job application.Job) string {
	if job.Apply != "" {
		return job.Apply
	}
	return job.URL
}

// run is what a run for a job fills forms from: the application's own answers, texts filled in for the job, and the
// chosen CV (cv, else the one that fits best).
func (a applicant) run(job application.Job, appKey string, cv uuid.UUID, now time.Time) *runnerv1.Run {
	lang := formLanguage(a.Preferences.CoverLetterLang, job)
	run := &runnerv1.Run{Language: lang, Profile: facts(a.Profile, a.Preferences)}
	if job.Location != "" {
		run.Profile["job.location"] = job.Location // "may you work in the country of this job"
	}
	for _, w := range a.work {
		run.WorkExperiences = append(run.WorkExperiences, &runnerv1.WorkExperience{Id: w.ID.String(), Company: w.Company, Title: w.Title, Location: w.Location,
			WorkplaceType: w.WorkplaceType, StartDate: w.StartDate, EndDate: w.EndDate, IsCurrent: w.IsCurrent, DescriptionBullets: w.DescriptionBullets,
			SortOrder: int32(w.SortOrder)}) //nolint:gosec // bounded by MaxStations
	}
	for _, e := range a.edu {
		run.Educations = append(run.Educations, &runnerv1.EducationStation{Id: e.ID.String(), Institution: e.Institution, Degree: e.Degree, FieldOfStudy: e.FieldOfStudy,
			StartDate: e.StartDate, EndDate: e.EndDate, IsCurrent: e.IsCurrent, Grade: e.Grade, SortOrder: int32(e.SortOrder)}) //nolint:gosec // bounded by MaxStations
	}
	for _, x := range profile.AnswersFor(a.answers, appKey) {
		run.Answers = append(run.Answers, &runnerv1.Answer{Id: x.ID.String(), Question: x.Question, Answer: x.Answer})
	}
	values := placeholders(a.Profile, job, lang, now)
	for _, t := range a.texts {
		if text, missing := t.Fill(values); len(missing) == 0 { // never a text with a gap
			run.Texts = append(run.Texts, &runnerv1.Text{Id: t.ID.String(), Name: t.Name, Language: t.Language, Body: text})
		}
	}
	chosen, found := profile.Document{}, false
	if i := slices.IndexFunc(a.docs, func(x profile.Document) bool { return x.ID == cv && x.Kind == profile.KindCV }); i >= 0 {
		chosen, found = a.docs[i], true
	} else {
		chosen, found = profile.ChooseCV(a.docs, lang, job.Title, job.Description)
	}
	if found {
		run.CvDocumentId = chosen.ID.String()
		run.Documents = append(run.Documents, document(chosen))
	}
	for _, doc := range a.docs {
		if doc.Kind == profile.KindCertificate {
			run.Documents = append(run.Documents, document(doc))
		}
	}
	return run
}

func document(d profile.Document) *runnerv1.Document {
	return &runnerv1.Document{Id: d.ID.String(), FileName: d.Name, Kind: d.Kind, Language: d.Language}
}

// Document returns the content of a document of the user.
func (d runData) Document(ctx context.Context, userID uuid.UUID, documentID string) ([]byte, error) {
	id, err := uuid.Parse(documentID)
	if err != nil {
		return nil, profile.ErrNotFound
	}
	_, b, err := d.docs.Read(ctx, userID, id)
	if errors.Is(err, profile.ErrNotFound) {
		return d.written(ctx, userID, id)
	}
	return b, err
}

// plainPhone is a phone number as every form takes it: some refuse spaces, slashes and brackets (onlyfy). The zero people
// write in brackets after the country code goes: "+49 (0)30 123" is called as +4930123.
func plainPhone(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "00") {
		s = "+" + s[2:]
	}
	if strings.HasPrefix(s, "+") {
		s = strings.Replace(s, "(0)", "", 1)
	}
	return strings.Map(func(r rune) rune {
		if r == '+' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// facts flattens profile and preferences into keys (personal.first_name, work.needs_sponsorship ...); yes/no
// facts become "true" or "false", empty values are left out.
func facts(p profile.Profile, prefs profile.Preferences) map[string]string {
	out := map[string]string{}
	flatten := func(prefix string, v any) {
		b, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		for k, x := range m {
			switch t := x.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					out[prefix+k] = t
				}
			case []any:
				var vs []string
				for _, e := range t {
					if s, ok := e.(string); ok && strings.TrimSpace(s) != "" {
						vs = append(vs, s)
					}
				}
				if len(vs) > 0 {
					out[prefix+k] = strings.Join(vs, "; ")
				}
			}
		}
	}
	flatten("personal.", p.Personal)
	if n := out["personal.phone"]; n != "" {
		out["personal.phone"] = plainPhone(n)
	}
	flatten("work.", p.Work)
	flatten("statement.", p.Statements)
	// Yes/no facts are "true" or "false" and missing until the user answers them, so no form gets a No nobody gave.
	for key, t := range map[string]profile.Tri{"work.work_authorized_eu": p.Work.WorkAuthorizedEU,
		"work.needs_sponsorship": p.Work.NeedsSponsorship, "work.willing_to_relocate": p.Work.WillingToRelocate} {
		delete(out, key)
		if t != profile.Unknown {
			out[key] = t.Fact()
		}
	}
	if places, ok := p.Work.MayWork(); ok {
		out["work.work_countries"] = strings.Join(places, "; ")
	}
	if full := strings.TrimSpace(p.Personal.FirstName + " " + p.Personal.LastName); full != "" {
		out["personal.full_name"] = full
	}
	out["preferences.talent_pool"] = map[bool]string{true: "true", false: "false"}[prefs.TalentPool]
	if prefs.Diversity != "" {
		out["preferences.diversity"] = prefs.Diversity
	}
	return out
}

// formLanguage is the language of the application: the user's choice, else the posting's.
func formLanguage(choice string, job application.Job) string {
	if choice == "en" || choice == "de" {
		return choice
	}
	return matching.DetectLanguage(job.Title + " " + job.Description)
}

// placeholders are the values text blocks may use.
func placeholders(p profile.Profile, job application.Job, lang string, now time.Time) map[string]string {
	date := now.Format("January 2, 2006")
	if lang == "de" {
		date = now.Format("02.01.2006")
	}
	return map[string]string{
		"first_name": p.Personal.FirstName, "last_name": p.Personal.LastName,
		"full_name": strings.TrimSpace(p.Personal.FirstName + " " + p.Personal.LastName), "email": p.Personal.Email,
		"phone": p.Personal.Phone, "city": p.Personal.City, "current_title": p.Work.CurrentTitle,
		"notice_period": p.Work.NoticePeriod, "earliest_start": p.Work.EarliestStart, "company": job.Company,
		"job_title": job.Title, "job_location": job.Location, "date": date,
	}
}

// VettedOrigin reports whether a form origin belongs to the job: one of its own origins or a known ATS host. Any
// other site was reached by following links, and a submit there needs the user's approval (#545).
func (d runData) VettedOrigin(ctx context.Context, jobID int64, origin string) bool {
	if ats.IsKnownOrigin(origin) {
		return true
	}
	job, err := d.jobs.Job(ctx, jobID)
	if err != nil {
		return false
	}
	return slices.Contains(d.origins(job), origin)
}

// origins are the origins the run's values may go to: the posting, the application page and the ATS's own form
// hosts; only https, except the development fixture site.
func (d runData) origins(job application.Job) []string {
	out := ats.Origins(job.Source, job.URL, job.Apply)
	if d.fixture == "" {
		return out
	}
	for _, raw := range []string{job.URL, job.Apply} {
		if u, err := url.Parse(raw); err == nil && u.Scheme == "http" && strings.EqualFold(u.Host, d.fixture) {
			out = append(out, "http://"+strings.ToLower(u.Host))
			break
		}
	}
	return out
}

func portalOf(job application.Job, start string) string {
	s := strings.ToLower(job.Source)
	if s == "linkedin" || strings.HasPrefix(s, "linkedin:") || strings.Contains(strings.ToLower(start), "linkedin.com") {
		return "linkedin"
	}
	if s == "indeed" || strings.HasPrefix(s, "indeed:") || strings.Contains(strings.ToLower(start), "indeed.com") {
		return "indeed"
	}
	return ""
}
