package documents

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestCVOnlyReorders(t *testing.T) {
	for _, posting := range invented {
		for who, p := range everybody {
			cv := ArrangeCV(posting, p, testNow)
			skills := slices.Clone(cv.Skills)
			slices.Sort(skills)
			if want := slices.Sorted(slices.Values(p.Skills)); !slices.Equal(skills, want) {
				t.Errorf("%s: skills %v", who, cv.Skills)
			}
			stations := p.byDate()
			if len(cv.Work) != len(stations) {
				t.Fatalf("%s: %d stations", who, len(cv.Work))
			}
			for i, s := range cv.Work {
				if s.Company != stations[i].Company || s.Title != stations[i].Title || s.Start != stations[i].Start {
					t.Errorf("%s: station %d is %+v", who, i, s)
				}
				for _, l := range s.Lines {
					if !slices.Contains(stations[i].Lines, l) {
						t.Errorf("%s: %q is not theirs", who, l)
					}
				}
			}
			if cv.Title != p.Title && !slices.Contains(titlesOf(p.Work), cv.Title) {
				t.Errorf("%s: title %q", who, cv.Title)
			}
			for _, w := range p.Skills {
				if !strings.Contains(cv.HTML(), strings.ReplaceAll(w, "+", "&#43;")) {
					t.Errorf("%s: the page lacks %q", who, w)
				}
			}
		}
	}
}

func TestCVChanges(t *testing.T) {
	cv := ArrangeCV(invented[0], maxM, testNow)
	if cv.Language != "de" || cv.Skills[0] != "Java" {
		t.Errorf("%s %v", cv.Language, cv.Skills)
	}
	got := map[string][]string{}
	for _, c := range cv.Changes {
		got[c.Code] = c.Values
	}
	if !slices.Contains(got[ChangeSkills], "Java") || !slices.Equal(got[ChangeLanguage], []string{"en"}) {
		t.Errorf("changes %v", cv.Changes)
	}
	if c := ArrangeCV(Posting{Title: "Gärtner", Text: "Pflege der Beete"}, erika, testNow); len(c.Changes) != 0 {
		t.Errorf("changes without a reason: %v", c.Changes)
	}
}

func TestCVFitsTwoPages(t *testing.T) {
	p := maxM
	p.Work = nil
	for i := range 14 {
		s := Station{Company: fmt.Sprint("Firma ", i), Title: "Backend Developer", Start: fmt.Sprint(2025 - 2*i), End: fmt.Sprint(2026 - 2*i)}
		for n := range 9 {
			s.Lines = append(s.Lines, fmt.Sprintf("Built service %d of company %d in Go", n, i))
		}
		p.Work = append(p.Work, s)
	}
	cv := ArrangeCV(invented[3], p, testNow)
	rows := 0
	for _, s := range cv.Work {
		rows += 3 + len(s.Lines)
	}
	if len(cv.Work) != 14 || rows > pageRows || len(cv.Work[0].Lines) != maxLines {
		t.Errorf("%d stations, %d rows, %d lines in the first", len(cv.Work), rows, len(cv.Work[0].Lines))
	}
	if i := slices.IndexFunc(cv.Changes, func(c Change) bool { return c.Code == ChangeLeftOut }); i < 0 {
		t.Errorf("changes %v", cv.Changes)
	}
}

func TestPagesEscape(t *testing.T) {
	p := Person{FirstName: "<script>alert(1)</script>", Skills: []string{"</p><img src=x>"}, Work: []Station{{Company: "A&B", Title: "<b>x</b>", Lines: []string{"<i>"}}}}
	for _, page := range []string{ArrangeCV(invented[0], p, testNow).HTML(), (Letter{Language: "de", Subject: "<b>", Body: "<script>"}).HTML(p, invented[0], testNow)} {
		if strings.Contains(page, "<script") || strings.Contains(page, "<img") || strings.Contains(page, "<b>") || strings.Contains(page, "<i>") {
			t.Error(page)
		}
	}
}

func TestMatch(t *testing.T) {
	have := map[string]Point{}
	for _, p := range Match(invented[0], lena, testNow) {
		have[p.Requirement.Kind+":"+p.Requirement.Key+p.Requirement.Name] = p
	}
	for key, want := range map[string]struct {
		have, must bool
		years      int
	}{"skill:JavaJava": {true, true, 6}, "skill:KafkaKafka": {false, true, 0}, "skill:TerraformTerraform": {false, false, 0}, "years:": {true, true, 9}, "language:deGerman": {true, true, 0}, "language:enEnglish": {true, true, 0}, "degree:any": {true, true, 0}} {
		p, ok := have[key]
		if !ok || p.Have != want.have || p.Requirement.Must != want.must || p.Evidence.Years != want.years {
			t.Errorf("%s: %v %+v", key, ok, p)
		}
	}
	if r := Read(invented[0]); !slices.Equal(r.Open, []string{"salary", "office_days", "on_call", "team_size", "contract"}) {
		t.Errorf("open %v", r.Open)
	}
	// "Go" the verb is no technology.
	for _, p := range Match(Posting{Title: "Recruiter", Text: "You go the extra mile. Go above and beyond, ready to go. We react quickly and excel in what we do."}, maxM, testNow) {
		if p.Requirement.Kind == KindSkill {
			t.Errorf("%+v", p.Requirement)
		}
	}
}
