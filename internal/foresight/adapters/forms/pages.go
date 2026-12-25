package forms

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/1xxn/getafjob/internal/foresight"
)

// The systems whose application page is a plain HTML form.

func pageOf(ctx context.Context, f Fetcher, r ref, ok func(node) bool) (sheet, error) {
	b, err := f.GetPage(ctx, r.url)
	if err != nil {
		return sheet{}, err
	}
	return sheetOf(b, ok)
}

// Lever

func findLever(j foresight.Job) (ref, bool) {
	for _, u := range addresses(j) {
		h, p := u.Hostname(), parts(u)
		if (h == "jobs.lever.co" || h == "jobs.eu.lever.co") && len(p) >= 2 && slugRx.MatchString(p[0]) && uuidRx.MatchString(p[1]) {
			return ref{url: "https://" + h + "/" + p[0] + "/" + p[1] + "/apply"}, true
		}
	}
	return ref{}, false
}

var (
	leverCardRx  = regexp.MustCompile(`^((?:cards|surveysResponses)\[[^\]]+\])\[field(\d+)\]$`)
	leverUnnamed = map[string]string{"eeo[gender]": "Gender", "eeo[race]": "Race", "eeo[veteran]": "Veteran status", "eeo[disability]": "Disability status",
		"opportunityLocationId": "Which location are you applying for?", "comments": "Additional information"}
	leverKinds = map[string]string{"textarea": "textarea", "multiple-choice": "radio", "dropdown": "select", "multiple-select": "checkbox_group", "file-upload": "file"}
)

// leverCard is a set of questions the employer wrote, which the page carries as data beside its fields.
type leverCard struct {
	Text   string `json:"text"`
	Fields []struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Description string `json:"description"`
		Required    bool   `json:"required"`
		Options     []struct {
			Text string `json:"text"`
		} `json:"options"`
	} `json:"fields"`
}

func readLever(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	s, err := pageOf(ctx, f, r, byID("application-form"))
	if err != nil {
		return nil, err
	}
	cards := map[string]leverCard{}
	for _, n := range s.form.all(tag("input")) {
		if name, ok := strings.CutSuffix(n.attr("name"), "[baseTemplate]"); ok {
			var c leverCard
			if json.Unmarshal([]byte(n.attr("value")), &c) == nil {
				cards[name] = c
			}
		}
	}
	var out []foresight.Field
	for _, name := range s.names {
		x := describe(s.fields[name])
		if m := leverCardRx.FindStringSubmatch(name); m != nil {
			i, _ := strconv.Atoi(m[2])
			if c, ok := cards[m[1]]; ok && i < len(c.Fields) {
				q := c.Fields[i]
				x = foresight.Field{Label: plain(q.Text), Kind: cmp.Or(leverKinds[q.Type], "text"), Required: q.Required, Hint: plain(q.Description),
					Section: strings.ToUpper(plain(c.Text)), Name: name, MaxLength: x.MaxLength}
				for _, o := range q.Options {
					x.Options = append(x.Options, plain(o.Text))
				}
				if x.Kind == "checkbox_group" && len(x.Options) == 1 {
					x.Kind = "checkbox"
				}
				out = append(out, x)
				continue
			}
		}
		n := s.fields[name][0]
		row := n.up(func(p node) bool {
			return strings.Contains(p.attr("class"), "application-question") || p.Data == "li" && strings.Contains(p.attr("class"), "application")
		})
		label := row.first(class("application-label"))
		t := label.text()
		if t == "" {
			t = row.first(tag("label")).text()
		}
		t, star := starred(t)
		x.Required, x.HTMLID, x.Section = x.Required || star || label.first(class("required")).Node != nil, "", "SUBMIT YOUR APPLICATION"
		if strings.HasPrefix(name, "urls") {
			x.Section = "LINKS"
		}
		switch {
		case strings.HasPrefix(name, "consent"), x.Kind == "checkbox" && len(s.fields[name]) == 1:
			x.Kind, x.Label, x.Section = "checkbox", cmp.Or(n.up(tag("label")).text(), row.text()), ""
		case x.Kind == "radio", x.Kind == "checkbox":
			x.Kind = map[string]string{"radio": "radio", "checkbox": "checkbox_group"}[x.Kind]
			x.Label = cmp.Or(t, name)
			for _, o := range s.fields[name] {
				x.Options = append(x.Options, o.up(tag("label")).text())
			}
		default:
			x.Label = cmp.Or(t, leverUnnamed[name], name)
		}
		out = append(out, x)
	}
	return out, nil
}

// Recruitee

func findRecruitee(j foresight.Job) (ref, bool) {
	source, _ := origin(j)
	for _, u := range addresses(j) {
		p := parts(u)
		if i := slices.Index(p, "o"); (source == "recruitee" || strings.HasSuffix(u.Hostname(), ".recruitee.com")) && i >= 0 && i+1 < len(p) {
			return ref{url: strings.TrimSuffix(bare(u), "/c/new") + "/c/new"}, true
		}
	}
	return ref{}, false
}

var callingCodeRx = regexp.MustCompile(`(?i)vorwahl|calling code|landcode|indicatif`)

func readRecruitee(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	s, err := pageOf(ctx, f, r, byID("offer-application-form"))
	if err != nil {
		return nil, err
	}
	var out []foresight.Field
	for _, name := range s.names {
		ns := s.fields[name]
		x := describe(ns)
		label, star := starred(s.labelOf(ns[0]).text())
		legend, starredGroup := starred(legendOf(ns[0]).text())
		switch {
		case strings.HasPrefix(name, "candidate.agreements"), name == "candidate.textingConsent", x.Kind == "checkbox" && len(ns) == 1 && strings.HasSuffix(name, "flag"):
			x.Kind, x.Label, x.Section, x.HTMLID = "checkbox", cmp.Or(label, legend, name), "Legal agreements", ""
		case x.Kind == "radio", x.Kind == "checkbox":
			if x.Kind == "checkbox" {
				x.Kind = "checkbox_group"
			}
			x.Label, x.Section, x.Required, x.HTMLID = cmp.Or(legend, name), legend, x.Required || starredGroup, ""
			for _, o := range ns {
				t, _ := starred(s.labelOf(o).text())
				x.Options = append(x.Options, cmp.Or(t, o.attr("value")))
			}
		default:
			x.Label, x.Required, x.Section = cmp.Or(label, legend, name), x.Required || star, "My information"
			if strings.Contains(name, "openQ") {
				x.Section = "Questions"
			}
			x.HTMLID, _, _ = strings.Cut(x.HTMLID, ":R")
		}
		out = append(out, x)
	}
	// Selects of its own making are buttons without a field of their own.
	for _, n := range s.form.all(func(n node) bool { return n.Data == "button" && n.attr("role") == "combobox" }) {
		label := s.labelOf(n).text()
		if label == "" {
			label = (node{n.Parent}).first(tag("label")).text()
		}
		if t, star := starred(label); t != "" && !callingCodeRx.MatchString(t) {
			out = append(out, foresight.Field{Label: t, Kind: "combobox", Required: star, Section: "My information"})
		}
	}
	return out, nil
}

// Teamtailor

func findTeamtailor(j foresight.Job) (ref, bool) {
	source, _ := origin(j)
	for _, u := range addresses(j) {
		p := parts(u)
		if i := slices.Index(p, "jobs"); (source == "teamtailor" || strings.HasSuffix(u.Hostname(), ".teamtailor.com")) && i >= 0 && i+1 < len(p) && p[i+1][0] >= '0' && p[i+1][0] <= '9' {
			return ref{url: "https://" + u.Host + "/" + strings.Join(p[:i+2], "/") + "/applications/new"}, true
		}
	}
	return ref{}, false
}

// requiredWord is how Teamtailor's pages read a star aloud, in the languages they come in.
var requiredWord = regexp.MustCompile(`^` + requiredWords + `\.\s*|\s*` + requiredWords + `\s*$`)

const requiredWords = `(?:Erforderlich|Required|Obligatoriskt?|Obbligatorio|Obligatoire|Verplicht|Obligatorio|Pflichtfeld|Påkrævet|Pakollinen|Wymagane|Krävs|Påkrevd|Requis|Obrigatório|Vaaditaan|Kræves|Vereist)`

// marked reads a label whose star stands above the line.
func marked(l node) (string, bool) {
	star := l.first(func(n node) bool {
		return n.Data == "sup" && n.FirstChild != nil && strings.Contains(rawText(n.Node), "*")
	})
	return strings.TrimSpace(requiredWord.ReplaceAllString(l.text(), "")), star.Node != nil
}

func rawText(n *html.Node) string {
	var b strings.Builder
	for c := range n.Descendants() {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return b.String()
}

func readTeamtailor(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	s, err := pageOf(ctx, f, r, byID("job-application-form"))
	if err != nil {
		return nil, err
	}
	var out []foresight.Field
	for _, name := range s.names {
		if name == "range-custom_number" {
			continue
		}
		ns := s.fields[name]
		x := describe(ns)
		label, need := marked(s.labelOf(ns[0]))
		x.Required, x.Section = x.Required || need, "Personal information"
		x.Label = cmp.Or(label, ns[0].attr("aria-label"), name)
		legend := legendOf(ns[0])
		switch {
		case strings.HasPrefix(name, "candidate[consent"):
			x.Kind, x.Section = "checkbox", ""
		case x.Kind == "radio" || x.Kind == "checkbox":
			if legend.Node == nil {
				break
			}
			if x.Kind == "checkbox" {
				x.Kind = "checkbox_group"
			}
			// The question is the first part of the legend, an explanation follows.
			question := legend.first(func(node) bool { return true })
			if question.Node == nil {
				question = legend
			}
			x.Label, need = marked(question)
			if !need {
				_, need = marked(legend)
			}
			all := strings.TrimSpace(requiredWord.ReplaceAllString(legend.text(), ""))
			x.Hint = strings.TrimSpace(strings.TrimPrefix(all, x.Label))
			x.Required, x.Section, x.HTMLID = x.Required || need, x.Label, ""
			for _, o := range ns {
				x.Options = append(x.Options, cmp.Or(s.labelOf(o).text(), o.attr("value")))
			}
		case strings.HasSuffix(name, "remote_url]"), strings.HasSuffix(name, "upload]"):
			x.Kind = "file"
		}
		if x.Kind == "file" {
			x.Name = ""
		}
		out = append(out, x)
	}
	// The field for the CV is hidden behind the page's own control.
	const cv = "candidate_resume_remote_url"
	if !slices.ContainsFunc(out, func(x foresight.Field) bool { return strings.Contains(x.HTMLID, "resume") }) &&
		s.form.first(func(n node) bool { return n.attr("id") == cv || n.attr("name") == "candidate[resume_remote_url]" }).Node != nil {
		label, need := marked(s.labels[cv])
		out = append(out, foresight.Field{Label: cmp.Or(label, "Upload resume"), Kind: "file", Required: need, HTMLID: cv, Section: "Personal information"})
	}
	return out, nil
}

// d.vinci

func findDvinci(j foresight.Job) (ref, bool) {
	for _, u := range addresses(j) {
		p := parts(u)
		if i := slices.Index(p, "jobs"); strings.HasSuffix(u.Hostname(), ".dvinci-hr.com") && i == 1 && len(p) > 2 && digitsRx.MatchString(p[2]) && len(p[0]) == 2 {
			return ref{url: "https://" + u.Hostname() + "/" + p[0] + "/jobs/" + p[2] + "/form"}, true
		}
	}
	return ref{}, false
}

func readDvinci(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	s, err := pageOf(ctx, f, r, byID("application-form"))
	if err != nil {
		return nil, err
	}
	return s.labeled(nil)
}

// rexx

var rexxJobRx = regexp.MustCompile(`-j(\d+)\.html$`)

func findRexx(j foresight.Job) (ref, bool) {
	source, _ := origin(j)
	for _, u := range addresses(j) { // many employers show their rexx portal under an address of their own
		if m := rexxJobRx.FindStringSubmatchIndex(u.EscapedPath()); (source == "rexx" || strings.HasSuffix(u.Hostname(), ".rexx-systems.com")) && m != nil {
			return ref{url: "https://" + u.Hostname() + u.EscapedPath()[:m[0]] + "-f" + u.EscapedPath()[m[2]:m[3]] + ".html"}, true
		}
	}
	return ref{}, false
}

func readRexx(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	s, err := pageOf(ctx, f, r, func(n node) bool { return n.attr("name") == "bewerbung_form" })
	if err != nil {
		return nil, err
	}
	return s.labeled(func(n node, x *foresight.Field) bool {
		// The upload that fills the form from a CV is a help, not a question. The terms at the end are always required.
		if n.attr("name") == "cv_lebenslauf" {
			return false
		}
		if strings.HasPrefix(n.attr("name"), "agb") {
			x.Required = true
		}
		return true
	})
}

// labeled are the fields of a form in which every field has a label and every group a heading. adjust, when given, may
// correct a field or leave it out. What the page does not show is not asked, and a further line of an address without a
// label of its own neither.
func (s sheet) labeled(adjust func(node, *foresight.Field) bool) ([]foresight.Field, error) {
	var out []foresight.Field
	for _, name := range s.names {
		ns := s.fields[name]
		if strings.Contains(strings.ToLower(name), "captcha") {
			return nil, foresight.ErrCheck
		}
		if ns[0].hidden() {
			continue
		}
		n, x := ns[0], describe(ns)
		label, star := starred(s.labelOf(n).text())
		if label == "" {
			label, star = starred(cmp.Or(n.attr("data-label"), n.attr("title"), n.attr("aria-label")))
		}
		legend, starredGroup := starred(legendOf(n).text())
		x.Label, x.Section, x.Required = label, legend, x.Required || star
		if (x.Kind == "radio" || x.Kind == "checkbox") && len(ns) > 1 {
			if x.Kind == "checkbox" {
				x.Kind = "checkbox_group"
			}
			box := n.up(func(p node) bool { return p.attr("role") == "radiogroup" || p.attr("role") == "group" })
			group, need := starred(cmp.Or(s.labels[name].text(), s.form.first(byID(cmp.Or(box.attrOf("aria-labelledby"), "-"))).text()))
			x.Label, x.Required, x.HTMLID = cmp.Or(group, legend), x.Required || need || starredGroup || box.attrOf("aria-required") == "true", ""
			for _, o := range ns {
				t := s.labelOf(o).text()
				x.Options = append(x.Options, cmp.Or(t, o.attr("value")))
			}
		}
		if (x.Label != "" || x.Required) && (adjust == nil || adjust(n, &x)) {
			out = append(out, x)
		}
	}
	return out, nil
}
