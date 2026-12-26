package web

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// About me: everything the agent knows, as statements with values to tap, the CV as a page, stories, files and saved
// answers. A statement opens into the control that fits it and saves on its own.

// factKeys are the statements in their order.
var factKeys = []string{"look", "place", "pay", "start", "permit", "speak", "years", "travel", "kind", "out", "settled", "contact", "links"}

// rareKeys are details few forms ask for. They show once they are known or a form asked, and in the search.
var rareKeys = []string{"salutation", "pronouns", "birth_date", "nationality", "drivers_license", "ai_use", "operating_system", "heard_from",
	"relatives", "public_office", "restrictions", "side_jobs", "recording", "checks", "clearance", "military", "interview_rules", "ties", "diversity", "talent_pool"}

// rareFacts are the profile keys behind the rare details.
var rareFacts = map[string]string{"salutation": "personal.salutation", "pronouns": "personal.pronouns", "birth_date": "personal.birth_date",
	"nationality": "personal.nationality", "drivers_license": "work.drivers_license", "ai_use": "work.ai_use", "operating_system": "work.operating_system",
	"heard_from": "work.heard_from", "interview_rules": "statement.interview_rules", "ties": "statement.ties", "relatives": "statement.relatives", "public_office": "statement.public_office", "restrictions": "statement.restrictions",
	"side_jobs": "statement.side_jobs", "recording": "statement.recording", "checks": "statement.checks", "clearance": "statement.clearance", "military": "statement.military"}

// fixedValues are the choices of details that are neither free text nor a general statement.
var fixedValues = map[string][]string{"ai_use": {"none", "sometimes", "daily", "builder"}, "operating_system": {"linux", "macos", "windows"}}

// askedFor finds the rare detail a form question is about.
var askedFor = map[string]*regexp.Regexp{
	"salutation": regexp.MustCompile(`salutation|anrede|\btitle\b`), "pronouns": regexp.MustCompile(`pronoun|pronomen`),
	"birth_date": regexp.MustCompile(`birth|geburt`), "nationality": regexp.MustCompile(`nationality|citizenship|staatsang`),
	"drivers_license": regexp.MustCompile(`driv\w+ licen|fuhrerschein|fuehrerschein`), "heard_from": regexp.MustCompile(`hear about|aufmerksam`),
	"relatives": regexp.MustCompile(`relative|verwandt`), "public_office": regexp.MustCompile(`public office|government official|amtstrager|offentliches amt`),
	"restrictions": regexp.MustCompile(`non.?compete|wettbewerb`), "side_jobs": regexp.MustCompile(`side job|nebent`), "recording": regexp.MustCompile(`record|transcri|aufzeichn`),
	"checks": regexp.MustCompile(`background check|reference check|fuhrungszeugnis`), "clearance": regexp.MustCompile(`clearance|sicherheitsuberprufung`),
	"military": regexp.MustCompile(`military|wehrdienst`), "interview_rules": regexp.MustCompile(`interview (rules|guidelines|polic)|regeln fur (das|die) (gesprach|interview)`),
}

// mine is what the statements are made of.
type mine struct {
	snap      profile.Snapshot
	companies []string
	words     []string
	email     string
}

func (s *Server) mine(ctx context.Context, u *identity.User) (mine, error) {
	m := mine{email: u.Email}
	var err error
	if m.snap, err = s.Profile.Get(ctx, u.ID); err != nil {
		return m, err
	}
	blocked, err := s.blocklist(ctx, u)
	if err != nil {
		return m, err
	}
	m.companies, m.words = patterns(blocked, "company"), patterns(blocked, "keyword")
	return m, nil
}

func (s *Server) mePage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.renderMe(w, r, u, http.StatusOK, "")
}

// meInvalid shows the page with a message.
func (s *Server) meInvalid(w http.ResponseWriter, r *http.Request, u *identity.User, status int, key string) {
	w.Header().Set("HX-Replace-Url", "/me")
	s.renderMe(w, r, u, status, T(r.Context(), key))
}

func (s *Server) renderMe(w http.ResponseWriter, r *http.Request, u *identity.User, status int, problem string) {
	ctx := r.Context()
	m, err := s.mine(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	q, edit := strings.TrimSpace(r.URL.Query().Get("q")), r.URL.Query().Get("edit")
	if len(q) > 100 {
		q = strings.ToValidUTF8(q[:100], "")
	}
	pe, wk := m.snap.Profile.Personal, m.snap.Profile.Work
	d := views.MeData{Name: u.DisplayName, Query: q, Error: problem, SkillEdit: edit == "skills",
		Person: cmp.Or(strings.TrimSpace(pe.FirstName+" "+pe.LastName), u.DisplayName), Role: strings.Join(nonEmpty(wk.CurrentTitle, pe.City), ", ")}
	asked := s.askedRare(ctx, u)
	for _, k := range factKeys {
		d.Facts = append(d.Facts, m.fact(ctx, k, edit == k))
	}
	for _, k := range rareKeys {
		f, ok := m.rare(ctx, k, edit == k)
		if ok && (!f.Open || asked[k] || edit == k || q != "") {
			d.Rare = append(d.Rare, f)
		}
	}
	d.Skills = m.skills()
	d.Stories = m.stories(ctx, edit)
	if err := s.meLists(ctx, u, &d, edit); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if q != "" {
		findIn(ctx, &d, q)
	}
	if partial(r) && r.Method == http.MethodGet {
		s.render(w, r, status, views.MeBody(d))
		return
	}
	s.render(w, r, status, views.MePage(d))
}

// meLists adds the stations, files and saved answers.
func (s *Server) meLists(ctx context.Context, u *identity.User, d *views.MeData, edit string) error {
	if s.Stations != nil {
		work, err := s.Stations.WorkExperiences(ctx, u.ID)
		if err != nil {
			return err
		}
		edu, err := s.Stations.Educations(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, x := range work {
			row := experienceRow(x)
			row.Edit = edit == "station-work-"+row.ID
			d.Work = append(d.Work, row)
		}
		for _, x := range edu {
			row := educationRow(x)
			row.Edit = edit == "station-education-"+row.ID
			d.Education = append(d.Education, row)
		}
	}
	var err error
	if d.Documents, err = s.documentRows(ctx, u); err != nil {
		return err
	}
	if s.Items == nil {
		return nil
	}
	texts, err := s.Items.TextBlocks(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, x := range texts {
		d.Answers = append(d.Answers, views.AnswerRow{ID: x.ID.String(), Question: x.Name, Answer: x.Body, Letter: true})
	}
	list, err := s.Items.Answers(ctx, u.ID)
	if err != nil {
		return err
	}
	var uses map[string]int
	if s.Apps != nil {
		uses, _ = s.Apps.AnswerUsage(ctx, u.ID) // a count, not worth failing the page for
	}
	for _, a := range list {
		d.Answers = append(d.Answers, views.AnswerRow{ID: a.ID.String(), Question: a.Question, Answer: a.Answer, Uses: uses[a.ID.String()], One: a.Application != ""})
	}
	return nil
}

// askedRare are the rare details a form of the user asked for.
func (s *Server) askedRare(ctx context.Context, u *identity.User) map[string]bool {
	out := map[string]bool{}
	if s.Apps == nil {
		return out
	}
	waiting, err := s.Apps.Waiting(ctx, u.ID)
	if err != nil {
		s.Logger.WarnContext(ctx, "waiting applications", "err", err)
		return out
	}
	for _, w := range waiting {
		for _, q := range w.Questions {
			label := profile.NormalizeQuestion(q.Label)
			for k, rx := range askedFor {
				out[k] = out[k] || rx.MatchString(label)
			}
		}
	}
	return out
}

// findIn keeps what has the words of the search, in its text or the name of the detail.
func findIn(ctx context.Context, d *views.MeData, q string) {
	words := strings.Fields(strings.ToLower(q))
	hit := func(vs ...string) bool {
		text := strings.ToLower(strings.Join(vs, " "))
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
	}
	facts := func(fs []views.Fact) []views.Fact {
		return slices.DeleteFunc(fs, func(f views.Fact) bool {
			text := T(ctx, "find."+f.Key)
			for _, p := range f.Parts {
				text += " " + p.Text
			}
			return !hit(text)
		})
	}
	d.Facts, d.Rare = facts(d.Facts), facts(d.Rare)
	d.Skills = slices.DeleteFunc(d.Skills, func(x views.SkillRow) bool { return !hit(x.Name) })
	d.Stories = slices.DeleteFunc(d.Stories, func(x views.StoryRow) bool { return !hit(T(ctx, "story."+x.Topic), x.Text) })
	d.Work = slices.DeleteFunc(d.Work, func(x views.ExperienceRow) bool {
		return !hit(x.Company, x.Title, x.Location, strings.Join(x.Bullets, " "))
	})
	d.Education = slices.DeleteFunc(d.Education, func(x views.EducationRow) bool { return !hit(x.Institution, x.Degree, x.FieldOfStudy) })
	d.Documents = slices.DeleteFunc(d.Documents, func(x views.DocumentRow) bool { return !hit(x.Name, x.Label, T(ctx, "document.kind."+x.Kind)) })
	d.Answers = slices.DeleteFunc(d.Answers, func(x views.AnswerRow) bool { return !hit(x.Question, x.Answer) })
}

// sentence turns a catalog text with {names} into parts whose values can be tapped.
func sentence(ctx context.Context, key string, values map[string]string) []views.FactPart {
	var out []views.FactPart
	text := T(ctx, key)
	for {
		i := strings.IndexByte(text, '{')
		j := strings.IndexByte(text, '}')
		if i < 0 || j < i {
			if text != "" {
				out = append(out, views.FactPart{Text: text})
			}
			return out
		}
		if i > 0 {
			out = append(out, views.FactPart{Text: text[:i]})
		}
		out = append(out, views.FactPart{Text: values[text[i+1:j]], Value: true})
		text = text[j+1:]
	}
}

// fact is a statement as the user reads it, or its form.
func (m mine) fact(ctx context.Context, key string, edit bool) views.Fact {
	f := views.Fact{Key: key, Edit: edit}
	if edit {
		f.Form = m.form(ctx, key)
		return f
	}
	p, pe, wk := m.snap.Preferences, m.snap.Profile.Personal, m.snap.Profile.Work
	say := func(name string, values map[string]string) { f.Parts = sentence(ctx, "me.fact."+name, values) }
	open := func(name string) {
		f.Open = true
		f.Parts = sentence(ctx, "me.open."+name, map[string]string{"add": T(ctx, "me.add")})
	}
	switch key {
	case "look":
		switch {
		case len(p.Titles) == 0:
			open(key)
		case len(p.ExcludeTitles) > 0:
			say("look_not", map[string]string{"titles": orList(ctx, p.Titles), "not": orList(ctx, p.ExcludeTitles)})
		default:
			say("look", map[string]string{"titles": orList(ctx, p.Titles)})
		}
	case "place":
		places := slices.Clone(p.Locations)
		if p.Remote {
			places = append(places, cmp.Or(remoteIn(ctx, p.RemoteRegions), T(ctx, "search.remote")))
		}
		switch n, err := strconv.Atoi(wk.OfficeDays); {
		case len(places) == 0:
			open(key)
		case len(p.Locations) == 0:
			say("place_remote", map[string]string{"places": places[0]})
		case err == nil:
			say("place_days", map[string]string{"places": orList(ctx, places), "days": T(ctx, "me.days", "n", n)})
		default:
			say("place", map[string]string{"places": orList(ctx, places)})
		}
	case "pay":
		least := ""
		if p.MinSalary > 0 {
			least = views.Amount(ctx, strconv.Itoa(p.MinSalary)) + " €"
		}
		switch name := payWords(ctx, wk.SalaryExpectation); {
		case least == "" && name == "":
			open(key)
		case wk.SalaryExpectation == profile.Negotiable && least == "":
			say("pay_open", map[string]string{"name": name})
		case wk.SalaryExpectation == profile.Negotiable:
			say("pay_open_least", map[string]string{"least": least, "name": name})
		case least == "":
			say("pay_name", map[string]string{"name": name})
		case name == "":
			say("pay_least", map[string]string{"least": least})
		default:
			say("pay", map[string]string{"least": least, "name": name})
		}
	case "start":
		switch {
		case wk.EarliestStart != "":
			say("start_on", map[string]string{"date": dateWords(ctx, wk.EarliestStart)})
		case wk.NoticePeriod != "":
			say("start", map[string]string{"notice": wk.NoticePeriod})
		default:
			open(key)
		}
	case "permit":
		if places, known := wk.MayWork(); known {
			say("permit", map[string]string{"places": views.SentenceList(ctx, countryWords(ctx, places))})
		} else {
			open(key)
		}
	case "speak":
		if len(m.snap.Profile.Languages) == 0 {
			open(key)
			break
		}
		var ls []string
		for _, l := range m.snap.Profile.Languages {
			ls = append(ls, languageWords(ctx, l))
		}
		say("speak", map[string]string{"languages": views.SentenceList(ctx, ls)})
	case "settled":
		if m.snap.Profile.Settled {
			say("settled", map[string]string{"not": T(ctx, "me.not_done")})
		} else {
			f.Open = true
			f.Parts = sentence(ctx, "me.open.settled", map[string]string{"add": T(ctx, "me.confirm")})
		}
	case "travel":
		if wk.Travel == "" {
			open(key)
		} else {
			say("travel", map[string]string{"travel": views.Travel(ctx, wk.Travel)})
		}
	case "out":
		if out := slices.Concat(m.companies, m.words); len(out) > 0 {
			say("out", map[string]string{"what": orList(ctx, out)})
		} else {
			open(key)
		}
	case "contact":
		name := strings.TrimSpace(pe.FirstName + " " + pe.LastName)
		ways := nonEmpty(cmp.Or(pe.Email, m.email), pe.Phone)
		if name == "" {
			open(key)
			break
		}
		if addr := strings.Join(nonEmpty(pe.Street, strings.TrimSpace(pe.PostalCode+" "+pe.City), pe.Country), ", "); addr != "" {
			say("contact", map[string]string{"name": name, "ways": views.SentenceList(ctx, ways), "address": addr})
		} else {
			say("contact_short", map[string]string{"name": name, "ways": views.SentenceList(ctx, ways)})
		}
	case "links":
		var ls []string
		for _, l := range nonEmpty(pe.LinkedIn, pe.GitHub, pe.Website) {
			ls = append(ls, strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(l, "https://"), "www."), "/"))
		}
		if len(ls) == 0 {
			open(key)
		} else {
			say("links", map[string]string{"links": views.SentenceList(ctx, ls)})
		}
	case "years":
		n, err := strconv.Atoi(wk.YearsTotal)
		switch {
		case err != nil:
			open(key)
		case wk.CurrentTitle != "":
			say("years_as", map[string]string{"years": T(ctx, "me.years", "n", n), "title": strings.Join(nonEmpty(wk.CurrentTitle, wk.CurrentEmployer), ", ")})
		default:
			say("years", map[string]string{"years": T(ctx, "me.years", "n", n)})
		}
	case "kind":
		st := m.snap.Profile.Statements
		var ks []string
		if st.WorkingTime != "" {
			ks = append(ks, T(ctx, "me.kind."+st.WorkingTime))
		}
		switch st.Contract {
		case "":
		case "either":
			ks = append(ks, T(ctx, "me.kind.any"))
		default:
			ks = append(ks, T(ctx, "me.kind."+st.Contract))
		}
		if len(ks) == 0 {
			open(key)
		} else {
			say("kind", map[string]string{"kind": strings.Join(ks, ", ")})
		}
	}
	return f
}

// rare is a detail few forms ask for; false when this version of the profile does not have it.
func (m mine) rare(ctx context.Context, key string, edit bool) (views.Fact, bool) {
	f := views.Fact{Key: key, Edit: edit, Values: slices.Clone(profile.StatementValues["statement."+key])}
	if len(f.Values) == 0 {
		f.Values = fixedValues[key]
	}
	var v string
	switch key {
	case "diversity":
		v = cmp.Or(m.snap.Preferences.Diversity, "decline")
	case "talent_pool":
		v = strconv.FormatBool(m.snap.Preferences.TalentPool)
	default:
		said, _, known := m.snap.Profile.Fact(rareFacts[key])
		if !known {
			return f, false
		}
		v = said
	}
	if edit {
		f.Form = views.Form{Values: map[string]string{key: v}}
		return f, true
	}
	name := T(ctx, "field."+key)
	switch {
	case v == "":
		f.Open = true
		v = T(ctx, "me.add")
	case key == "birth_date":
		v = dateWords(ctx, v)
	case key == "talent_pool":
		v = T(ctx, map[string]string{"true": "word.yes", "false": "word.no"}[v])
	case key == "salutation", key == "diversity":
		v = T(ctx, key+"."+v)
	case len(f.Values) > 0:
		v = T(ctx, "statement."+key+"."+v)
	}
	f.Parts = []views.FactPart{{Text: name + ": "}, {Text: v, Value: true}}
	return f, true
}

func remoteIn(ctx context.Context, regions []string) string {
	if len(regions) == 0 {
		return ""
	}
	return T(ctx, "search.remote_in", "where", orList(ctx, regionWords(ctx, regions)))
}

// payWords says the salary to name; "" for text of earlier times that is none: forms get nothing from it either.
func payWords(ctx context.Context, v string) string {
	v, ok := profile.ReadSalary(v)
	switch from, to, isRange := strings.Cut(v, "-"); {
	case !ok || v == "":
		return ""
	case v == profile.Negotiable:
		return T(ctx, "me.negotiable")
	case isRange:
		return T(ctx, "me.pay_range", "from", views.Amount(ctx, from), "to", views.Amount(ctx, to))
	}
	return views.Amount(ctx, v) + " €"
}

func dateWords(ctx context.Context, v string) string {
	if t, err := time.Parse(time.DateOnly, v); err == nil {
		return views.Date(ctx, t.Add(12*time.Hour))
	}
	return v
}

// euCountries is how a profile says "the EU, the EEA and Switzerland" (profile.Work.WorkCountries).
const euCountries = "EU"

func countryWords(ctx context.Context, places []string) []string {
	out := slices.Clone(places)
	for i, p := range out {
		if p == euCountries {
			out[i] = T(ctx, "me.eu")
		} else {
			out[i] = regionWord(ctx, p)
		}
	}
	return out
}

// withArticle are countries that stand with an article behind "in".
var withArticle = map[i18n.Locale]map[string]string{
	i18n.DE: {"CH": "der Schweiz", "US": "den USA", "GB": "Großbritannien", "NL": "den Niederlanden", "TR": "der Türkei", "SK": "der Slowakei", "UA": "der Ukraine", "AE": "den Vereinigten Arabischen Emiraten", "PH": "den Philippinen",
		"DO": "der Dominikanischen Republik", "CI": "der Elfenbeinküste", "IR": "dem Iran", "IQ": "dem Irak", "LB": "dem Libanon", "MN": "der Mongolei"},
	i18n.EN: {"US": "the USA", "GB": "the UK", "NL": "the Netherlands", "AE": "the United Arab Emirates", "PH": "the Philippines", "DO": "the Dominican Republic"},
}

// regionWord is a country or region in the reader's language as it stands behind "in"; anything else stays as typed.
func regionWord(ctx context.Context, region string) string {
	l := views.Locale(ctx)
	if code := places.CountryCode(region); code != "" {
		return cmp.Or(withArticle[l][code], places.CountryName(code, string(l)), region)
	}
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "eu", "european union", "europäische union":
		return T(ctx, "region.eu")
	case "dach":
		return T(ctx, "region.dach")
	case "europe", "europa":
		return T(ctx, "region.europe")
	}
	return region
}

func regionWords(ctx context.Context, regions []string) []string {
	out := make([]string, len(regions))
	for i, r := range regions {
		out[i] = regionWord(ctx, r)
	}
	return out
}

func languageWords(ctx context.Context, l profile.Language) string {
	switch key := "level." + strings.ToLower(l.Level); {
	case l.Level == "":
		return l.Name
	case strings.EqualFold(l.Level, "native"):
		return T(ctx, "me.native", "language", l.Name)
	case T(ctx, key) != key:
		return T(ctx, "me.speaks", "language", l.Name, "level", strings.ToUpper(l.Level))
	}
	return l.Name + " (" + l.Level + ")"
}

// form holds the stored values behind a statement.
func (m mine) form(ctx context.Context, key string) views.Form {
	p, pe, wk, st := m.snap.Preferences, m.snap.Profile.Personal, m.snap.Profile.Work, m.snap.Profile.Statements
	f := views.Form{Values: map[string]string{}, Checks: map[string]bool{}}
	set := func(kv ...string) {
		for i := 0; i+1 < len(kv); i += 2 {
			f.Values[kv[i]] = kv[i+1]
		}
	}
	switch key {
	case "look":
		set("titles", joinLines(p.Titles), "exclude_titles", joinLines(p.ExcludeTitles))
	case "place":
		set("locations", joinLines(p.Locations), "remote_regions", joinLines(p.RemoteRegions), "office_days", wk.OfficeDays, "relocate", wk.WillingToRelocate.Fact())
		f.Checks["remote"] = p.Remote
	case "pay":
		if p.MinSalary > 0 {
			set("min_salary", views.Amount(ctx, strconv.Itoa(p.MinSalary)))
		}
		set("salary_expectation", strings.TrimSuffix(payWords(ctx, wk.SalaryExpectation), " €"))
	case "start":
		set("start", startValue(ctx, wk), "notice_period", wk.NoticePeriod, "earliest_start", wk.EarliestStart)
	case "permit":
		places, _ := wk.MayWork()
		set("work_countries", joinLines(slices.DeleteFunc(slices.Clone(places), func(p string) bool { return p == euCountries })), "sponsorship", wk.NeedsSponsorship.Fact(), "relocate", wk.WillingToRelocate.Fact())
		f.Checks["work_eu"] = slices.Contains(places, euCountries)
	case "speak":
		for i, l := range m.snap.Profile.Languages {
			set("language-"+strconv.Itoa(i), l.Name, "level-"+strconv.Itoa(i), l.Level)
		}
	case "settled":
		f.Checks["settled"] = m.snap.Profile.Settled
	case "travel":
		set("travel", wk.Travel)
	case "out":
		set("exclude_companies", joinLines(m.companies), "exclude_words", joinLines(m.words))
	case "contact":
		set("first_name", pe.FirstName, "last_name", pe.LastName, "email", cmp.Or(pe.Email, m.email), "phone", pe.Phone, "street", pe.Street,
			"postal_code", pe.PostalCode, "city", pe.City, "country", pe.Country)
	case "links":
		set("linkedin", pe.LinkedIn, "github", pe.GitHub, "website", pe.Website)
	case "years":
		set("years_total", wk.YearsTotal, "years_relevant", wk.YearsRelevant, "current_title", wk.CurrentTitle, "current_employer", wk.CurrentEmployer)
	case "kind":
		set("working_time", st.WorkingTime, "contract", st.Contract)
	}
	return f
}

// startChoices are the usual notice periods in months; the text of each is stored in the reader's language.
var startChoices = []string{"now", "1", "3", "6"}

func startValue(ctx context.Context, wk profile.Work) string {
	if wk.EarliestStart != "" {
		return "other"
	}
	for _, c := range startChoices {
		if wk.NoticePeriod != "" && (wk.NoticePeriod == T(ctx, "start.stored."+c) || wk.NoticePeriod == i18n.T(i18n.EN, "start.stored."+c, nil) || wk.NoticePeriod == i18n.T(i18n.DE, "start.stored."+c, nil)) {
			return c
		}
	}
	if wk.NoticePeriod != "" {
		return "other"
	}
	return ""
}

// readStart reads when the user can start: a usual notice period, or their own words or date.
func readStart(r *http.Request, wk *profile.Work) []profile.FieldError {
	v := posted(r)
	switch c := v("start"); {
	case slices.Contains(startChoices, c):
		wk.NoticePeriod, wk.EarliestStart = T(r.Context(), "start.stored."+c), ""
	case c == "other":
		return readFacts(v, map[string]*string{"notice_period": &wk.NoticePeriod, "earliest_start": &wk.EarliestStart})
	}
	return nil
}

// readFacts stores posted fields of Work, or says which of them are wrong.
func readFacts(v func(string) string, fields map[string]*string) (errs []profile.FieldError) {
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		stored, code := profile.ReadFact("work."+name, v(name))
		if code != "" {
			errs = append(errs, profile.FieldError{Field: name, Code: code})
			continue
		}
		*fields[name] = stored
	}
	return errs
}

func unknownPlace(field string, list []string) []profile.FieldError {
	if profile.UnknownPlace(list) != "" {
		return []profile.FieldError{{Field: field, Code: "profile.error.country"}}
	}
	return nil
}

// posted reads trimmed form values.
func posted(r *http.Request) func(string) string {
	return func(name string) string { return strings.TrimSpace(strings.ToValidUTF8(r.PostFormValue(name), "")) }
}

func joinLines(vs []string) string { return strings.Join(vs, "\n") }

// readVisaFree reads where the user may work without a visa, the EU by its tick and other countries by name, and
// brings the older yes/no answer about the EU in line with it.
func readVisaFree(r *http.Request, wk *profile.Work) []profile.FieldError {
	wk.WorkCountries = profile.Lines(r.PostFormValue("work_countries"))
	errs := unknownPlace("work_countries", wk.WorkCountries)
	switch {
	case r.PostFormValue("work_eu") == "on":
		wk.WorkCountries, wk.WorkAuthorizedEU = append([]string{euCountries}, wk.WorkCountries...), profile.Yes
	case len(wk.WorkCountries) > 0:
		wk.WorkAuthorizedEU = profile.No
	case wk.WorkAuthorizedEU == profile.Yes:
		wk.WorkAuthorizedEU = profile.Unknown
	}
	return errs
}

// amount reads a yearly salary with or without separators; ok is false for anything but a number.
func amount(v string) (int, bool) {
	v = strings.NewReplacer(".", "", ",", "", " ", "", "\u00a0", "", "€", "").Replace(v)
	if v == "" {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n >= 0
}

// apply changes the statement from the posted form; it returns the fields that are wrong.
func (m *mine) apply(r *http.Request, key string) []profile.FieldError {
	v := posted(r)
	p, pe, wk := &m.snap.Preferences, &m.snap.Profile.Personal, &m.snap.Profile.Work
	lines := func(name string) []string { return profile.Lines(r.PostFormValue(name)) }
	switch key {
	case "look":
		p.Titles, p.ExcludeTitles = lines("titles"), lines("exclude_titles")
		if len(p.Titles) == 0 {
			return []profile.FieldError{{Field: "titles", Code: "profile.error.required"}}
		}
	case "place":
		p.Locations, p.RemoteRegions, p.Remote = lines("locations"), lines("remote_regions"), v("remote") == "on"
		wk.OfficeDays, wk.WillingToRelocate = v("office_days"), profile.ParseTri(v("relocate"))
		return unknownPlace("remote_regions", p.RemoteRegions)
	case "pay":
		n, ok := amount(v("min_salary"))
		if !ok {
			return []profile.FieldError{{Field: "min_salary", Code: "profile.error.invalid"}}
		}
		p.MinSalary = n
		return readFacts(v, map[string]*string{"salary_expectation": &wk.SalaryExpectation})
	case "start":
		return readStart(r, wk)
	case "permit":
		wk.NeedsSponsorship = profile.ParseTri(v("sponsorship"))
		return readVisaFree(r, wk)
	case "speak":
		m.snap.Profile.Languages = nil
		for i := range 6 {
			if name := v("language-" + strconv.Itoa(i)); name != "" {
				m.snap.Profile.Languages = append(m.snap.Profile.Languages, profile.Language{Name: name, Level: v("level-" + strconv.Itoa(i))})
			}
		}
	case "settled":
		m.snap.Profile.Settled = v("settled") == "1"
	case "travel":
		wk.Travel = v("travel")
	case "out":
		m.companies, m.words = lines("exclude_companies"), lines("exclude_words")
	case "contact":
		pe.FirstName, pe.LastName, pe.Email, pe.Phone = v("first_name"), v("last_name"), v("email"), v("phone")
		pe.Street, pe.PostalCode, pe.City, pe.Country = v("street"), v("postal_code"), v("city"), v("country")
		if _, code := profile.ReadFact("personal.country", pe.Country); code != "" {
			return []profile.FieldError{{Field: "country", Code: code}}
		}
	case "links":
		pe.LinkedIn, pe.GitHub, pe.Website = profile.WebURL(v("linkedin")), profile.WebURL(v("github")), profile.WebURL(v("website"))
	case "years":
		wk.CurrentTitle, wk.CurrentEmployer = v("current_title"), v("current_employer")
		return readFacts(v, map[string]*string{"years_total": &wk.YearsTotal, "years_relevant": &wk.YearsRelevant})
	case "kind":
		m.snap.Profile.Statements.WorkingTime, m.snap.Profile.Statements.Contract = v("working_time"), v("contract")
	case "diversity":
		p.Diversity = v(key)
	case "talent_pool":
		p.TalentPool = v(key) == "true"
	default:
		m.snap.Profile.SetFact(rareFacts[key], v(key))
	}
	return nil
}

func fieldErrors(ctx context.Context, errs []profile.FieldError) map[string]string {
	out := map[string]string{}
	for _, f := range errs {
		if _, ok := out[f.Field]; !ok {
			out[f.Field] = T(ctx, f.Code)
		}
	}
	return out
}

func invalidFields(err error) []profile.FieldError {
	var ve *profile.ValidationError
	if errors.As(err, &ve) {
		return ve.Fields
	}
	return nil
}

// view is a statement or a rare detail; false for a key nobody knows.
func (m mine) view(ctx context.Context, key string, edit bool) (views.Fact, bool) {
	switch {
	case slices.Contains(factKeys, key):
		return m.fact(ctx, key, edit), true
	case slices.Contains(rareKeys, key):
		return m.rare(ctx, key, edit)
	}
	return views.Fact{}, false
}

// factPart shows one statement, or its form with ?edit=1.
func (s *Server) factPart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	m, err := s.mine(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	f, ok := m.view(r.Context(), r.PathValue("key"), r.URL.Query().Get("edit") != "")
	if !ok {
		s.notFound(w, r, u)
		return
	}
	s.render(w, r, http.StatusOK, views.FactItem(f))
}

// factSave stores one statement and shows it again.
func (s *Server) factSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx, key := r.Context(), r.PathValue("key")
	m, err := s.mine(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if _, ok := m.view(ctx, key, false); !ok {
		s.notFound(w, r, u)
		return
	}
	old := m
	errs := m.apply(r, key)
	if len(errs) == 0 {
		err = s.saveMine(ctx, u, old, m)
		errs = invalidFields(err)
	}
	if err != nil && len(errs) == 0 {
		if errors.Is(err, profile.ErrConflict) {
			s.meInvalid(w, r, u, http.StatusConflict, "me.conflict")
			return
		}
		s.failed(w, r, u, err)
		return
	}
	if len(errs) > 0 {
		f, _ := m.view(ctx, key, true)
		f.Form.Errors = fieldErrors(ctx, errs)
		for k := range f.Form.Values { // what they typed, to correct it
			if r.PostForm.Has(k) {
				f.Form.Values[k] = r.PostForm.Get(k)
			}
		}
		if !partial(r) {
			s.renderMe(w, r, u, http.StatusUnprocessableEntity, T(ctx, "me.invalid"))
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, views.FactItem(f))
		return
	}
	if !partial(r) {
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/me#fact-"+key, http.StatusSeeOther) //nolint:gosec // a part of this page
		return
	}
	f, _ := m.view(ctx, key, false)
	f.Saved = true
	s.render(w, r, http.StatusOK, views.FactItem(f))
}

// saveMine stores what changed; every save ranks the jobs or plans the applications anew.
func (s *Server) saveMine(ctx context.Context, u *identity.User, old, now mine) error {
	if errs := slices.Concat(now.snap.Profile.Validate(), now.snap.Preferences.Validate()); len(errs) > 0 {
		return &profile.ValidationError{Fields: errs}
	}
	if err := s.saveProfile(ctx, u, old.snap, now.snap); err != nil {
		return err
	}
	if !slices.Equal(old.companies, now.companies) || !slices.Equal(old.words, now.words) {
		if err := s.saveBlocklist(ctx, u, map[string][]string{"company": now.companies, "keyword": now.words}); err != nil {
			return err
		}
	}
	return nil
}

// skills are the user's skills with the years that are known.
func (m mine) skills() []views.SkillRow {
	var out []views.SkillRow
	for _, k := range m.snap.Profile.Skills {
		row := views.SkillRow{Name: k}
		if n := m.snap.Profile.SkillYears[k]; n > 0 {
			row.Years = strconv.Itoa(n)
		}
		out = append(out, row)
	}
	return out
}

func (s *Server) skillsPart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	m, err := s.mine(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.Skills(m.skills(), r.URL.Query().Get("edit") != "", ""))
}

// skillsSave stores the list: years, removed ones and new ones.
func (s *Server) skillsSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	m, err := s.mine(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	skills, years := postedSkills(r)
	for _, k := range profile.Lines(r.PostFormValue("new_skills")) {
		if !hasFold(skills, k) {
			skills = append(skills, k)
		}
	}
	before := m.snap
	m.snap.Profile.Skills, m.snap.Profile.SkillYears = skills, years
	if err := s.saveProfile(ctx, u, before, m.snap); err != nil {
		if errs := invalidFields(err); len(errs) > 0 {
			s.render(w, r, http.StatusUnprocessableEntity, views.Skills(m.skills(), true, T(ctx, errs[0].Code)))
			return
		}
		s.failed(w, r, u, err)
		return
	}
	if !partial(r) {
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/me#skills", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, views.Skills(m.skills(), false, ""))
}

// postedSkills are the rows of the list of skills: the names that stay, and the years where some are given.
func postedSkills(r *http.Request) (skills []string, years map[string]int) {
	v := posted(r)
	years = map[string]int{}
	for i := range 200 {
		n := strconv.Itoa(i)
		name := v("skill-" + n)
		if name == "" {
			break
		}
		if v("out-"+n) != "" {
			continue
		}
		skills = append(skills, name)
		if y, err := strconv.Atoi(v("years-" + n)); err == nil && y > 0 && y <= 60 {
			years[name] = y
		}
	}
	return skills, years
}

func hasFold(vs []string, v string) bool {
	return slices.ContainsFunc(vs, func(x string) bool { return strings.EqualFold(x, v) })
}

// changeProfile changes the profile as it is stored now; it may be saved elsewhere at the same time.
func (s *Server) changeProfile(ctx context.Context, u *identity.User, change func(p *profile.Profile)) error {
	for range 3 {
		snap, err := s.Profile.Get(ctx, u.ID)
		if err != nil {
			return err
		}
		now := snap
		change(&now.Profile)
		if err = s.saveProfile(ctx, u, snap, now); !errors.Is(err, profile.ErrConflict) {
			return err
		}
	}
	return profile.ErrConflict
}

// addSkills adds technologies the user knows to the profile.
func (s *Server) addSkills(ctx context.Context, u *identity.User, skills []string) error {
	return s.changeProfile(ctx, u, func(p *profile.Profile) { withSkills(p, skills) })
}

func withSkills(p *profile.Profile, skills []string) {
	p.Skills = slices.Clone(p.Skills)
	for _, k := range skills {
		if !hasFold(p.Skills, k) {
			p.Skills = append(p.Skills, k)
		}
	}
}

// story is the user's text about a topic: the one in the reader's language, else the other.
func story(ctx context.Context, p profile.Profile, topic string) profile.Story {
	own := profile.Story{Topic: topic, Language: string(views.Locale(ctx))}
	for _, st := range p.Stories {
		if st.Topic == topic && (own.Text == "" || st.Language == string(views.Locale(ctx))) {
			own = st
		}
	}
	return own
}

// stories are the user's texts in the order of the topics, the ones without a text to write.
func (m mine) stories(ctx context.Context, edit string) []views.StoryRow {
	var out []views.StoryRow
	for _, topic := range profile.StoryTopics {
		out = append(out, views.StoryRow{Topic: topic, Text: story(ctx, m.snap.Profile, topic).Text, Edit: edit == "story-"+topic})
	}
	return out
}

// storyPart shows one story, or its form with ?edit=1.
func (s *Server) storyPart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	topic := r.PathValue("topic")
	if u == nil || !slices.Contains(profile.StoryTopics, topic) {
		s.notFound(w, r, u)
		return
	}
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.StoryItem(views.StoryRow{Topic: topic, Text: story(r.Context(), snap.Profile, topic).Text, Edit: r.URL.Query().Get("edit") != ""}))
}

func (s *Server) storySave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	topic := r.PathValue("topic")
	if u == nil || !slices.Contains(profile.StoryTopics, topic) {
		s.notFound(w, r, u)
		return
	}
	ctx, text := r.Context(), posted(r)("text")
	err := s.changeProfile(ctx, u, func(p *profile.Profile) {
		st := story(ctx, *p, topic) // the text that was shown keeps its language
		st.Text = text
		p.SetStory(st)
	})
	if errs := invalidFields(err); len(errs) > 0 {
		s.render(w, r, http.StatusUnprocessableEntity, views.StoryItem(views.StoryRow{Topic: topic, Text: text, Edit: true, Error: T(ctx, errs[0].Code)}))
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if !partial(r) {
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/me#stories", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, views.StoryItem(views.StoryRow{Topic: topic, Text: text}))
}

// answerSave changes a saved answer.
func (s *Server) answerSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.answerID(w, r, u)
	if !ok {
		return
	}
	list, err := s.Items.Answers(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	i := slices.IndexFunc(list, func(a profile.Answer) bool { return a.ID == id })
	if i < 0 {
		s.notFound(w, r, u)
		return
	}
	a := list[i]
	a.Answer = posted(r)("answer")
	if _, err = s.Items.SaveAnswer(r.Context(), u.ID, a); errors.Is(err, profile.ErrInvalid) {
		s.meInvalid(w, r, u, http.StatusUnprocessableEntity, "me.invalid")
		return
	}
	s.answerDone(w, r, u, err)
}

// textSave changes a text for cover letters of an earlier version; new ones are stories.
func (s *Server) textSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.answerID(w, r, u)
	if !ok {
		return
	}
	list, err := s.Items.TextBlocks(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	i := slices.IndexFunc(list, func(x profile.TextBlock) bool { return x.ID == id })
	if i < 0 {
		s.notFound(w, r, u)
		return
	}
	x := list[i]
	x.Body = posted(r)("answer")
	if _, err = s.Items.SaveTextBlock(r.Context(), u.ID, x); errors.Is(err, profile.ErrInvalid) {
		s.meInvalid(w, r, u, http.StatusUnprocessableEntity, "me.invalid")
		return
	}
	s.answerDone(w, r, u, err)
}

func (s *Server) answerDelete(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if id, ok := s.answerID(w, r, u); ok {
			s.answerDone(w, r, u, s.Items.Delete(r.Context(), u.ID, kind, id))
		}
	}
}

func (s *Server) answerID(w http.ResponseWriter, r *http.Request, u *identity.User) (uuid.UUID, bool) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.Items == nil {
		s.notFound(w, r, u)
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) answerDone(w http.ResponseWriter, r *http.Request, u *identity.User, err error) {
	switch {
	case err == nil:
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/me#answers", http.StatusSeeOther)
	case errors.Is(err, profile.ErrNotFound):
		s.notFound(w, r, u)
	default:
		s.failed(w, r, u, err)
	}
}

// Stations of the CV: kind is "work" or "education".

func experienceRow(w profile.WorkExperience) views.ExperienceRow {
	return views.ExperienceRow{ID: w.ID.String(), Company: w.Company, Title: w.Title, Location: w.Location, WorkplaceType: w.WorkplaceType,
		StartDate: w.StartDate, EndDate: w.EndDate, IsCurrent: w.IsCurrent, Bullets: w.DescriptionBullets}
}

func educationRow(e profile.EducationStation) views.EducationRow {
	return views.EducationRow{ID: e.ID.String(), Institution: e.Institution, Degree: e.Degree, FieldOfStudy: e.FieldOfStudy,
		StartDate: e.StartDate, EndDate: e.EndDate, IsCurrent: e.IsCurrent, Grade: e.Grade}
}

// stationID reads a station of a route; "new" is one that does not exist yet.
func (s *Server) stationID(w http.ResponseWriter, r *http.Request, u *identity.User) (kind string, id uuid.UUID, ok bool) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return "", uuid.Nil, false
	}
	kind = r.PathValue("kind")
	var err error
	if v := r.PathValue("id"); v != "new" {
		id, err = uuid.Parse(v)
	}
	if err != nil || s.Stations == nil || kind != "work" && kind != "education" {
		s.notFound(w, r, u)
		return "", uuid.Nil, false
	}
	return kind, id, true
}

// stationPart shows one station, or its form with ?edit=1.
func (s *Server) stationPart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	kind, id, ok := s.stationID(w, r, u)
	if !ok {
		return
	}
	ctx, edit := r.Context(), r.URL.Query().Get("edit") != ""
	if kind == "work" {
		row := views.ExperienceRow{}
		list, err := s.Stations.WorkExperiences(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		if i := slices.IndexFunc(list, func(x profile.WorkExperience) bool { return x.ID == id }); i >= 0 {
			row = experienceRow(list[i])
		}
		row.Edit = edit
		s.render(w, r, http.StatusOK, views.ExperienceItem(row))
		return
	}
	row := views.EducationRow{}
	list, err := s.Stations.Educations(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if i := slices.IndexFunc(list, func(x profile.EducationStation) bool { return x.ID == id }); i >= 0 {
		row = educationRow(list[i])
	}
	row.Edit = edit
	s.render(w, r, http.StatusOK, views.EducationItem(row))
}

// stationSave stores one station and shows it again; a new one shows the whole page, so the place to add another stays.
func (s *Server) stationSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	kind, id, ok := s.stationID(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	var err error
	var work profile.WorkExperience
	var edu profile.EducationStation
	if kind == "work" {
		work = readExperience(r, id)
		_, err = s.Stations.SaveWorkExperience(ctx, u.ID, work)
	} else {
		edu = readEducation(r, id)
		_, err = s.Stations.SaveEducation(ctx, u.ID, edu)
	}
	problem := ""
	switch {
	case err == nil:
	case errors.Is(err, profile.ErrTooManyStations):
		problem = "station.too_many"
	case len(invalidFields(err)) > 0:
		problem = "station.invalid"
	default:
		s.failed(w, r, u, err)
		return
	}
	if problem == "" && (!partial(r) || id == uuid.Nil) {
		s.flash(w, "flash.saved")
		seeOther(w, r, stationsPage(r))
		return
	}
	status := http.StatusOK
	if problem != "" {
		if status = http.StatusUnprocessableEntity; !partial(r) {
			s.meInvalid(w, r, u, status, problem)
			return
		}
		problem = T(ctx, problem)
	}
	if kind == "work" {
		row := experienceRow(work)
		if id == uuid.Nil {
			row.ID = ""
		}
		row.Edit, row.Error = problem != "", problem
		s.render(w, r, status, views.ExperienceItem(row))
		return
	}
	row := educationRow(edu)
	if id == uuid.Nil {
		row.ID = ""
	}
	row.Edit, row.Error = problem != "", problem
	s.render(w, r, status, views.EducationItem(row))
}

// seeOther leads on, also from a request of a part of the page. An address on the same page would only move to its
// anchor there and show the old content, so the page is loaded again.
func seeOther(w http.ResponseWriter, r *http.Request, to string) {
	if partial(r) {
		path, _, _ := strings.Cut(to, "#")
		if at, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && at.Path == path {
			w.Header().Set("HX-Refresh", "true")
		} else {
			w.Header().Set("HX-Redirect", to)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // G710: an address of this site, see localBack
}

// stationsPage is where the stations were changed: about me, or the look at the CV in the setup.
func stationsPage(r *http.Request) string {
	if at, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && at.Path == "/setup/found" {
		return at.Path
	}
	return "/me#cv"
}

// stationStep moves a station up or down, or deletes it.
func (s *Server) stationStep(w http.ResponseWriter, r *http.Request, u *identity.User) {
	kind, id, ok := s.stationID(w, r, u)
	if !ok {
		return
	}
	ctx, step := r.Context(), r.PathValue("step")
	var err error
	switch {
	case step == "delete" && kind == "work":
		err = s.Stations.DeleteWorkExperience(ctx, u.ID, id)
	case step == "delete":
		err = s.Stations.DeleteEducation(ctx, u.ID, id)
	case step != "up" && step != "down":
		s.notFound(w, r, u)
		return
	case kind == "work":
		err = s.Stations.MoveWorkExperience(ctx, u.ID, id, step)
	default:
		err = s.Stations.MoveEducation(ctx, u.ID, id, step)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	seeOther(w, r, stationsPage(r))
}

func readExperience(r *http.Request, id uuid.UUID) profile.WorkExperience {
	v := posted(r)
	return profile.WorkExperience{ID: id, Title: v("title"), Company: v("company"), Location: v("location"),
		WorkplaceType: v("workplace_type"), StartDate: profile.MonthDate(v("start_date")), EndDate: profile.MonthDate(v("end_date")),
		IsCurrent: v("is_current") == "on", DescriptionBullets: bulletLines(r.PostFormValue("bullets"))}
}

func readEducation(r *http.Request, id uuid.UUID) profile.EducationStation {
	v := posted(r)
	return profile.EducationStation{ID: id, Degree: v("degree"), Institution: v("institution"), FieldOfStudy: v("field_of_study"),
		StartDate: profile.MonthDate(v("start_date")), EndDate: profile.MonthDate(v("end_date")), IsCurrent: v("is_current") == "on", Grade: v("grade")}
}

// bulletLines splits a text into its lines; commas belong to the sentence.
func bulletLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ToValidUTF8(s, ""), "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "-*•·–▪ ")); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// saveProfile stores the parts of the profile that changed.
func (s *Server) saveProfile(ctx context.Context, u *identity.User, old, now profile.Snapshot) error {
	if !reflect.DeepEqual(old.Profile, now.Profile) {
		if err := s.Profile.SaveProfile(ctx, u.ID, now.Profile, old.Version); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(old.Preferences, now.Preferences) {
		return s.Profile.SavePreferences(ctx, u.ID, now.Preferences)
	}
	return nil
}

func (s *Server) blocklist(ctx context.Context, u *identity.User) ([]matching.BlocklistItem, error) {
	if s.Jobs == nil {
		return nil, nil
	}
	return s.Jobs.Blocklist(ctx, u.ID)
}

func patterns(items []matching.BlocklistItem, kind string) []string {
	var out []string
	for _, b := range items {
		if b.Kind == kind {
			out = append(out, b.Pattern)
		}
	}
	return out
}

// saveBlocklist makes the hidden companies and words the given ones.
func (s *Server) saveBlocklist(ctx context.Context, u *identity.User, want map[string][]string) error {
	have, err := s.blocklist(ctx, u)
	if err != nil {
		return err
	}
	for _, b := range have {
		if !slices.Contains(want[b.Kind], b.Pattern) {
			if err := s.Jobs.RemoveBlocklist(ctx, u.ID, b.ID); err != nil {
				return err
			}
		}
	}
	for kind, list := range want {
		for _, p := range list {
			if !slices.Contains(patterns(have, kind), p) {
				if err := s.Jobs.AddBlocklist(ctx, u.ID, kind, p); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
