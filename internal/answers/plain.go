package answers

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/places"
)

// Short questions about one fact, in the many ways forms put them.

var (
	arrangementRx = regexp.MustCompile(`\b(work(ing|place)? (model|arrangement|mode|setup|style|type)|(location|workplace|work mode) preference|arbeitsmodell|arbeitsform|remote (preference|wunsch))\b`)
	wishedRx      = regexp.MustCompile(`\b(suits?|prefer\w*|preference|best|like|ideal\w*|looking for|passt|wuensch\w*|bevorzug\w*|liebsten|wunsch)\b`)
	arrangements  = map[string]string{"remote": `\b(remote|home ?office|von zu hause|teletravail)\b`, "hybrid": `\bhybrid\w*\b`, "onsite": `\b(on ?site|office|vor ort|buero|in person|praesenz)\b`}

	reachesRx = regexp.MustCompile(`\b(meet|meets|match|matches|align\w*|fit|fits|within|in line|work for you|acceptable|okay|ok|comfortable|passt|entspricht|deckt|einverstanden)\b`)
	budgetRx  = regexp.MustCompile(`\b(salary|compensation|pay|budget|gehalt\w*|range|gehaltsband|gehaltsspanne)\b`)

	placeAskRx  = regexp.MustCompile(`^(where (are you|do you) (currently )?(located|based|live|living|reside)( currently)?|(your )?(current )?location|wo wohnst du|wo wohnen sie)$`)
	jobLevelRx  = regexp.MustCompile(`\b(current|present|aktuelle\w*) (job |career |seniority )?(level|seniority|karrierestufe|senioritaet)$`)
	leaderOptRx = regexp.MustCompile(`\b(manager|director|vice president|vp|head|chief|c level)\b`)
)

func plain(p *person, r *reading) (*Answer, bool) {
	if len(r.opts) == 2 {
		if a, ok := p.employeeOrNot(r); ok {
			return a, true
		}
	}
	if m := employeeRx.FindStringSubmatch(r.raw); m != nil && r.simplePolar() && r.q.Choice() {
		return p.employeeOf(r, m[1]+m[2])
	}
	if anyWorkRx.MatchString(r.ask) && len(p.work) > 0 {
		v, ok := r.yesNo(true, true)
		return derived(v, ok, "work:"+p.work[0].Name)
	}
	switch {
	case notCitizenRx.MatchString(r.label) && r.free():
		if own := p.nationalityOf(); own != nil && places.InEU(own.code) {
			return r.notApplicable("fact:personal.nationality")
		}
		return nil, true
	case arrangementRx.MatchString(r.ask) && r.q.Choice() && !r.polar():
		return p.arrangement(r)
	case r.simplePolar() && r.q.Choice() && reachesRx.MatchString(r.ask) && budgetRx.MatchString(r.label) && len(amountsIn(r.q.Label)) >= 2:
		return p.budget(r)
	case placeAskRx.MatchString(r.ask) && len(r.opts) > 1:
		return p.elsewhere(r)
	case jobLevelRx.MatchString(r.ask) && r.q.Choice():
		return p.ownLevel(r)
	}
	return nil, false
}

var (
	// employeeRx names an employer with capitals: "Are you a Beispiel Group employee?", "an employee of a Muster agency".
	employeeRx = regexp.MustCompile(`^(?i:are you) (?i:currently |already )?(?:(?i:an? |current |or |former ){0,4}((?:[A-Z][\w&.-]*\s){1,4})(?i:employee)|(?i:an? |current ){0,2}(?i:employee) (?i:of|at) (?i:an? |the )?((?:[A-Z][\w&.-]*\s?){1,4})(?i:agency|company|group|entity)?)\s*\?\s*$`)
	// anyWorkRx asks for experience as such, in nothing in particular.
	anyWorkRx = regexp.MustCompile(`^(do you have|hast du|haben sie) (any |some |already |bereits |schon )?(work(ing)? experience|professional experience|berufserfahrung)( including internships| (inkl\w*|einschliesslich) praktika)?$`)
	// notCitizenRx asks only people without the citizenship.
	notCitizenRx = regexp.MustCompile(`\bif (you are )?not (an? )?eu ?(citizen\w*|national\w*)\b|\bfalls (sie |du )?(kein\w*|nicht) eu ?(buerger\w*|staatsangehoerig\w*)\b`)
)

// employeeOf answers whether the user works for a named employer: the positions tell all of them.
func (p *person) employeeOf(r *reading, name string) (*Answer, bool) {
	name = words(name)
	if len(p.work) == 0 || name == "" || len(areasIn(name)) > 0 || aKindRx.MatchString(name) {
		return nil, false
	}
	if slices.ContainsFunc(p.work, func(s stint) bool { return namesCompany(name, s.Name) || namesCompany(words(s.Name), name) }) {
		return nil, true
	}
	v, ok := r.yesNo(false, true)
	return derived(v, ok, "work")
}

// arrangement picks remote, hybrid or on site as the user prefers it.
func (p *person) arrangement(r *reading) (*Answer, bool) {
	if !wishedRx.MatchString(r.ask) {
		return nil, false
	}
	want := p.fact("work.workplace_preferred")
	rx, ok := arrangements[want]
	if !ok {
		return nil, true
	}
	v, ok := r.only(func(_ int, o string) bool {
		if !has(o, rx) {
			return false
		}
		for k, other := range arrangements { // "Remote or hybrid" is both
			if k != want && has(o, other) {
				return false
			}
		}
		return true
	})
	return derived(v, ok, "fact:work.workplace_preferred")
}

// budget compares the pay a question names with the user's wish: yes when its top reaches it.
func (p *person) budget(r *reading) (*Answer, bool) {
	lo, _, ok := amounts(p.fact("work.salary_expectation"))
	ns := slices.DeleteFunc(amountsIn(r.q.Label), func(n float64) bool { return n < 10_000 })
	cur, named := currencyOf(r.q.Label)
	if !ok || len(ns) != 2 || !named || cur == nil || monthlyRx.MatchString(r.label) || hourlyRx.MatchString(r.label) {
		return nil, false
	}
	v, ok := r.yesNo(slices.Max(ns)/cur.rate >= lo, false)
	return derived(v, ok, "fact:work.salary_expectation")
}

// elsewhere picks "Other" from a short list of places when the user lives at none of them.
func (p *person) elsewhere(r *reading) (*Answer, bool) {
	if p.home == nil || len(r.opts) > 8 {
		return nil, false
	}
	other := -1
	for i, o := range r.q.Options {
		switch {
		case has(r.opts[i], `^(other|another (location|country)|somewhere else|elsewhere|andere\w*|anderswo|none of (these|the above))$`):
			if other >= 0 {
				return nil, false
			}
			other = i
		default:
			spots, areas := spotsIn(o, false), areasIn(o)
			if len(spots) == 0 && len(areas) == 0 || p.atHome(spots, areas, true) != no {
				return nil, false
			}
		}
	}
	if other < 0 {
		return nil, false
	}
	return derived(r.q.Options[other], true, "fact:personal.city", "fact:personal.country")
}

// ownLevel reads the level off the current title: "Senior Software Engineer" is senior and no manager.
func (p *person) ownLevel(r *reading) (*Answer, bool) {
	title := words(p.fact("work.current_title"))
	level := match(`\b(senior|junior|staff|principal|intern)\b`).FindString(title)
	if level == "" || leaderOptRx.MatchString(title) || has(title, `\blead\b`) {
		return nil, true
	}
	v, ok := r.only(func(_ int, o string) bool { return has(o, `\b`+level+`\b`) && !leaderOptRx.MatchString(o) })
	return derived(v, ok, "fact:work.current_title")
}

// employeeOrNot answers "I am an employee at X" or "I am not".
func (p *person) employeeOrNot(r *reading) (*Answer, bool) {
	is, not := -1, -1
	for i, o := range r.opts {
		switch {
		case !has(o, `\b(employee|employed|mitarbeiter\w*)\b`):
			return nil, false
		case has(o, `^(i am|i m|ich bin) (not|kein\w*|nicht)\b`):
			not = i
		case has(o, `^(i am|i m|ich bin)\b`):
			is = i
		}
	}
	if is < 0 || not < 0 || len(p.work) == 0 || companyKey(p.k.Job.Company) == "" || !namesCompany(r.opts[is], p.k.Job.Company) {
		return nil, false
	}
	if slices.ContainsFunc(p.work, func(s stint) bool { return companyKey(s.Name) == companyKey(p.k.Job.Company) }) {
		return nil, true // whether they still are is theirs to say
	}
	return derived(r.q.Options[not], true, "work")
}

// trimmed cuts brackets and marks at the end until none is left: "What citizenship(s) do you hold? (most recent first)".
func trimmed(label string) string {
	for {
		s := strings.TrimSpace(tailRx.ReplaceAllString(label, ""))
		if s == label || s == "" {
			return label
		}
		label = s
	}
}

var tailRx = regexp.MustCompile(`(\s+\([^)]*\))?\s*[?:.*]*\s*$`)
