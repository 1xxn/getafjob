package documents

import (
	"html/template"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// The pages are printed to PDF by the runner. They load nothing and run nothing; html/template escapes what people wrote.
// One column, real headings and lists: applicant systems read them from top to bottom.

const pageHead = `<!doctype html><html lang="{{.Language}}"><head><meta charset="utf-8"><title>{{.PageTitle}}</title>` +
	`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'"><style>` +
	`@page{size:A4;margin:17mm 19mm 16mm}*{box-sizing:border-box}body{font:10.2pt/1.42 "Liberation Sans",Arial,sans-serif;color:#1a1a1a;margin:0;overflow-wrap:break-word}p,ul,h1,h2,h3{margin:0}`

var cvPage = template.Must(template.New("cv").Parse(pageHead + `
h1{font-size:21pt;line-height:1.15;letter-spacing:-.01em}
.title{font-size:12pt;color:#1f4a6e;margin-top:1mm}
.contact{color:#444;font-size:9.2pt;margin-top:2.2mm}.contact+.contact{margin-top:.4mm}
h2{font-size:11pt;color:#1f4a6e;border-bottom:.3mm solid #c9d3dc;padding-bottom:.8mm;margin:6mm 0 2.5mm;break-after:avoid}
h3{font-size:10.6pt}
.station{margin-top:3.6mm}h2+.station{margin-top:0}
.station>header{break-after:avoid;break-inside:avoid}
.meta{color:#444;font-size:9.4pt}
ul{padding-left:4.2mm;margin-top:1mm}li{margin-top:.7mm;break-inside:avoid}
.plain{list-style:none;padding:0;margin:0}
</style></head><body>
<header><h1>{{.Name}}</h1>{{with .Title}}<p class="title">{{.}}</p>{{end}}{{range .Contact}}<p class="contact">{{.}}</p>{{end}}</header>
{{with .Summary}}<section><h2>{{$.H.profile}}</h2><p>{{.}}</p></section>{{end}}
{{with .Skills}}<section><h2>{{$.H.skills}}</h2><p>{{.}}</p></section>{{end}}
{{with .Work}}<section><h2>{{$.H.work}}</h2>{{range .}}<div class="station"><header><h3>{{.Title}}</h3><p class="meta">{{.Meta}}</p></header>{{with .Lines}}<ul>{{range .}}<li>{{.}}</li>{{end}}</ul>{{end}}</div>{{end}}</section>{{end}}
{{with .Education}}<section><h2>{{$.H.education}}</h2>{{range .}}<div class="station"><header><h3>{{.Title}}</h3><p class="meta">{{.Meta}}</p></header></div>{{end}}</section>{{end}}
{{with .Languages}}<section><h2>{{$.H.languages}}</h2><p>{{.}}</p></section>{{end}}
{{with .Certificates}}<section><h2>{{$.H.certificates}}</h2><ul class="plain">{{range .}}<li>{{.}}</li>{{end}}</ul></section>{{end}}
</body></html>`))

var letterPage = template.Must(template.New("letter").Parse(pageHead + `
@page{margin:22mm 24mm 20mm 25mm}body{font-size:11pt;line-height:1.5}
.from{font-size:9.6pt;color:#444;line-height:1.4}.from strong{display:block;font-size:13pt;color:#1a1a1a}
.to{margin-top:12mm}.date{margin-top:8mm}h1{font-size:11.5pt;margin:7mm 0 6mm}
.text p{margin:0 0 3.4mm;white-space:pre-line}
</style></head><body>
<div class="from"><strong>{{.Name}}</strong>{{range .Contact}}<div>{{.}}</div>{{end}}</div>
{{with .To}}<p class="to">{{.}}</p>{{end}}<p class="date">{{.Date}}</p>
<h1>{{.Subject}}</h1><div class="text">{{range .Paragraphs}}<p>{{.}}</p>{{end}}</div>
</body></html>`))

var cvHeadings = map[string]map[string]string{
	prose.English: {"profile": "Profile", "skills": "Skills", "work": "Work experience", "education": "Education", "languages": "Languages", "certificates": "Certificates"},
	prose.German:  {"profile": "Profil", "skills": "Kenntnisse", "work": "Berufserfahrung", "education": "Ausbildung", "languages": "Sprachen", "certificates": "Zertifikate"},
}

type stationView struct {
	Title, Meta string
	Lines       []string
}

// HTML is the CV as a page for printing.
func (cv CV) HTML() string {
	v := struct {
		Language, PageTitle, Name, Title, Summary, Skills, Languages string
		Contact                                                      []string
		Work, Education                                              []stationView
		Certificates                                                 []string
		H                                                            map[string]string
	}{Language: cv.Language, Name: cv.name(), Title: cv.Title, Contact: contactLines(cv.Person), Certificates: cv.Certificates, H: cvHeadings[cv.Language],
		PageTitle: strings.TrimSpace(map[bool]string{true: "Lebenslauf ", false: "CV "}[cv.Language == prose.German] + cv.name()),
		Skills:    strings.Join(cv.Skills, ", ")}
	if l := prose.Language(cv.Summary); l == "" || l == cv.Language { // a summary in the other language would stand out on top
		v.Summary = cv.Summary
	}
	for _, s := range cv.Work {
		title, meta := s.Title, []string{s.Company, s.Location, period(s.Start, s.End, s.Current, cv.Language)}
		if title == "" {
			title, meta = s.Company, meta[1:]
		}
		v.Work = append(v.Work, stationView{title, joined(" | ", meta...), s.Lines})
	}
	for _, s := range cv.Education {
		title := s.Degree
		if s.Field != "" && !strings.Contains(strings.ToLower(s.Degree), strings.ToLower(s.Field)) {
			sep := ", "
			if len(s.Degree) <= 8 { // "B.Sc. Computer Science"
				sep = " "
			}
			title = joined(sep, s.Degree, s.Field)
		}
		meta := []string{s.Institution, period(s.Start, s.End, s.Current, cv.Language)}
		if title == "" {
			title, meta = s.Institution, meta[1:]
		}
		if s.Grade != "" {
			meta = append(meta, map[bool]string{true: "Note ", false: "Grade "}[cv.Language == prose.German]+s.Grade)
		}
		v.Education = append(v.Education, stationView{Title: title, Meta: joined(" | ", meta...)})
	}
	var languages []string
	for _, l := range cv.Languages {
		languages = append(languages, languageIn(l, cv.Language))
	}
	v.Languages = strings.Join(languages, ", ")
	return render(cvPage, v)
}

// HTML is the letter as a page for printing, with the sender and the date above it.
func (l Letter) HTML(p Person, posting Posting, now time.Time) string {
	r := Read(posting)
	date := dateIn(now, l.Language)
	if l.Language == prose.German && p.City != "" {
		date = p.City + ", " + date
	}
	v := struct {
		Language, PageTitle, Name, To, Date, Subject string
		Contact, Paragraphs                          []string
	}{Language: l.Language, Name: p.name(), Date: date, Subject: l.Subject, Contact: contactLines(p), Paragraphs: strings.Split(strings.ReplaceAll(l.Body, "\r\n", "\n"), "\n\n"),
		PageTitle: strings.TrimSpace(map[bool]string{true: "Anschreiben ", false: "Cover letter "}[l.Language == prose.German] + p.name())}
	if !r.Unnamed {
		v.To = r.Company
	}
	return render(letterPage, v)
}

func render(t *template.Template, v any) string {
	var b strings.Builder
	if err := t.Execute(&b, v); err != nil {
		panic("documents: " + err.Error()) // the templates and their data are both in this file
	}
	return b.String()
}

func joined(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// contactLines are the address and the ways to reach somebody, links without their scheme.
func contactLines(p Person) []string {
	bare := func(u string) string {
		return strings.TrimSuffix(strings.TrimPrefix(rx(`^https?://`).ReplaceAllString(u, ""), "www."), "/")
	}
	var out []string
	for _, l := range []string{joined(" | ", joined(", ", p.Street, joined(" ", p.PostalCode, p.City), p.Country), p.Phone, p.Email), joined(" | ", bare(p.LinkedIn), bare(p.GitHub), bare(p.Website))} {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// period is a time as CVs write it: "03/2021 to present".
func period(start, end string, current bool, language string) string {
	month := func(s string) string {
		if y, m, ok := strings.Cut(strings.TrimSpace(s), "-"); ok && len(y) == 4 && len(m) == 2 {
			return m + "/" + y
		}
		return strings.TrimSpace(s)
	}
	de := language == prose.German
	from, to := month(start), month(end)
	if current {
		to = map[bool]string{true: "heute", false: "present"}[de]
	}
	switch {
	case from == "" && current:
		return ""
	case from == "" || to == "":
		return from + to
	}
	return from + map[bool]string{true: " bis ", false: " to "}[de] + to
}

// languageIn writes a language and its level in the language of the CV: "German (native)" is "Deutsch (Muttersprache)".
func languageIn(l Language, language string) string {
	de := language == prose.German
	name := l.Name
	for _, n := range languageNames {
		if n.key == languageKey(l.Name) {
			name = map[bool]string{true: n.de, false: n.en}[de]
		}
	}
	level := strings.TrimSpace(l.Level)
	if n := vocab.Normalize(level); levelRx.FindString(n) == "" {
		switch levelOf(level) {
		case 6:
			level = map[bool]string{true: "Muttersprache", false: "native"}[de]
		case 5:
			level = map[bool]string{true: "fließend", false: "fluent"}[de]
		case 4:
			level = map[bool]string{true: "gut", false: "good"}[de]
		case 1:
			level = map[bool]string{true: "Grundkenntnisse", false: "basic"}[de]
		}
	}
	if level == "" {
		return name
	}
	return name + " (" + level + ")"
}
