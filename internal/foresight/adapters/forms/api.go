package forms

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// The systems that hand out their form as data.

func plain(s string) string { return strings.Join(strings.Fields(htmltext.Text(s)), " ") }

// Greenhouse: the public board API.

func findGreenhouse(j foresight.Job) (ref, bool) {
	if s, board := origin(j); s == "greenhouse" && slugRx.MatchString(board) && digitsRx.MatchString(j.ExternalID) {
		return ref{board: board, id: j.ExternalID}, true
	}
	for _, u := range addresses(j) {
		if !strings.HasSuffix(u.Hostname(), "greenhouse.io") {
			continue
		}
		if p := parts(u); len(p) >= 3 && p[1] == "jobs" && slugRx.MatchString(p[0]) && digitsRx.MatchString(p[2]) {
			return ref{board: p[0], id: p[2]}, true
		}
		if board, id := u.Query().Get("for"), u.Query().Get("token"); slugRx.MatchString(board) && digitsRx.MatchString(id) {
			return ref{board: board, id: id}, true
		}
	}
	return ref{}, false
}

type greenhouseField struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Values []struct {
		Label any `json:"label"`
	} `json:"values"`
}

type greenhouseQuestion struct {
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Required    bool              `json:"required"`
	Fields      []greenhouseField `json:"fields"`
}

var greenhouseKinds = map[string]string{"input_text": "text", "textarea": "textarea", "input_file": "file",
	"multi_value_single_select": "combobox", "multi_value_multi_select": "checkbox_group"}

// fields turns a question into the fields the page shows for it.
func (q greenhouseQuestion) fields(section string) []foresight.Field {
	i := slices.IndexFunc(q.Fields, func(x greenhouseField) bool { return x.Type != "input_hidden" })
	if i < 0 {
		return nil
	}
	x := q.Fields[i] // "Resume/CV" takes a file or a text; the file comes first
	kind, ok := greenhouseKinds[x.Type]
	if !ok {
		return nil
	}
	f := foresight.Field{Label: plain(q.Label), Kind: kind, Required: q.Required, Hint: plain(q.Description), Section: section, Name: x.Name,
		HTMLID: strings.TrimSuffix(x.Name, "[]")}
	for _, v := range x.Values {
		if s, ok := v.Label.(string); ok {
			f.Options = append(f.Options, plain(s))
		}
	}
	switch {
	case x.Name == "location":
		f.Kind = "combobox"
	case kind == "checkbox_group":
		f.Section, f.HTMLID = f.Label, ""
		if len(f.Options) == 1 {
			f.Kind = "checkbox"
		}
	case kind == "textarea":
		f.HTMLID = ""
	}
	if x.Name == "phone" { // the page puts the calling code beside it
		return []foresight.Field{f, {Label: "Country", Kind: "combobox", Required: q.Required, HTMLID: "country", Section: "Phone"}}
	}
	return []foresight.Field{f}
}

func readGreenhouse(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	var d struct {
		Company    string               `json:"company_name"`
		Questions  []greenhouseQuestion `json:"questions"`
		Location   []greenhouseQuestion `json:"location_questions"`
		Education  string               `json:"education"`
		Compliance []struct {
			Questions []greenhouseQuestion `json:"questions"`
		} `json:"compliance"`
		Demographic struct {
			Questions []struct {
				Label    string `json:"label"`
				Required bool   `json:"required"`
				Type     string `json:"type"`
				Options  []struct {
					Label string `json:"label"`
				} `json:"answer_options"`
			} `json:"questions"`
		} `json:"demographic_questions"`
		Data []struct {
			Processing bool `json:"requires_processing_consent"`
			Retention  bool `json:"requires_retention_consent"`
		} `json:"data_compliance"`
	}
	if err := f.GetJSON(ctx, "https://boards-api.greenhouse.io/v1/boards/"+url.PathEscape(r.board)+"/jobs/"+r.id+"?questions=true", &d); err != nil {
		return nil, err
	}
	if len(d.Questions) == 0 {
		return nil, errFormat
	}
	var out []foresight.Field
	for _, q := range slices.Concat(d.Questions, d.Location) {
		out = append(out, q.fields("Apply for this job")...)
	}
	if d.Education == "education_required" || d.Education == "education_optional" {
		need := d.Education == "education_required"
		school := func(label, kind, id string) foresight.Field {
			return foresight.Field{Label: label, Kind: kind, Required: need, HTMLID: id, Section: "education--form"}
		}
		out = append(out, school("School", "combobox", "school--0"), school("Degree", "combobox", "degree--0"))
		if need {
			out = append(out, school("End date month", "combobox", "end-month--0"), school("End date year", "text", "end-year--0"))
		}
	}
	for _, c := range d.Compliance {
		for _, q := range c.Questions {
			out = append(out, q.fields("Voluntary Self-Identification")...)
		}
	}
	for _, q := range d.Demographic.Questions {
		x := foresight.Field{Label: plain(q.Label), Kind: cmp.Or(greenhouseKinds[q.Type], "text"), Required: q.Required, Section: "Demographic Questions"}
		for _, o := range q.Options {
			x.Options = append(x.Options, plain(o.Label))
		}
		out = append(out, x)
	}
	if len(d.Data) > 0 {
		company := cmp.Or(d.Company, "the company")
		if d.Data[0].Processing {
			out = append(out, foresight.Field{Kind: "checkbox", Required: true,
				Label: company + " has my consent to collect, store, and process my data for the purpose of considering me for employment"})
		}
		if d.Data[0].Retention {
			out = append(out, foresight.Field{Kind: "checkbox",
				Label: "By checking this box, I agree to allow " + company + " to retain my data for future opportunities for employment"})
		}
	}
	return out, nil
}

// Ashby: the query its own job page sends for every visitor.

func findAshby(j foresight.Job) (ref, bool) {
	if s, board := origin(j); s == "ashby" && board != "" && uuidRx.MatchString(j.ExternalID) {
		return ref{board: board, id: j.ExternalID}, true
	}
	for _, u := range addresses(j) {
		if p := parts(u); u.Hostname() == "jobs.ashbyhq.com" && len(p) >= 2 && uuidRx.MatchString(p[1]) {
			return ref{board: p[0], id: p[1]}, true
		}
	}
	return ref{}, false
}

const (
	ashbyForm  = "{ sections { isHidden fieldEntries { field descriptionHtml isRequired isHidden } } }"
	ashbyQuery = "query ApiJobPosting($organizationHostedJobsPageName: String!, $jobPostingId: String!) { jobPosting(" +
		"organizationHostedJobsPageName: $organizationHostedJobsPageName, jobPostingId: $jobPostingId) { " +
		"applicationForm " + ashbyForm + " surveyForms " + ashbyForm + " } }"
)

type ashbySections struct {
	Sections []struct {
		Hidden  bool         `json:"isHidden"`
		Entries []ashbyEntry `json:"fieldEntries"`
	} `json:"sections"`
}

type ashbyEntry struct {
	Field struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Path   string `json:"path"`
		Values []struct {
			Label string `json:"label"`
		} `json:"selectableValues"`
	} `json:"field"`
	Description string `json:"descriptionHtml"`
	Required    bool   `json:"isRequired"`
	Hidden      bool   `json:"isHidden"`
}

func readAshby(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	var d struct {
		Data struct {
			Posting *struct {
				Form    *ashbySections  `json:"applicationForm"`
				Surveys []ashbySections `json:"surveyForms"`
			} `json:"jobPosting"`
		} `json:"data"`
	}
	if err := f.PostJSON(ctx, "https://jobs.ashbyhq.com/api/non-user-graphql?op=ApiJobPosting", map[string]any{"operationName": "ApiJobPosting", "query": ashbyQuery,
		"variables": map[string]string{"organizationHostedJobsPageName": r.board, "jobPostingId": r.id}}, &d); err != nil {
		return nil, err
	}
	p := d.Data.Posting
	if p == nil {
		return nil, foresight.ErrGone
	}
	if p.Form == nil {
		return nil, errFormat
	}
	var out []foresight.Field
	for _, form := range append([]ashbySections{*p.Form}, p.Surveys...) {
		for _, s := range form.Sections {
			for _, e := range s.Entries {
				if !s.Hidden && !e.Hidden {
					out = append(out, e.fields()...)
				}
			}
		}
	}
	return out, nil
}

func (e ashbyEntry) fields() []foresight.Field {
	x := foresight.Field{Label: plain(e.Field.Title), Kind: "text", Required: e.Required, Hint: plain(e.Description), Section: "Autofill from resume"}
	for _, v := range e.Field.Values {
		x.Options = append(x.Options, plain(v.Label))
	}
	switch e.Field.Type {
	case "LongText":
		x.Kind = "textarea"
	case "Boolean":
		x.Kind, x.Options = "radio", []string{"Yes", "No"}
	case "ValueSelect":
		x.Kind = "radio"
		if len(x.Options) > 8 {
			x.Kind = "combobox"
		}
	case "MultiValueSelect":
		x.Kind = "checkbox_group"
		if len(x.Options) == 1 {
			x.Kind, x.Label = "checkbox", cmp.Or(x.Label, x.Options[0])
		}
	case "Location":
		x.Kind = "combobox"
	case "File":
		x.Kind = "file"
	case "Number":
		x.InputType = "number"
	case "EducationHistory":
		return []foresight.Field{{Label: "School", Kind: "combobox", Required: e.Required, Section: x.Label},
			{Label: "Degree", Kind: "text", Section: x.Label}, {Label: "Field of study", Kind: "text", Section: x.Label}}
	}
	switch x.Kind {
	case "text":
		x.Name, x.HTMLID = e.Field.Path, e.Field.Path
	case "textarea":
		x.Name = e.Field.Path
	case "file":
		x.HTMLID = e.Field.Path
	}
	return []foresight.Field{x}
}

// Workable: the form its application page loads.

func findWorkable(j foresight.Job) (ref, bool) {
	if s, _ := origin(j); s == "workable" && slugRx.MatchString(j.ExternalID) {
		return ref{id: j.ExternalID}, true
	}
	for _, u := range addresses(j) {
		p := parts(u)
		if i := slices.Index(p, "j"); u.Hostname() == "apply.workable.com" && i >= 0 && i+1 < len(p) && slugRx.MatchString(p[i+1]) {
			return ref{id: p[i+1]}, true
		}
	}
	return ref{}, false
}

func readWorkable(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	var sections []struct {
		Name   string `json:"name"`
		Fields []struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			Label    string `json:"label"`
			Helper   string `json:"helper"`
			Required bool   `json:"required"`
			Single   bool   `json:"singleOption"`
			Options  []struct {
				Name  any `json:"name"`
				Value any `json:"value"`
			} `json:"options"`
		} `json:"fields"`
	}
	if err := f.GetJSON(ctx, "https://apply.workable.com/api/v1/jobs/"+url.PathEscape(r.id)+"/form", &sections); err != nil {
		return nil, err
	}
	var out []foresight.Field
	for _, s := range sections {
		for _, x := range s.Fields {
			fd := foresight.Field{Label: plain(cmp.Or(x.Label, x.ID)), Kind: "text", Required: x.Required, Hint: plain(x.Helper), Section: cmp.Or(s.Name, "Details"), Name: x.ID, HTMLID: x.ID}
			for _, o := range x.Options {
				v, _ := o.Value.(string)
				if v == "" {
					v, _ = o.Name.(string)
				}
				fd.Options = append(fd.Options, plain(v))
			}
			if x.ID == "privacy_policy" {
				x.Type = x.ID
			}
			switch x.Type {
			case "group", "complex": // lists of positions and degrees: the page fills them from the CV
				continue
			case "privacy_policy":
				fd.Kind, fd.Required, fd.Options = "checkbox", true, nil
				fd.Label = "I consent to the collection, processing and storage of my personal data for recruitment purposes, as described in the Privacy Notice."
			case "paragraph":
				fd.Kind, fd.HTMLID = "textarea", ""
			case "date":
				fd.Kind = "date"
			case "file":
				fd.Kind, fd.Name = "file", ""
			case "boolean":
				fd.Kind, fd.Options, fd.Name, fd.HTMLID = "radio", []string{"YES", "NO"}, "", ""
			case "dropdown":
				fd.Kind = "combobox"
			case "multiple":
				fd.Kind, fd.Name, fd.HTMLID = "checkbox_group", "", ""
				if x.Single {
					fd.Kind = "radio"
				}
			case "number":
				fd.InputType = "number"
			}
			out = append(out, fd)
		}
	}
	if len(out) == 0 {
		return nil, errFormat
	}
	return out, nil
}

// Personio and onlyfy: the application page carries its form as data for its own scripts.

var flightRx = regexp.MustCompile(`self\.__next_f\.push\(\[(1,"(?:[^"\\]|\\.)*")\]\)`)

// flight joins the data a page carries for its scripts.
func flight(page []byte) string {
	var b strings.Builder
	for _, m := range flightRx.FindAllSubmatch(page, -1) {
		var v []any
		if json.Unmarshal(slices.Concat([]byte("["), m[1], []byte("]")), &v) == nil && len(v) == 2 {
			s, _ := v[1].(string)
			b.WriteString(s)
		}
	}
	return b.String()
}

// embedded decodes the value that starts at i of a page's data.
func embedded(data string, i int, out any) error {
	if i < 0 || i >= len(data) || json.NewDecoder(strings.NewReader(data[i:])).Decode(out) != nil {
		return errFormat
	}
	return nil
}

func findPersonio(j foresight.Job) (ref, bool) {
	for _, u := range addresses(j) {
		h, p := u.Hostname(), parts(u)
		if (strings.HasSuffix(h, ".jobs.personio.de") || strings.HasSuffix(h, ".jobs.personio.com")) && len(p) >= 2 && p[0] == "job" && digitsRx.MatchString(p[1]) {
			return ref{url: "https://" + h + "/job/" + p[1] + "/apply"}, true
		}
	}
	return ref{}, false
}

type personioField struct {
	Name     string          `json:"name"`
	Label    string          `json:"label"`
	Type     string          `json:"type"`
	Required bool            `json:"required"`
	Order    float64         `json:"sortOrder"`
	Options  json.RawMessage `json:"options"`
}

func readPersonio(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	page, err := f.GetPage(ctx, r.url)
	if err != nil {
		return nil, err
	}
	data := flight(page)
	// The object that holds the fields and the documents starts before the fields.
	documents := strings.Index(data, `"documentCategories":[`)
	if documents < 0 {
		return nil, errFormat
	}
	fields := strings.LastIndex(data[:documents], `"fields":[`)
	if fields < 0 {
		return nil, errFormat
	}
	var d struct {
		Fields    []personioField `json:"fields"`
		Documents []struct {
			Name     string `json:"name"`
			Label    string `json:"label"`
			Required bool   `json:"required"`
		} `json:"documentCategories"`
	}
	if err := embedded(data, strings.LastIndex(data[:fields], "{"), &d); err != nil {
		return nil, err
	}
	slices.SortStableFunc(d.Fields, func(a, b personioField) int { return cmp.Compare(a.Order, b.Order) })
	var out []foresight.Field
	for _, x := range d.Fields {
		fd := foresight.Field{Label: plain(x.Label), Kind: "text", Required: x.Required, Name: x.Name, HTMLID: "field-" + x.Name, Section: "Dokumente", Options: choicesOf(x.Options)}
		switch x.Type {
		case "option":
			fd.Kind, fd.HTMLID = "select", ""
		case "date":
			fd.Kind = "date"
		}
		out = append(out, fd)
	}
	for _, x := range d.Documents {
		out = append(out, foresight.Field{Label: plain(x.Label), Kind: "file", Required: x.Required, HTMLID: "doc-input-" + x.Name, Section: "Dokumente", Multiple: true})
	}
	return out, nil
}

// choicesOf reads choices given as an object by key or as a list, in their order.
func choicesOf(raw json.RawMessage) []string {
	var out []string
	d := json.NewDecoder(bytes.NewReader(raw))
	switch t, _ := d.Token(); t {
	case json.Delim('{'):
		for d.More() {
			var v any
			if _, err := d.Token(); err != nil || d.Decode(&v) != nil {
				return out
			}
			if s, ok := v.(string); ok {
				out = append(out, plain(s))
			}
		}
	case json.Delim('['):
		for d.More() {
			var v any
			if d.Decode(&v) != nil {
				return out
			}
			if m, ok := v.(map[string]any); ok {
				v = m["label"]
			}
			if s, ok := v.(string); ok {
				out = append(out, plain(s))
			}
		}
	}
	return out
}

func findOnlyfy(j foresight.Job) (ref, bool) {
	for _, u := range addresses(j) {
		p := parts(u)
		if i := slices.Index(p, "job"); strings.HasSuffix(u.Hostname(), ".onlyfy.jobs") && i >= 0 {
			for _, id := range slices.Backward(p[i+1:]) {
				if len(id) >= 20 && slugRx.MatchString(id) {
					return ref{url: "https://" + u.Hostname() + "/application/de/apply/" + id}, true
				}
			}
		}
	}
	return ref{}, false
}

func readOnlyfy(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error) {
	page, err := f.GetPage(ctx, r.url)
	if err != nil {
		return nil, err
	}
	const mark = `"applicationForm":`
	data := flight(page)
	at := strings.Index(data, mark)
	if at < 0 { // the page of a closed job answers all the same
		if strings.Contains(string(page), "nicht mehr verfügbar") {
			return nil, foresight.ErrGone
		}
		return nil, errFormat
	}
	var d struct {
		Steps []struct {
			Key    string `json:"key"`
			Fields []struct {
				Name     string `json:"name"`
				Label    string `json:"label"`
				Type     string `json:"type"`
				Required bool   `json:"required"`
				Meta     struct {
					Options []struct {
						Label string `json:"label"`
					} `json:"options"`
				} `json:"meta"`
			} `json:"fields"`
		} `json:"steps"`
	}
	if err := embedded(data, at+len(mark), &d); err != nil {
		return nil, err
	}
	var out []foresight.Field
	for _, s := range d.Steps {
		for _, x := range s.Fields {
			fd := foresight.Field{Label: plain(x.Label), Kind: "text", Required: x.Required, Name: x.Name, Section: s.Key}
			for _, o := range x.Meta.Options {
				fd.Options = append(fd.Options, plain(o.Label))
			}
			switch x.Type {
			case "single_choice":
				fd.Kind = "select"
			case "multiple_choice":
				fd.Kind = "checkbox_group"
			case "checkbox", "consent", "boolean":
				fd.Kind = "checkbox"
			case "textarea", "long_text", "multiline_text":
				fd.Kind = "textarea"
			case "file", "date":
				fd.Kind = x.Type
			case "email", "tel", "number":
				fd.InputType = x.Type
			case "translatable_text": // shown, not asked
				continue
			}
			if fd.Label != "" {
				out = append(out, fd)
			}
		}
	}
	return out, nil
}
