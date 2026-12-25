package answers

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// Fit is what filling a form ahead says about the job.
type Fit struct {
	Open   []Question // required questions nobody can answer yet
	Misfit string     // why a truthful answer shows that the job is not for the user, else empty
}

// Reasons why a job is not for the user. Each is certain: the form offers no true answer, or the true one is what the
// employer rules out.
const (
	MisfitPlace     = "place"     // more days in the office, or another place, than the user wants
	MisfitCountry   = "country"   // only for people who live in countries they do not
	MisfitPermit    = "permit"    // no right to work there, and no help with it
	MisfitLanguage  = "language"  // a language they do not speak
	MisfitStudent   = "student"   // for students only
	MisfitLevel     = "level"     // more years than their whole career, or hardly anything of what is asked for
	MisfitClearance = "clearance" // a security clearance they cannot have
	MisfitContract  = "contract"  // another kind of contract or working time
	MisfitTravel    = "travel"    // more travel than they want
)

// Filled is a field of a form with its value; an empty value is open.
type Filled struct {
	Question
	Value string
}

var (
	placementRx = regexp.MustCompile(`\b(this|the|our|an?|for an|length of the|of the) (\w+ )?(internships?|apprenticeship|praktikum|praktikums|werkstudent\w*|working student|combined study|ausbildung|graduate program)\b|\b(internship (program|agreement|opportunity|lasting)|working student|werkstudent\w*|combined study program|duales studium|pflichtpraktikum|contrat d apprentissage|(rythme|contrat) d alternance|contrato de practicas)\b`)
	studentJob  = regexp.MustCompile(`(?i)\b(intern|internship|praktik(um|ant\w*)|werkstudent\w*|working student|ausbildung|azubi\w*|auszubildende\w*|duales studium|alternance|alternant[e]?|stagiaire|apprentissage|becari[oa]|tirocinio|apprentice(ship)?)\b`)
	studyingRx  = regexp.MustCompile(`\b(currently|current|aktuell|derzeit|presently) .{0,30}(enrolled|pursuing|studying|attend\w*|studierst|immatrikuliert)\b|\b(school|university) (are you studying|do you currently|are you currently)\b|\banticipated graduation\b|\bstudents? currently enrolled\b`)
	lastRx      = regexp.MustCompile(`\b(last|most recent\w*|previous\w*|graduated)\b`)
	onlyRx      = regexp.MustCompile(`\b(only|must|required?|requires|mandatory|necessary|need to|have to|essential|voraussetzung|zwingend|erforderlich|edellytamme|notwendig)\b`)
	resideRx    = regexp.MustCompile(`\b(reside|residing|residence|live|living|located|based|work from|working from|wohnst|wohnhaft|wohnort)\b`)
	livedRx     = regexp.MustCompile(`\bhow long have you (been living|lived|been based|been resident)\b`)
	noHelpRx    = regexp.MustCompile(`\b(not|unable|cannot|can not|don t|do not|no) (\w+ ){0,5}(sponsor\w*|visa support|visas?)\b|\bkeine? (\w+ )?(visum|sponsoring|visa)\b`)
	provenRx    = regexp.MustCompile(`\b(clearance|sicherheitsueberpruefung)\b`)
	licenceRx   = regexp.MustCompile(`\b(active|valid|unrestricted|qualifying|current|gueltige\w*) .{0,40}\b(licen[cs]e|law degree|medical degree|approbation|registration)\b`)
	stateOptRx  = regexp.MustCompile(`^([A-Z]{2}|[A-Z][a-z]+( [A-Z][a-z]+)? \([A-Z]{2}\))$`)
	elseRx      = regexp.MustCompile(`^(none|other|not|no|outside|elsewhere|international|n a|rest|another|keine|andere)\b`)
)

// Misfit says why a form shows that the job is not for the user, empty when nothing does.
func Misfit(k Knowledge, form []Filled) string {
	p := newPerson(k, time.Now())
	if p.isStudent() == no && studentJob.MatchString(k.Job.Title) {
		return MisfitStudent
	}
	asked, lacking := 0, 0
	for _, f := range form {
		if !f.Required || f.Input == "file" {
			continue
		}
		q := f.Question
		if len(q.Options) == 1 && words(q.Options[0]) != words(q.Label) { // "Please confirm the following": the option is the question
			q.Label += ". " + q.Options[0]
		}
		r := read(q, k.Job.Language)
		if why := p.misfit(r, f); why != "" {
			return why
		}
		if had, known := p.lacks(r, f); known {
			asked++
			if !had {
				lacking++
			}
		}
	}
	// Three things the job asks for and the user has not done, and next to none they have.
	if lacking >= 3 && lacking*5 >= asked*4 {
		return MisfitLevel
	}
	return ""
}

func (p *person) misfit(r *reading, f Filled) string {
	refuses := stance(words(f.Value)) < 0 && !has(words(f.Value), `\b(but|willing|open to|happy to|relocat\w*)\b`)
	switch {
	case p.isStudent() == no && (placementRx.MatchString(r.label) && !has(r.label, `\b(have you|excluding|abgeschlossen\w*|completed|previous)\b`) || studyingRx.MatchString(r.label) && !lastRx.MatchString(r.label) && (f.Value == "" && r.q.Choice() && !slices.ContainsFunc(r.opts, func(o string) bool { return elseRx.MatchString(o) || o == "other" }) || onlyRx.MatchString(r.label))):
		return MisfitStudent
	case provenRx.MatchString(r.label) && p.fact("statement.clearance") == "none" && onlyRx.MatchString(r.label) && p.livesOutside(r):
		return MisfitClearance
	case p.offersOnlyElsewhere(r), livedRx.MatchString(r.label) && p.livesOutside(r):
		return MisfitCountry
	case refuses && resideRx.MatchString(r.ask) && (p.wouldMove() != yes || p.rightsMissing(r)) && onlyRx.MatchString(match(`\brequired documentation\b`).ReplaceAllString(r.label+" "+r.hint, "")) && p.livesOutside(r):
		return MisfitCountry
	case refuses && rightsRx.MatchString(r.label) && !needsRx.MatchString(r.ask) && noHelpRx.MatchString(r.label+" "+r.hint) && p.rightsMissing(r):
		return MisfitPermit
	case refuses && has(r.label, `\b(citizenship|citizens?|nationals?) (is|are|must|only)\b.{0,20}\b(required|mandatory|eligible|only|be)\b|\bmust be an? \w+ (citizen|national)\b`) && p.rightsMissing(r):
		return MisfitPermit
	case refuses && licenceRx.MatchString(r.label):
		return MisfitLevel
	case p.tongueMissing(r, refuses):
		return MisfitLanguage
	}
	if m := yearsFloorRx.FindStringSubmatch(r.ask); m != nil && refuses && r.polar() {
		floor, _ := number(m[1])
		if most, _, ok := p.mostYears(); ok && most < floor && floor <= 40 {
			return MisfitLevel
		}
	}
	return p.misfitDemand(r, f, refuses)
}

// misfitDemand names what the job wants and the user has ruled out.
func (p *person) misfitDemand(r *reading, f Filled, refuses bool) string {
	single := len(r.opts) == 1
	if !refuses && !single && f.Value != "" || !consentRx.MatchString(r.label) && !single || aboutPast.MatchString(r.ask) || needsRx.MatchString(r.label) {
		return ""
	}
	found, _ := r.demandsOf()
	found = slices.DeleteFunc(found, func(d demand) bool { return d.name == "rights" || d.name == "other" || d.name == "remote" })
	name, _ := p.refused(r, found)
	switch name {
	case "hours", "contract":
		return MisfitContract
	case "presence":
		if resideRx.MatchString(r.ask) && !officeRx.MatchString(r.ask) && p.livesOutside(r) {
			return MisfitCountry // "Are you based in the US or Canada?"
		}
		return MisfitPlace
	case "travel":
		return MisfitTravel
	case "language":
		if onlyRx.MatchString(r.label) {
			return MisfitLanguage
		}
	}
	return ""
}

// rightsMissing reports that the user may not work where the question or the job is.
func (p *person) rightsMissing(r *reading) bool {
	areas := areasIn(r.q.Label)
	if len(areas) == 0 {
		areas = p.jobCountries()
	}
	may, _ := p.rightsIn(areas)
	return may == no
}

// isStudent says whether the user is enrolled; unknown without their degrees.
func (p *person) isStudent() tri {
	if len(p.k.Education) == 0 {
		return unknown
	}
	for _, e := range p.k.Education {
		if e.Current {
			return yes
		}
		if end, ok := month(e.End); !ok || end.After(p.now) {
			return unknown
		}
	}
	return no
}

// livesOutside reports a question that names countries, none of them the user's.
func (p *person) livesOutside(r *reading) bool {
	areas := areasIn(r.q.Label)
	if len(areas) == 0 {
		areas = areasIn(r.q.Hint)
	}
	return p.home != nil && len(areas) > 0 && !slices.ContainsFunc(areas, func(a area) bool { return a.holds(p.home) })
}

// offersOnlyElsewhere reports a question for the place somebody lives in or works from whose options are all in other
// countries.
func (p *person) offersOnlyElsewhere(r *reading) bool {
	if p.home == nil || len(r.opts) < 3 || !resideRx.MatchString(r.label) || has(r.label, `\b(prefer\w*|office|willing|relocat\w*|interested|would you like)\b`) {
		return false
	}
	states := 0
	for i, o := range r.q.Options {
		switch areas := areasIn(o); {
		case elseRx.MatchString(r.opts[i]):
			return false
		case stateOptRx.MatchString(strings.TrimSpace(o)):
			states++
		case len(areas) == 0, slices.ContainsFunc(areas, func(a area) bool { return a.holds(p.home) }):
			return false
		}
	}
	return states == 0 || states >= 5 // states of the US, not a few codes of something else
}

// tongueMissing reports a language the form takes for granted or requires and the user does not speak.
func (p *person) tongueMissing(r *reading, refuses bool) bool {
	langs := languagesIn(r.ask)
	if len(langs) != 1 || !speakRx.MatchString(r.label) || notSpeakRx.MatchString(r.label) || p.listed(langs[0]) || len(p.k.Languages) == 0 || !p.k.Settled {
		return false
	}
	if refuses {
		return onlyRx.MatchString(r.label + " " + r.hint)
	}
	if !r.q.Choice() || r.polar() {
		return false
	}
	levels := 0
	for _, o := range r.opts {
		lo, _, ok := parseLevel(o)
		if ok && lo == 0 || noneOptRx.MatchString(o) {
			return false // the form knows people without it
		}
		if ok {
			levels++
		}
	}
	return levels >= 2
}

// lacks says whether a question asks for experience, and whether the user has it.
func (p *person) lacks(r *reading, f Filled) (had, known bool) {
	if f.Value == "" || !p.k.Settled || !r.q.Choice() && f.Input != "text" && f.Input != "number" {
		return false, false
	}
	a, _ := experience(p, r)
	if a == nil || a.Value != f.Value {
		return false, false
	}
	return !slices.Contains(Reasons(a.Basis), settledBasis), true
}
