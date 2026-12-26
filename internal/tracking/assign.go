package tracking

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"

	"github.com/1xxn/getafjob/internal/platform/mail"
)

// certain is how much must speak for an application, and lead how much more than for the next one, before a mail
// belongs to it without a question.
const (
	enough = 40
	lead   = 15
	likely = 20 // from here on an application is a candidate

	fullTitle = 25 // points when the mail has the whole title
)

// Judge reads a mail and finds the application it is about; see Read and Assign.
func Judge(m Mail, apps []Application, now time.Time, loc *time.Location) (r Reading, list []uuid.UUID, certain bool) {
	r = Read(m, now, loc)
	list, certain = Assign(m, r.Kind, apps, now)
	if len(list) == 0 && (r.Kind == CategoryQuestion || r.Kind == CategoryInvitation) && !jobTalk.MatchString(strings.Join(sentences(m.Subject+"\n"+m.Text), "\n")) {
		// "Not at home?" asks a parcel service
		r.Kind, r.Sure, r.Deadline, r.Slots = CategoryOther, false, nil, nil
	}
	return r, list, certain
}

// Assign finds the application a mail is about by its sender, the company, the job title and the time. sure is false
// when the user has to say it; list holds the likely ones, best first.
func Assign(m Mail, kind Category, apps []Application, now time.Time) (list []uuid.UUID, sure bool) {
	if m.Bulk && kind == CategoryOther {
		return nil, false
	}
	if kind == CategoryCode {
		// Only a form that is being filled out right now waits for a code.
		t := newTraces(m)
		running := slices.DeleteFunc(slices.Clone(apps), func(a Application) bool {
			// In the user's own mailbox a code can be from their bank: the mail has to name the company or its system.
			foreign := m.UID != 0 && t.company(a) == 0 && (!t.system || family(t.reg) != family(registrable(hostOf(a.URL))))
			return !a.inRun() || foreign || now.Sub(a.UpdatedAt) > codeWindow
		})
		if len(running) == 1 {
			return []uuid.UUID{running[0].ID}, true
		}
		if len(running) > 1 {
			apps = running
		}
	}
	type scored struct {
		app     Application
		company int
		points  int
	}
	t := newTraces(m)
	var all []scored
	for _, a := range apps {
		s := scored{app: a, company: t.company(a)}
		title := t.title(a.Title)
		if s.company == 0 && title < fullTitle {
			continue
		}
		s.points = s.company + title
		if s.company == 0 && t.system && family(t.reg) == family(registrable(hostOf(a.URL))) {
			s.points += 20 // the exact title from the applicant system the job is in
		}
		all = append(all, s)
	}
	if kind == CategoryOther && m.UID == 0 && t.bulk {
		return nil, false
	}
	slices.SortStableFunc(all, func(a, b scored) int { return cmp.Compare(b.points, a.points) })
	for _, s := range all {
		if s.points >= likely && len(list) < 5 {
			list = append(list, s.app.ID)
		}
	}
	if len(all) == 0 || all[0].points < enough {
		return list, false
	}
	if len(all) == 1 || all[0].points-all[1].points >= lead {
		return list, true
	}
	// Two applications to one company and no title in the mail: the time or the state may decide.
	rivals := slices.DeleteFunc(all, func(s scored) bool { return all[0].points-s.points >= lead })
	fits := slices.DeleteFunc(slices.Clone(rivals), func(s scored) bool {
		switch kind {
		case CategoryReceived: // a confirmation comes minutes after sending, and only once
			return s.app.State != "submitted" && s.app.State != "submit_unknown" || now.Sub(s.app.UpdatedAt) > time.Hour
		case CategoryRejection, CategoryInvitation, CategoryQuestion, CategoryOffer:
			return s.app.State == StateRejected || s.app.State == "withdrawn"
		default:
			return false
		}
	})
	if len(fits) == 1 {
		id := fits[0].app.ID
		list = append([]uuid.UUID{id}, slices.DeleteFunc(list, func(x uuid.UUID) bool { return x == id })...)
		return list, true
	}
	return list, false
}

// traces are the places of a mail that name a company or a job.
type traces struct {
	from    string // name of the sender, normalized
	subject string
	body    string
	domain  string   // registrable domain of the sender, empty for shared ones
	keys    []string // compact names in the sender's address: its domain, a tenant of an applicant system
	bulk    bool
	reg     string // registrable domain of the sender
	system  bool   // the sender writes for many employers, so the company is in the text
}

func newTraces(m Mail) traces {
	t := traces{from: norm(m.FromName), subject: norm(m.Subject), body: norm(mail.OwnWords(m.Text))}
	local, host, _ := strings.Cut(m.From, "@")
	reg := registrable(host)
	t.reg = reg
	if t.system = shared(reg); t.system {
		t.keys = append(t.keys, compact(local))
		for _, l := range strings.Split(strings.TrimSuffix(host, reg), ".") {
			t.keys = append(t.keys, compact(l))
		}
	} else if reg != "" {
		t.domain = reg
		name, _, _ := strings.Cut(reg, ".")
		t.keys = append(t.keys, compact(name))
	}
	t.keys = slices.DeleteFunc(t.keys, func(k string) bool { return len(k) < 3 || general[k] })
	t.bulk = bulk.MatchString(strings.Join(sentences(m.Subject+"\n"+m.Text), "\n"))
	return t
}

// company says how clearly the mail names the company of a.
func (t traces) company(a Application) int {
	words := companyWords(a.Company)
	if len(words) == 0 {
		return 0
	}
	name, joined := strings.Join(words, " "), strings.Join(words, "")
	points := 0
	add := func(ok bool, p int) {
		if ok {
			points = max(points, p)
		}
	}
	host := hostOf(a.URL)
	if reg := registrable(host); t.domain != "" && reg == t.domain && !shared(reg) {
		add(true, 50)
	}
	tenants := tenantsOf(a.URL)
	for _, k := range t.keys {
		add(k == joined || slices.Contains(tenants, k), 48)
		add(len(k) >= 5 && len(joined) >= 5 && (strings.HasPrefix(joined, k) || strings.HasPrefix(k, joined)), 44)
	}
	long := len(name) >= 5 // a short name such as "Mono" is a word of its own in a text
	add(hasPhrase(t.from, name), 45)
	add(hasPhrase(t.subject, name), map[bool]int{true: 40, false: 30}[long])
	add(hasPhrase(t.body, name), map[bool]int{true: 30, false: 15}[long])
	add(t.system && long && hasPhrase(t.body, name), 42)
	if first := words[0]; len(words) > 1 && len(first) >= 5 && !general[first] {
		add(hasPhrase(t.from, first), 42)
		add(hasPhrase(t.subject, first), 28)
		add(hasPhrase(t.body, first), 18)
	}
	return points
}

// title says how clearly the mail names the job.
func (t traces) title(title string) int {
	words := strings.Fields(norm(genderRx.ReplaceAllString(title, " ")))
	if len(words) == 0 {
		return 0
	}
	for n := len(words); n >= 2 || n == len(words); n-- {
		p := strings.Join(words[:n], " ")
		q := strings.Join(words[len(words)-n:], " ")
		full := fullTitle
		if n < len(words) {
			full = 16
		}
		if hasPhrase(t.subject, p) || hasPhrase(t.subject, q) || hasPhrase(t.body, p) || hasPhrase(t.body, q) {
			return full
		}
	}
	return 0
}

var genderRx = regexp.MustCompile(`(?i)[\[(] ?(m|w|f|d|x|i|div|gn|all genders?|alle)( ?[/|,*] ?(m|w|f|d|x|i|div|gn|n))* ?[\])]|\b[mwfdx]/[mwfdx](/[mwfdxi])?\b|[*:_/]-?in(nen)?\b`)

// legal are the words of a company name that say nothing about which company it is.
var legal = map[string]bool{"gmbh": true, "ag": true, "se": true, "kg": true, "co": true, "inc": true, "ltd": true, "llc": true,
	"limited": true, "corp": true, "corporation": true, "plc": true, "ug": true, "ev": true, "mbh": true, "kgaa": true, "ohg": true,
	"gbr": true, "eg": true, "sarl": true, "sa": true, "bv": true, "nv": true, "ab": true, "oy": true, "as": true, "srl": true,
	"spa": true, "haftungsbeschraenkt": true, "company": true, "gmbhco": true, "the": true, "und": true, "and": true}

// general are words that many company names and mail addresses share.
var general = map[string]bool{"digital": true, "software": true, "systems": true, "system": true, "solutions": true, "group": true,
	"gruppe": true, "holding": true, "global": true, "international": true, "deutschland": true, "germany": true, "europe": true,
	"cloud": true, "data": true, "tech": true, "technology": true, "technologies": true, "consulting": true, "services": true,
	"service": true, "energy": true, "health": true, "media": true, "studio": true, "labs": true, "bank": true, "deutsche": true,
	"first": true, "smart": true, "noreply": true, "notifications": true, "notification": true, "careers": true, "career": true,
	"jobs": true, "job": true, "karriere": true, "recruiting": true, "recruitment": true, "talent": true, "hiring": true, "hire": true,
	"bewerbung": true, "mail": true, "email": true, "info": true, "news": true, "donotreply": true, "people": true, "team": true,
	"apply": true, "talents": true, "support": true, "alerts": true, "mailer": true, "www": true}

// companyWords is the company name without legal form, as plain words.
func companyWords(s string) []string {
	return slices.DeleteFunc(strings.Fields(norm(strings.NewReplacer("e.V.", " ", "e. V.", " ", "& Co.", " ", "S.A.", " ", "B.V.", " ").Replace(s))),
		func(w string) bool { return legal[w] })
}

// norm is lower case words of letters and digits with single spaces, umlauts written out.
func norm(s string) string {
	return strings.Join(strings.FieldsFunc(umlauts.Replace(strings.ToLower(s)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+' && r != '#'
	}), " ")
}

// family is the name of a domain without its ending: applicant systems send from other endings than they serve.
func family(reg string) string {
	name, _, _ := strings.Cut(reg, ".")
	name, _, _ = strings.Cut(name, "-")
	return name
}

func compact(s string) string { return strings.ReplaceAll(norm(s), " ", "") }

// hasPhrase reports whether the words of phrase stand in text one after the other.
func hasPhrase(text, phrase string) bool {
	return phrase != "" && strings.Contains(" "+text+" ", " "+phrase+" ")
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func registrable(host string) string {
	d, err := publicsuffix.EffectiveTLDPlusOne(strings.TrimSuffix(host, "."))
	if err != nil {
		return host
	}
	return d
}

// tenantsOf are the names of the employer in the address of a posting at an applicant system: the first label
// (acme.recruitee.com) and the first part of the path (boards.greenhouse.io/acme).
func tenantsOf(raw string) (out []string) {
	u, err := url.Parse(raw)
	if err != nil || !shared(registrable(u.Hostname())) {
		return nil
	}
	first, _, _ := strings.Cut(u.Hostname(), ".")
	part, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	for _, k := range []string{compact(first), compact(part)} {
		if len(k) >= 3 && !general[k] {
			out = append(out, k)
		}
	}
	return out
}

// sharedDomains send for many employers: applicant systems, job boards, mail providers.
var sharedDomains = map[string]bool{"greenhouse.io": true, "greenhouse-mail.io": true, "lever.co": true, "myworkdayjobs.com": true,
	"myworkday.com": true, "myworkdaysite.com": true, "workday.com": true, "ashbyhq.com": true, "smartrecruiters.com": true, "personio.de": true, "personio.com": true,
	"recruitee.com": true, "tellent.com": true, "join.com": true, "teamtailor.com": true, "teamtailor-mail.com": true, "workable.com": true,
	"workablemail.com": true, "bamboohr.com": true, "softgarden.io": true, "softgarden.de": true, "softgarden.com": true, "jobvite.com": true,
	"icims.com": true, "successfactors.com": true, "successfactors.eu": true, "sapsf.com": true, "sapsf.eu": true, "taleo.net": true,
	"oraclecloud.com": true, "rexx-systems.com": true, "rexx-recruitment.com": true, "dvinci-easy.com": true, "dvinci-hr.com": true,
	"onlyfy.jobs": true, "onlyfy.com": true, "prescreen.io": true, "concludis.de": true, "umantis.com": true, "haufe.com": true,
	"heyrecruit.de": true, "talention.com": true, "coveto.de": true, "beesite.de": true, "p-i.ag": true, "pinpointhq.com": true,
	"breezy.hr": true, "breezy-mail.com": true, "jazzhr.com": true, "applytojob.com": true, "recruiterbox.com": true, "comeet.co": true,
	"rippling.com": true, "ultipro.com": true, "adp.com": true, "paylocity.com": true, "avature.net": true, "phenompeople.com": true,
	"eightfold.ai": true, "hackerrank.com": true, "codility.com": true, "calendly.com": true, "goodtime.io": true, "docusign.net": true,
	"linkedin.com": true, "indeed.com": true, "indeedemail.com": true, "stepstone.de": true, "xing.com": true, "wellfound.com": true,
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "outlook.de": true, "hotmail.com": true, "gmx.de": true, "gmx.net": true,
	"web.de": true, "t-online.de": true, "yahoo.com": true, "icloud.com": true, "proton.me": true, "sendgrid.net": true,
	"mailgun.org": true, "amazonses.com": true, "google.com": true}

func shared(reg string) bool { return sharedDomains[reg] }
