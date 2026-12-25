package web

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// prep prepares an interview: what the posting asks for and the user has, what they lack, what to tell and what to ask.
func (s *Server) prep(ctx context.Context, u *identity.User, jobID int64) (*views.Prep, error) {
	if s.Papers == nil {
		return nil, nil
	}
	m, err := s.Papers.Match(ctx, u.ID, jobID)
	if err != nil {
		return nil, err
	}
	p := views.Prep{}
	for _, x := range m.Points { // the weightiest first
		name := pointName(ctx, x.Requirement)
		if name == "" {
			continue
		}
		switch {
		case x.Have && len(p.Have) < 6 && !slices.Contains(p.Have, name):
			p.Have = append(p.Have, name)
		case !x.Have && x.Requirement.Must && len(p.Missing) < 5 && !slices.Contains(p.Missing, name):
			p.Missing = append(p.Missing, name)
		}
		if x.Have && p.Tell == "" && x.Evidence.Company != "" && x.Evidence.Text != "" {
			p.Tell = T(ctx, "app.prep.work", "what", strings.TrimRight(x.Evidence.Text, ". "), "company", x.Evidence.Company)
		}
	}
	for _, k := range m.Open {
		p.Ask = append(p.Ask, T(ctx, "app.ask."+k))
	}
	if len(p.Have)+len(p.Missing)+len(p.Ask) == 0 {
		return nil, nil
	}
	return &p, nil
}

// pointName is a requirement in a few words; "" for one that says nothing in an interview.
func pointName(ctx context.Context, r documents.Requirement) string {
	switch r.Kind {
	case documents.KindTopic:
		return documents.TopicName(r.Key, string(views.Locale(ctx)))
	case documents.KindLanguage:
		if name := T(ctx, "locale."+r.Key); name != "locale."+r.Key {
			return strings.TrimSpace(name + " " + r.Level)
		}
	case documents.KindYears:
		if r.Years > 0 {
			return T(ctx, "me.years", "n", r.Years)
		}
	}
	return r.Name
}

// handKit collects what a form asks for on every site, to copy, and the files to upload.
func (s *Server) handKit(ctx context.Context, u *identity.User, j *matching.Detail, letter string) (*views.Kit, error) {
	if j == nil {
		return nil, nil
	}
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	docs, err := s.documentRows(ctx, u)
	if err != nil {
		return nil, err
	}
	k := views.Kit{Mail: byMail(*j)}
	cv := ""
	if c, ok := s.cvChoice(ctx, u.ID, *j).Chosen(); ok {
		cv = c.ID
	}
	for _, d := range docs {
		if d.Kind != profile.KindCV || d.ID == cv {
			k.Files = append(k.Files, d)
		}
	}
	pe, wk := snap.Profile.Personal, snap.Profile.Work
	for _, f := range []struct{ key, value string }{
		{"name", strings.TrimSpace(pe.FirstName + " " + pe.LastName)}, {"email", cmp.Or(pe.Email, u.Email)}, {"phone", pe.Phone},
		{"address", strings.Join(nonEmpty(pe.Street, strings.TrimSpace(pe.PostalCode+" "+pe.City), pe.Country), ", ")},
		{"linkedin", pe.LinkedIn}, {"github", pe.GitHub}, {"website", pe.Website},
		{"salary_expectation", wk.SalaryExpectation}, {"notice_period", cmp.Or(wk.EarliestStart, wk.NoticePeriod)},
	} {
		if f.value != "" {
			label := T(ctx, "field."+f.key)
			if f.key == "salary_expectation" {
				label = T(ctx, "kit.salary")
			}
			k.Rows = append(k.Rows, views.CopyRow{ID: f.key, Label: label, Value: f.value})
		}
	}
	if letter != "" {
		k.Rows = append(k.Rows, views.CopyRow{ID: "letter", Label: T(ctx, "app.has.letter"), Value: letter, Long: true})
	}
	for _, topic := range profile.StoryTopics {
		if st := story(ctx, snap.Profile, topic); st.Text != "" {
			k.Rows = append(k.Rows, views.CopyRow{ID: "story-" + topic, Label: T(ctx, "story."+topic), Value: st.Text, Long: true})
		}
	}
	return &k, nil
}
