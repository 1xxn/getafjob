package web

import (
	"cmp"
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// What the list shows. The names are the ones in its address.
const (
	showFits  = ""
	showMaybe = "maybe"
	showAll   = "all"
	showLeft  = "left"
)

// defaultKm is how far around a city the filter looks when nobody says.
const defaultKm = 25

// ages are the freshness filter in the address and its days.
var ages = []struct {
	name string
	days int
}{{"24h", 1}, {"3d", 3}, {"7d", 7}, {"14d", 14}, {"30d", 30}}

// listQuery is the state of the job list, all of it in the address: what it shows, the filters, the order, the page.
type listQuery struct {
	Show string
	F    matching.Filter
}

// parseListQuery reads an address of the list, also one of earlier versions (decision, remote=1, new=1, mode=form).
func parseListQuery(v url.Values) listQuery {
	q := listQuery{Show: v.Get("show")}
	if q.Show == "" {
		q.Show = map[string]string{"maybe": showMaybe, "skip": showAll, "all": showAll, "saved": showAll, "blocked": showLeft}[v.Get("decision")]
	}
	switch q.Show {
	case showMaybe:
		q.F.Decisions = []matching.Decision{matching.Maybe}
	case showAll:
	case showLeft:
		q.F.LeftOut = true
	default:
		q.Show, q.F.Decisions = showFits, []matching.Decision{matching.Match}
	}
	f := &q.F
	f.Query, f.Sort, f.Source, f.Company, f.Location = v.Get("q"), v.Get("sort"), v.Get("source"), v.Get("company"), v.Get("location")
	f.Workplaces, f.Levels, f.Techs, f.How = v["workplace"], v["level"], v["tech"], v["how"]
	f.WithSalary, f.SavedOnly = v.Get("salary") != "", v.Get("decision") == "saved"
	number := func(name string, most int) int {
		n, err := strconv.Atoi(strings.NewReplacer(".", "", ",", "", " ", "", "\u00a0", "").Replace(v.Get(name)))
		if err != nil {
			return 0
		}
		return min(max(n, 0), most)
	}
	f.MinSalary, f.Page, f.Size, f.Km = number("min_salary", 10_000_000), number("page", math.MaxInt32), number("n", 1000), number("km", 500)
	if f.Location != "" && !v.Has("km") {
		f.Km = defaultKm
	}
	for _, a := range ages {
		if v.Get("freshness") == a.name {
			f.FreshnessDays = a.days
		}
	}
	if v.Get("new") != "" {
		f.FreshnessDays = newDays
	}
	if v.Get("remote") != "" {
		f.Workplaces = append(slices.Clone(f.Workplaces), "remote")
	}
	if v.Get("mode") == "form" {
		f.How = append(slices.Clone(f.How), matching.HowAuto, matching.HowBrowser)
	}
	if v.Get("fit") == "strong" {
		f.MinScore = strongFit
	}
	q.F = f.Clean()
	return q
}

// values writes the state back; what is as usual is left out, so addresses stay short and can be passed on.
func (q listQuery) values() url.Values {
	v, f := url.Values{}, q.F
	set := func(name, value string, on bool) {
		if on {
			v.Set(name, value)
		}
	}
	set("show", q.Show, q.Show != showFits)
	set("decision", "saved", f.SavedOnly)
	for name, value := range map[string]string{"q": f.Query, "source": f.Source, "company": f.Company, "location": f.Location} {
		set(name, value, value != "")
	}
	set("km", strconv.Itoa(f.Km), f.Location != "" && f.Km != defaultKm)
	set("salary", "1", f.WithSalary)
	set("min_salary", strconv.Itoa(f.MinSalary), f.MinSalary > 0)
	for _, a := range ages {
		set("freshness", a.name, a.days == f.FreshnessDays)
	}
	set("fit", "strong", f.MinScore > 0)
	for name, list := range map[string][]string{"workplace": f.Workplaces, "level": f.Levels, "tech": f.Techs, "how": f.How} {
		if len(list) > 0 {
			v[name] = list
		}
	}
	set("sort", f.Sort, f.Sort != "match")
	set("n", strconv.Itoa(f.Size), f.Size != matching.PageSize)
	set("page", strconv.Itoa(f.Page), f.Page > 1)
	return v
}

func (q listQuery) url() string {
	if v := q.values(); len(v) > 0 {
		return "/jobs?" + v.Encode()
	}
	return "/jobs"
}

// with is the address after a change; a change starts on the first page unless it is about the page.
func (q listQuery) with(change func(*listQuery)) string {
	q.F.Page = 1
	change(&q)
	return q.url()
}

// plain is the list without filters, as the user looks at it.
func (q listQuery) plain() listQuery {
	return listQuery{Show: q.Show, F: matching.Filter{Decisions: q.F.Decisions, LeftOut: q.F.LeftOut, Sort: q.F.Sort, Size: q.F.Size, Page: 1}.Clean()}
}

func (q listQuery) filtered() bool { return q.with(func(*listQuery) {}) != q.plain().url() }

// SearchFilter turns the address of a saved search into the list filter: its alerts count new jobs with it. Searches of
// earlier versions that do not say what they look at mean the jobs that fit or might.
func SearchFilter(query string) matching.Filter {
	v, err := url.ParseQuery(query)
	if err != nil {
		v = url.Values{}
	}
	q := parseListQuery(v)
	if !v.Has("show") && v.Get("decision") == "" {
		q.F.Decisions = []matching.Decision{matching.Match, matching.Maybe}
	}
	q.F.Page = 1
	return q.F
}

// without is one part of the filter, in words, and the list when it is taken away.
type without struct {
	text   string
	change func(*matching.Filter)
	quick  bool // the row of quick filters shows it already
}

// sizeCookie keeps how many jobs a page has.
const sizeCookie = "jobs_n"

// pageSize takes the size of a page from the address and keeps it, or takes the one that was kept.
func pageSize(w http.ResponseWriter, r *http.Request, q *listQuery) {
	if r.URL.Query().Has("n") {
		http.SetCookie(w, &http.Cookie{Name: sizeCookie, Value: strconv.Itoa(q.F.Size), Path: "/jobs", MaxAge: 180 * 24 * 3600, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		return
	}
	if c, err := r.Cookie(sizeCookie); err == nil {
		q.F.Size, _ = strconv.Atoi(c.Value)
		q.F = q.F.Clean()
	}
}

// active are the filters that are set, one for each thing that can be taken off on its own.
func active(ctx context.Context, f matching.Filter) (out []without) {
	add := func(text string, change func(*matching.Filter)) {
		out = append(out, without{text: text, change: change})
	}
	drop := func(list []string, name string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == name })
	}
	if f.Query != "" {
		add(T(ctx, "jobs.on.query", "q", f.Query), func(f *matching.Filter) { f.Query = "" })
	}
	if f.MinScore > 0 {
		out = append(out, without{T(ctx, "jobs.filter.strong"), func(f *matching.Filter) { f.MinScore = 0 }, true})
	}
	if f.Location != "" {
		text := f.Location
		if f.Km > 0 {
			text = T(ctx, "jobs.on.place", "place", f.Location, "km", f.Km)
		}
		add(text, func(f *matching.Filter) { f.Location, f.Km = "", 0 })
	}
	for _, w := range f.Workplaces {
		out = append(out, without{T(ctx, "jobs.place."+w), func(f *matching.Filter) { f.Workplaces = drop(f.Workplaces, w) }, w == "remote"})
	}
	if f.MinSalary > 0 {
		add(T(ctx, "jobs.on.salary", "n", views.Amount(ctx, strconv.Itoa(f.MinSalary))), func(f *matching.Filter) { f.MinSalary = 0 })
	}
	if f.WithSalary {
		add(T(ctx, "jobs.filter.with_salary"), func(f *matching.Filter) { f.WithSalary = false })
	}
	if f.FreshnessDays > 0 {
		out = append(out, without{T(ctx, "jobs.age."+strconv.Itoa(f.FreshnessDays)), func(f *matching.Filter) { f.FreshnessDays = 0 }, f.FreshnessDays == newDays})
	}
	for _, l := range f.Levels {
		add(T(ctx, "match.level."+l), func(f *matching.Filter) { f.Levels = drop(f.Levels, l) })
	}
	for _, t := range f.Techs {
		add(t, func(f *matching.Filter) { f.Techs = drop(f.Techs, t) })
	}
	if f.Company != "" {
		add(f.Company, func(f *matching.Filter) { f.Company = "" })
	}
	for _, h := range f.How {
		add(T(ctx, "jobs.how."+h), func(f *matching.Filter) { f.How = drop(f.How, h) })
	}
	if f.Source != "" {
		add(application.SystemName(f.Source), func(f *matching.Filter) { f.Source = "" })
	}
	if f.SavedOnly {
		add(T(ctx, "jobs.on.saved"), func(f *matching.Filter) { f.SavedOnly = false })
	}
	return out
}

// browserSystems are the application systems that look at where an application comes from: it goes out from the user's
// browser.
func (s *Server) browserSystems(ctx context.Context) (out []matching.Origin) {
	if !s.hasDevices(ctx) {
		return nil
	}
	for _, key := range s.Devices.Systems(ctx) {
		for _, sys := range application.Systems {
			if sys.Key == key {
				out = append(out, matching.Origin{Key: key, Hosts: sys.Hosts})
			}
		}
	}
	return out
}

// jobFilters fill the row of quick filters, the ones that are set, and the panel.
func (s *Server) jobFilters(ctx context.Context, q listQuery, d *views.JobsData) {
	on := active(ctx, q.F)
	for _, o := range on {
		if o.quick {
			continue
		}
		d.Active = append(d.Active, views.JobFilter{Label: o.text, URL: q.with(func(c *listQuery) { o.change(&c.F) })})
	}
	remote := slices.Contains(q.F.Workplaces, "remote")
	d.Quick = []views.JobFilter{
		{Label: T(ctx, "jobs.filter.strong"), On: q.F.MinScore > 0, URL: q.with(func(c *listQuery) { c.F.MinScore = strongFit - c.F.MinScore })},
		{Label: T(ctx, "jobs.filter.remote"), On: remote, URL: q.with(func(c *listQuery) {
			if remote {
				c.F.Workplaces = slices.DeleteFunc(slices.Clone(c.F.Workplaces), func(w string) bool { return w == "remote" })
			} else {
				c.F.Workplaces = append(slices.Clone(c.F.Workplaces), "remote")
			}
		})},
		{Label: T(ctx, "jobs.filter.new"), On: q.F.FreshnessDays == newDays, URL: q.with(func(c *listQuery) {
			if c.F.FreshnessDays == newDays {
				c.F.FreshnessDays = 0
			} else {
				c.F.FreshnessDays = newDays
			}
		})}}
	for _, o := range on {
		if q.F.Query == "" || o.text != T(ctx, "jobs.on.query", "q", q.F.Query) {
			d.Set++
		}
	}
	d.Clear = q.plain().url()
	keep := q.values()
	for _, name := range []string{"q", "sort", "page"} {
		keep.Del(name)
	}
	d.Keep = fieldsOf(keep)
}

// fieldsOf are hidden fields for values, in a fixed order.
func fieldsOf(v url.Values) (out []ui.Option) {
	names := make([]string, 0, len(v))
	for name := range v {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		for _, x := range v[name] {
			out = append(out, ui.Option{Value: name, Label: x})
		}
	}
	return out
}

// jobViews are the switches for what the list shows, with the jobs behind each of them under the same filters.
func jobViews(ctx context.Context, q listQuery, l matching.List) []views.JobFilter {
	view := func(show string, n int) views.JobFilter {
		return views.JobFilter{Label: T(ctx, "jobs.view."+cmp.Or(show, "fits")), Count: views.Amount(ctx, strconv.Itoa(n)), On: q.Show == show, URL: q.with(func(c *listQuery) {
			to := parseListQuery(url.Values{"show": {show}})
			c.Show, c.F.Decisions, c.F.LeftOut = show, to.F.Decisions, to.F.LeftOut
		})}
	}
	out := []views.JobFilter{view(showFits, l.Counts[matching.Match]), view(showMaybe, l.Counts[matching.Maybe]), view(showAll, l.All())}
	if l.LeftOut > 0 || q.Show == showLeft {
		out = append(out, view(showLeft, l.LeftOut))
	}
	return out
}

// jobPages is the way through the list: where the reader is, the other pages, and how many jobs a page has.
func jobPages(ctx context.Context, q listQuery, total int, d *views.JobsData) {
	size := q.F.Size
	if total <= matching.PageSize {
		return // all of it is there to see
	}
	amount := func(n int) string { return views.Amount(ctx, strconv.Itoa(n)) }
	from := (q.F.Page-1)*size + 1
	d.Range = T(ctx, "jobs.range", "from", amount(from), "to", amount(min(from+size-1, total)), "total", amount(total))
	d.Pager = ui.PagerProps{Label: T(ctx, "jobs.pages"), Prev: T(ctx, "jobs.prev"), Next: T(ctx, "jobs.next"), Go: T(ctx, "jobs.show"), Page: q.F.Page, Pages: (total + size - 1) / size,
		Href: func(page int) string { return q.with(func(c *listQuery) { c.F.Page = page }) },
		PageOf: func(page int) string {
			return T(ctx, "word.page_of", "page", amount(page), "pages", amount((total+size-1)/size))
		}}
	for _, n := range matching.PageSizes {
		to := q.with(func(c *listQuery) { c.F.Size = n })
		if n == matching.PageSize { // said all the same: another size may be kept
			sep := "?"
			if strings.Contains(to, "?") {
				sep = "&"
			}
			to += sep + "n=" + strconv.Itoa(n)
		}
		d.Sizes = append(d.Sizes, views.JobFilter{Label: strconv.Itoa(n), URL: to, On: n == size})
	}
}

// noJobs says why a list is empty and what brings jobs: the one filter that hides the most.
func (s *Server) noJobs(ctx context.Context, u *identity.User, q listQuery) (views.JobsEmpty, error) {
	on := active(ctx, q.F)
	if len(on) == 0 {
		if q.Show == showFits {
			return views.JobsEmpty{Title: T(ctx, "jobs.none"), Text: T(ctx, "jobs.none_text"), Label: T(ctx, "agent.search_change"), URL: "/me"}, nil
		}
		return views.JobsEmpty{Title: T(ctx, "jobs.none_here"), Label: T(ctx, "jobs.show_all"), URL: "/jobs"}, nil
	}
	best, most := on[0], 0
	for _, o := range on[:min(len(on), 8)] {
		f := q.F
		o.change(&f)
		l, err := s.Jobs.List(ctx, u.ID, f)
		if err != nil {
			return views.JobsEmpty{}, err
		}
		if l.Total > most {
			best, most = o, l.Total
		}
	}
	e := views.JobsEmpty{Title: T(ctx, "jobs.none_with"), Text: T(ctx, "jobs.not_found_text"), Clear: q.plain().url()}
	if most > 0 {
		e.Text = T(ctx, "jobs.not_found_without", "filter", best.text, "n", views.Amount(ctx, strconv.Itoa(most)), "count", most)
		e.Label, e.URL = T(ctx, "jobs.take_off", "filter", best.text), q.with(func(c *listQuery) { best.change(&c.F) })
	}
	return e, nil
}

// jobPanel is the content of the panel with all filters; n are the counts of their values, nil before they are known.
func jobPanel(ctx context.Context, q listQuery, n matching.Facets, browser bool) views.JobPanel {
	f := q.F
	p := views.JobPanel{Location: f.Location, Company: f.Company, WithSalary: f.WithSalary, Counted: n != nil, Self: q.url()}
	if f.MinSalary > 0 {
		p.MinSalary = strconv.Itoa(f.MinSalary)
	}
	// Values nobody has are left out, unless they are set.
	options := func(facet matching.Facet, key string, values, set []string) (out []ui.Option) {
		for _, v := range values {
			count, on := n.N(facet, v), slices.Contains(set, v)
			if n != nil && count == 0 && !on {
				continue
			}
			o := ui.Option{Value: v, Label: v, Selected: on}
			if key != "" {
				o.Label = T(ctx, key+v)
			}
			if n != nil {
				o.Count = views.Amount(ctx, strconv.Itoa(count))
			}
			out = append(out, o)
		}
		return out
	}
	p.Workplaces = options(matching.FacetWorkplace, "jobs.place.", matching.Workplaces, f.Workplaces)
	p.Levels = options(matching.FacetLevel, "match.level.", matching.Levels(), f.Levels)
	how := []string{matching.HowAuto, matching.HowHand}
	if browser {
		how = []string{matching.HowAuto, matching.HowBrowser, matching.HowHand}
	}
	p.How = options(matching.FacetHow, "jobs.how.", how, f.How)
	techs := slices.Clone(f.Techs)
	for _, c := range n[matching.FacetTech] {
		if !slices.Contains(techs, c.Value) {
			techs = append(techs, c.Value)
		}
	}
	p.Techs = options(matching.FacetTech, "", techs, f.Techs)
	for _, km := range []int{0, 10, 25, 50, 100} {
		label := T(ctx, "jobs.km", "km", km)
		if km == 0 {
			label = T(ctx, "jobs.km_only")
		}
		p.Km = append(p.Km, ui.Option{Value: strconv.Itoa(km), Label: label, Selected: km == f.Km || f.Location == "" && km == defaultKm})
	}
	p.Ages = []ui.Option{{Value: "", Label: T(ctx, "jobs.age.any"), Selected: f.FreshnessDays == 0}}
	for _, a := range ages {
		o := ui.Option{Value: a.name, Label: T(ctx, "jobs.age."+strconv.Itoa(a.days)), Selected: a.days == f.FreshnessDays}
		if n != nil {
			o.Label += " (" + views.Amount(ctx, strconv.Itoa(n.N(matching.FacetAge, strconv.Itoa(a.days)))) + ")"
		}
		p.Ages = append(p.Ages, o)
	}
	if n != nil {
		p.WithSalaryCount = views.Amount(ctx, strconv.Itoa(n.N(matching.FacetSalary, "1")))
	}
	for _, c := range n[matching.FacetCompany] {
		p.Companies = append(p.Companies, c.Value)
	}
	// What the panel does not show goes along.
	keep := q.values()
	for _, name := range []string{"location", "km", "workplace", "min_salary", "salary", "freshness", "level", "tech", "company", "how", "page"} {
		keep.Del(name)
	}
	p.Keep = fieldsOf(keep)
	return p
}

// jobPanelPage is the panel with the counts of its values; it is asked for when somebody opens the panel.
func (s *Server) jobPanelPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	ctx, q := r.Context(), parseListQuery(r.URL.Query())
	q.F.Browser = s.browserSystems(ctx)
	n, err := s.Jobs.Facets(ctx, u.ID, q.F)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.JobPanelFields(jobPanel(ctx, q, n, len(q.F.Browser) > 0)))
}

// jobCount says what the filters in the panel would bring, on its button.
func (s *Server) jobCount(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	ctx, q := r.Context(), parseListQuery(r.URL.Query())
	q.F.Browser = s.browserSystems(ctx)
	l, err := s.Jobs.List(ctx, u.ID, q.F)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.JobCount(showJobs(ctx, l.Total)))
}

func showJobs(ctx context.Context, n int) string {
	if n == 0 {
		return T(ctx, "jobs.show_none")
	}
	return T(ctx, "jobs.show_n", "n", views.Amount(ctx, strconv.Itoa(n)), "count", n)
}

// saveSearch keeps the filters of the list; the user hears of new jobs once a day at most.
func (s *Server) saveSearch(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	back, err := url.Parse(r.PostFormValue("back"))
	if err != nil || s.Searches == nil {
		s.notFound(w, r, u)
		return
	}
	ctx, q := r.Context(), parseListQuery(back.Query())
	if !q.filtered() {
		http.Redirect(w, r, "/jobs", http.StatusSeeOther)
		return
	}
	var words []string
	for _, a := range active(ctx, q.F) {
		words = append(words, a.text)
	}
	name := []rune(strings.Join(words, ", "))
	v := q.values()
	for _, k := range []string{"page", "n"} {
		v.Del(k)
	}
	if q.Show == showFits {
		v.Set("show", "fits") // said, unlike in searches of earlier versions
	}
	if _, err := s.Searches.Save(ctx, u.ID, string(name[:min(len(name), 100)]), v.Encode(), true); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, "flash.jobs.search_saved")
	seeOther(w, r, q.url())
}

// whyNot says in a few words what speaks against a job: what decides on its own, else the two heaviest things.
func whyNot(ctx context.Context, it matching.Item) string {
	switch {
	case it.Skipped:
		return T(ctx, "jobs.why.left")
	case it.Blocked:
		return T(ctx, "jobs.why.blocked")
	}
	var soft []string
	for _, r := range it.Reasons {
		if text := whyWord(ctx, r); r.Hard && text != "" {
			return text
		}
	}
	for _, code := range against {
		for _, r := range it.Reasons {
			if r.Code == code || strings.HasSuffix(code, ".") && strings.HasPrefix(r.Code, code) {
				if text := whyWord(ctx, r); text != "" {
					soft = append(soft, text)
				}
			}
		}
	}
	if len(soft) == 0 {
		return T(ctx, "jobs.why.some")
	}
	return strings.Join(soft[:min(len(soft), 2)], ", ")
}

// against are the reasons that speak against a job without deciding, the heaviest first; one that ends in a dot stands
// for all that begin with it.
var against = []string{"doubt.", "skills.main", "title.leads", "level.too_senior", "level.too_junior", "skills.none", "title.none", "level.stretch", "level.below", "skills.fit",
	"similarity.low", "recency.old"}

// whyWord is a reason against a job in a few words; "" when there is nothing short to say.
func whyWord(ctx context.Context, r matching.Reason) string {
	p := func(name string) string { return r.Params[name] }
	part, kind, _ := strings.Cut(r.Code, ".")
	switch {
	case part == "kind":
		return T(ctx, "jobs.why.kind", "kind", T(ctx, "kind."+kind))
	case r.Code == "doubt.old":
		return T(ctx, "jobs.why.doubt_old", "months", p("months"))
	case part == "doubt":
		return T(ctx, "jobs.why.doubt")
	}
	switch r.Code {
	case "title.excluded":
		return T(ctx, "jobs.why.title_excluded", "term", p("term"))
	case "language.only":
		return T(ctx, "jobs.why.language_only", "lang", T(ctx, "match.lang."+p("lang")))
	case "language.missing":
		return T(ctx, "jobs.why.language_missing", "lang", T(ctx, "match.lang."+p("lang")))
	case "location.none":
		return T(ctx, "jobs.why.location_none")
	case "location.permit":
		return T(ctx, "jobs.why.location_permit")
	case "salary.below":
		return T(ctx, "jobs.why.salary_below", "top", views.Amount(ctx, p("top")))
	case "skills.main":
		return T(ctx, "jobs.why.skills_main", "tech", p("tech"))
	case "skills.none":
		return T(ctx, "jobs.why.skills_none")
	case "skills.fit":
		if missing := strings.Split(p("missing"), ", "); missing[0] != "" {
			return T(ctx, "jobs.why.skills_missing", "missing", strings.Join(missing[:min(len(missing), 3)], ", "))
		}
	case "title.leads":
		return T(ctx, "jobs.why.title_leads")
	case "title.none":
		return T(ctx, "jobs.why.title_none")
	case "level.too_senior", "level.too_junior", "level.stretch", "level.below":
		return T(ctx, "jobs.why.level", "level", T(ctx, "match.level."+p("job")))
	case "similarity.low":
		return T(ctx, "jobs.why.similarity")
	case "recency.old":
		return T(ctx, "jobs.why.old")
	}
	return ""
}
