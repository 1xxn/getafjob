package forms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/foresight"
)

// canned answers with invented pages.
type canned map[string]string

func (c canned) GetPage(_ context.Context, u string) ([]byte, error) {
	b, ok := c[u]
	if !ok {
		return nil, foresight.ErrGone
	}
	return []byte(b), nil
}

func (c canned) GetJSON(ctx context.Context, u string, out any) error {
	b, err := c.GetPage(ctx, u)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (c canned) PostJSON(ctx context.Context, u string, _, out any) error {
	return c.GetJSON(ctx, u, out)
}

// script is a page of a Next.js site that carries data.
func script(data string) string {
	return `<html><body><script>self.__next_f.push([1,` + strconv.Quote(data) + `])</script></body></html>`
}

// brief writes fields as "label|kind|required|options|section".
func brief(fs []foresight.Field) string {
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%s|%s|%t|%s|%s\n", f.Label, f.Kind, f.Required, strings.Join(f.Options, ","), f.Section)
	}
	return b.String()
}

const uid = "0a1b2c3d-0000-4000-8000-00000000000a"

func TestFields(t *testing.T) {
	for _, tt := range []struct {
		name string
		job  foresight.Job
		url  string
		page string
		want string
	}{
		{"greenhouse", foresight.Job{Source: "greenhouse:musterwerk", ExternalID: "41", URL: "https://www.example.org/jobs?gh_jid=41"},
			"https://boards-api.greenhouse.io/v1/boards/musterwerk/jobs/41?questions=true",
			`{"company_name":"Musterwerk","questions":[
			{"label":"First Name","required":true,"fields":[{"name":"first_name","type":"input_text","values":[]}]},
			{"label":"Phone","required":true,"fields":[{"name":"phone","type":"input_text","values":[]}]},
			{"label":"Resume/CV","required":true,"fields":[{"name":"resume","type":"input_file"},{"name":"resume_text","type":"textarea"}]},
			{"label":"Do you know Go?","required":true,"fields":[{"name":"question_1","type":"multi_value_single_select","values":[{"label":"Yes","value":1},{"label":"No","value":0}]}]},
			{"label":"Tracking","required":false,"fields":[{"name":"mapped_url","type":"input_hidden"}]}],
			"data_compliance":[{"requires_processing_consent":true}]}`,
			`First Name|text|true||Apply for this job
Phone|text|true||Apply for this job
Country|combobox|true||Phone
Resume/CV|file|true||Apply for this job
Do you know Go?|combobox|true|Yes,No|Apply for this job
Musterwerk has my consent to collect, store, and process my data for the purpose of considering me for employment|checkbox|true||
`},
		{"ashby", foresight.Job{Source: "careers:x", URL: "https://jobs.ashbyhq.com/musterwerk/" + uid},
			"https://jobs.ashbyhq.com/api/non-user-graphql?op=ApiJobPosting",
			`{"data":{"jobPosting":{"applicationForm":{"sections":[{"isHidden":false,"fieldEntries":[
			{"field":{"type":"String","title":"Name","path":"_systemfield_name"},"isRequired":true},
			{"field":{"type":"Boolean","title":"Are you based in Germany?","path":"q1"},"isRequired":true},
			{"field":{"type":"LongText","title":"Why us?","path":"q2"},"descriptionHtml":"<p>Two sentences</p>","isRequired":false},
			{"field":{"type":"String","title":"Secret","path":"q3"},"isHidden":true}]}]},"surveyForms":[]}}}`,
			`Name|text|true||Autofill from resume
Are you based in Germany?|radio|true|Yes,No|Autofill from resume
Why us?|textarea|false||Autofill from resume
`},
		{"workable", foresight.Job{URL: "https://apply.workable.com/musterwerk/j/AB12CD34EF/"}, "https://apply.workable.com/api/v1/jobs/AB12CD34EF/form",
			`[{"name":"Personal information","fields":[{"id":"firstname","type":"text","label":"First name","required":true},{"id":"education","type":"group","label":"Education"}]},
			{"name":"Details","fields":[{"id":"QA_1","type":"boolean","label":"Do you need a visa?","required":true},{"id":"privacy_policy","type":"boolean","required":true}]}]`,
			`First name|text|true||Personal information
Do you need a visa?|radio|true|YES,NO|Details
I consent to the collection, processing and storage of my personal data for recruitment purposes, as described in the Privacy Notice.|checkbox|true||Details
`},
		{"personio", foresight.Job{URL: "https://musterwerk.jobs.personio.de/job/77?language=de"}, "https://musterwerk.jobs.personio.de/job/77/apply",
			script(`5:["$",{"form":{"fields":[{"name":"custom_1","label":"Gehaltsvorstellung","type":"text","required":true,"sortOrder":2},{"name":"gender","label":"Anrede","type":"option","required":false,"sortOrder":1,"options":{"m":"Herr","f":"Frau"}}],"documentCategories":[{"name":"cv","label":"Lebenslauf","required":true}]}}]`),
			`Anrede|select|false|Herr,Frau|Dokumente
Gehaltsvorstellung|text|true||Dokumente
Lebenslauf|file|true||Dokumente
`},
		{"onlyfy", foresight.Job{URL: "https://musterwerk.onlyfy.jobs/job/abcdefghijklmnopqrstuvwxyz1"}, "https://musterwerk.onlyfy.jobs/application/de/apply/abcdefghijklmnopqrstuvwxyz1",
			script(`5:["$",{"applicationForm":{"steps":[{"key":"personal_details","fields":[{"name":"a","label":"Vorname","type":"freetext","required":true}]},{"key":"finish","fields":[{"name":"b","label":"Quelle","type":"single_choice","required":true,"meta":{"options":[{"label":"Webseite"},{"label":"Messe"}]}},{"name":"c","type":"translatable_text"}]}]}}]`),
			`Vorname|text|true||personal_details
Quelle|select|true|Webseite,Messe|finish
`},
		{"lever", foresight.Job{URL: "https://jobs.lever.co/musterwerk/" + uid}, "https://jobs.lever.co/musterwerk/" + uid + "/apply",
			`<form id="application-form"><ul><li class="application-question"><label><div class="application-label">Full name<span class="required">✱</span></div><input name="name" type="text"></label></li></ul>
			<input type="hidden" name="cards[c1][baseTemplate]" value='{"text":"Skills","fields":[{"type":"multiple-choice","text":"Do you know Go?","required":true,"options":[{"text":"Yes"},{"text":"No"}]}]}'>
			<label><input type="radio" name="cards[c1][field0]" value="Yes">Yes</label><label><input type="radio" name="cards[c1][field0]" value="No">No</label>
			<li class="application-question"><label><input type="checkbox" name="consent[store]" required>Keep my data</label></li></form>`,
			`Full name|text|true||SUBMIT YOUR APPLICATION
Do you know Go?|radio|true|Yes,No|SKILLS
Keep my data|checkbox|true||
`},
		{"recruitee", foresight.Job{Source: "recruitee:musterwerk", URL: "https://karriere.example.org/o/go-entwickler", ApplyURL: "https://karriere.example.org/o/go-entwickler/c/new"}, "https://karriere.example.org/o/go-entwickler/c/new",
			`<form id="offer-application-form"><label for="i1">Name *</label><input id="i1" name="candidate.name" type="text">
			<fieldset><legend>Hast du einen Führerschein? *</legend><input type="radio" id="r1" name="candidate.openQuestionAnswers.0.flag" value="true"><label for="r1">Ja</label><input type="radio" id="r2" name="candidate.openQuestionAnswers.0.flag" value="false"><label for="r2">Nein</label></fieldset>
			<div><label>Land *</label><button role="combobox"></button></div></form>`,
			`Name|text|true||My information
Hast du einen Führerschein?|radio|true|Ja,Nein|Hast du einen Führerschein?
Land|combobox|true||My information
`},
		{"teamtailor", foresight.Job{Source: "teamtailor:musterwerk", URL: "https://jobs.example.org/jobs/12-go-entwickler?x=1"}, "https://jobs.example.org/jobs/12-go-entwickler/applications/new",
			`<form id="job-application-form"><label for="c1">Vorname <sup>*</sup> Erforderlich</label><input id="c1" name="candidate[first_name]">
			<fieldset><legend><span>Wie gut kennst du Go? <sup>*</sup></span><p>Ehrlich bitte</p></legend><input type="radio" id="a1" name="q1" value="1"><label for="a1">Gut</label><input type="radio" id="a2" name="q1" value="2"><label for="a2">Kaum</label></fieldset>
			<input type="hidden" name="candidate[resume_remote_url]" id="candidate_resume_remote_url"></form>`,
			`Vorname|text|true||Personal information
Wie gut kennst du Go?|radio|true|Gut,Kaum|Wie gut kennst du Go?
Upload resume|file|false||Personal information
`},
		{"dvinci", foresight.Job{URL: "https://musterwerk.dvinci-hr.com/de/jobs/201/go-entwickler"}, "https://musterwerk.dvinci-hr.com/de/jobs/201/form",
			`<form id="application-form"><label for="s5">Gehaltsvorstellung:<span>*</span></label><input id="s5" name="screeningQuestion.5" maxlength="255" required>
			<input name="address2"><div style="display: none"><label for="m">Einwilligung der Eltern</label><input id="m" name="m" required></div>
			<label id="p">Datenschutz:<span>*</span></label><div role="radiogroup" aria-labelledby="p" aria-required="true"><label><input type="radio" name="privacy" value="true">Ja</label><label><input type="radio" name="privacy" value="false">Nein</label></div></form>`,
			`Gehaltsvorstellung:|text|true||
Datenschutz:|radio|true|Ja,Nein|
`},
		{"rexx", foresight.Job{Source: "rexx:musterwerk-portal", URL: "https://karriere.example.org/Go-Entwickler-de-j101.html"}, "https://karriere.example.org/Go-Entwickler-de-f101.html",
			`<form name="bewerbung_form"><input type="file" name="cv_lebenslauf"><fieldset><legend>Stammdaten</legend><label for="vorname">Vorname</label><input id="vorname" name="bewerbung_form[vorname]" aria-required="true">
			<label for="d">Deutschkenntnisse</label><select id="d" name="bewerbung_form[d]" aria-required="true"><option value="">Bitte</option><option value="1">C2</option><option value="2">B2</option></select></fieldset>
			<input type="checkbox" name="agbs_check" id="agb"><label for="agb">Ich akzeptiere die Speicherung</label></form>`,
			`Vorname|text|true||Stammdaten
Deutschkenntnisse|select|true|C2,B2|Stammdaten
Ich akzeptiere die Speicherung|checkbox|true||
`},
	} {
		r := New(canned{tt.url: tt.page})
		if site, _ := r.Plan(tt.job); site == "" {
			t.Errorf("%s: no reader for %s", tt.name, tt.job.URL)
			continue
		}
		got, err := r.Fields(t.Context(), tt.job)
		if err != nil || brief(got) != tt.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", tt.name, err, brief(got), tt.want)
		}
		if _, err := New(canned{}).Fields(t.Context(), tt.job); !errors.Is(err, foresight.ErrGone) {
			t.Errorf("%s: a missing form is %v", tt.name, err)
		}
		if _, err := New(canned{tt.url: "<html>{}</html>"}).Fields(t.Context(), tt.job); err == nil {
			t.Errorf("%s: another page passes for a form", tt.name)
		}
	}
}

// A picture code is for a person.
func TestPictureCode(t *testing.T) {
	j := foresight.Job{URL: "https://musterwerk.dvinci-hr.com/de/jobs/201/go-entwickler"}
	r := New(canned{"https://musterwerk.dvinci-hr.com/de/jobs/201/form": `<form id="application-form"><label for="captcha">Zeichen</label><input id="captcha" name="captcha" required></form>`})
	if _, err := r.Fields(t.Context(), j); !errors.Is(err, foresight.ErrCheck) {
		t.Errorf("err = %v", err)
	}
}

func TestPlan(t *testing.T) {
	r := New(canned{})
	for u, want := range map[string]foresight.State{
		"https://jobs.smartrecruiters.com/Musterwerk/743999": foresight.Blocked,
		"https://musterwerk.wd3.myworkdayjobs.com/de/job/1":  foresight.Account,
		"https://musterwerk.softgarden.io/job/1/x":           foresight.None,
		"https://www.example.org/karriere/1":                 foresight.None,
		"http://jobs.lever.co/musterwerk/" + uid:             foresight.None, // no plain http
		"https://jobs.lever.co.example.org/x/" + uid:         foresight.None,
		"https://boards.greenhouse.io/../jobs/1":             foresight.None,
	} {
		if site, st := r.Plan(foresight.Job{Source: "careers:x", URL: u}); site != "" || st != want {
			t.Errorf("%s: %q %q, want %q", u, site, st, want)
		}
	}
	if site, st := r.Plan(foresight.Job{Source: "smartrecruiters:Musterwerk", URL: "https://www.example.org/j/1"}); site != "" || st != foresight.Blocked {
		t.Errorf("by source: %q %q", site, st)
	}
}
