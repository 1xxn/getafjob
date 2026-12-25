package planner

import (
	"strings"

	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
)

// FromRun is what a run knows. The documents carry their names; a run that uploads them has to fetch them first.
func FromRun(run *runnerv1.Run) Knowledge {
	k := Knowledge{Profile: run.GetProfile(), CV: run.GetCvDocumentId(), Language: run.GetLanguage(), Origins: run.GetOrigins()}
	for _, an := range run.GetAnswers() {
		k.Answers = append(k.Answers, Answer{ID: an.GetId(), Question: an.GetQuestion(), Answer: an.GetAnswer()})
	}
	for _, t := range run.GetTexts() {
		k.Texts = append(k.Texts, Text{ID: t.GetId(), Name: t.GetName(), Language: t.GetLanguage(), Body: t.GetBody()})
	}
	for _, w := range run.GetWorkExperiences() {
		k.WorkExperiences = append(k.WorkExperiences, WorkExperience{ID: w.GetId(), Company: w.GetCompany(), Title: w.GetTitle(), Location: w.GetLocation(),
			WorkplaceType: w.GetWorkplaceType(), StartDate: w.GetStartDate(), EndDate: w.GetEndDate(), IsCurrent: w.GetIsCurrent(),
			DescriptionBullets: w.GetDescriptionBullets(), Description: strings.Join(w.GetDescriptionBullets(), "\n• "), SortOrder: int(w.GetSortOrder())})
	}
	for _, e := range run.GetEducations() {
		k.Educations = append(k.Educations, EducationStation{ID: e.GetId(), Institution: e.GetInstitution(), Degree: e.GetDegree(), FieldOfStudy: e.GetFieldOfStudy(),
			StartDate: e.GetStartDate(), EndDate: e.GetEndDate(), IsCurrent: e.GetIsCurrent(), Grade: e.GetGrade(), SortOrder: int(e.GetSortOrder())})
	}
	for _, d := range run.GetDocuments() {
		k.Documents = append(k.Documents, Document{ID: d.GetId(), File: d.GetFileName(), Kind: d.GetKind(), Language: d.GetLanguage()})
	}
	return k
}
