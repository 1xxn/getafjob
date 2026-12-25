package answers

import (
	"math"
	"regexp"
	"strings"
)

// States and provinces, time zones and other questions a form asks about the place of the user besides town and country.

// statesOf lists the larger towns of Germany, Austria and Switzerland by state: "English|German: towns".
var statesOf = func() map[string][2]string {
	out := map[string][2]string{}
	for _, l := range []string{
		"DE|Berlin|Berlin:berlin", "DE|Hamburg|Hamburg:hamburg", "DE|Bremen|Bremen:bremen,bremerhaven",
		"DE|Bavaria|Bayern:muenchen,nuernberg,augsburg,regensburg,ingolstadt,wuerzburg,fuerth,erlangen,bamberg,bayreuth,landshut,passau,rosenheim,kempten",
		"DE|Baden-Württemberg|Baden-Württemberg:stuttgart,mannheim,karlsruhe,freiburg im breisgau,heidelberg,heilbronn,ulm,pforzheim,reutlingen,esslingen,ludwigsburg,tuebingen,konstanz",
		"DE|Hesse|Hessen:frankfurt am main,wiesbaden,kassel,darmstadt,offenbach,hanau,giessen,marburg,fulda",
		"DE|North Rhine-Westphalia|Nordrhein-Westfalen:koeln,duesseldorf,dortmund,essen,duisburg,bochum,wuppertal,bielefeld,bonn,muenster,moenchengladbach,gelsenkirchen,aachen,krefeld,oberhausen,hagen,hamm,muelheim,leverkusen,solingen,herne,neuss,paderborn,siegen",
		"DE|Lower Saxony|Niedersachsen:hannover,braunschweig,oldenburg,osnabrueck,wolfsburg,goettingen,hildesheim,salzgitter,lueneburg",
		"DE|Saxony|Sachsen:leipzig,dresden,chemnitz,zwickau", "DE|Saxony-Anhalt|Sachsen-Anhalt:halle,magdeburg,dessau",
		"DE|Thuringia|Thüringen:erfurt,jena,gera,weimar", "DE|Brandenburg|Brandenburg:potsdam,cottbus,brandenburg an der havel",
		"DE|Mecklenburg-Western Pomerania|Mecklenburg-Vorpommern:rostock,schwerin,greifswald,stralsund", "DE|Schleswig-Holstein|Schleswig-Holstein:kiel,luebeck,flensburg",
		"DE|Rhineland-Palatinate|Rheinland-Pfalz:mainz,ludwigshafen am rhein,koblenz,trier,kaiserslautern", "DE|Saarland|Saarland:saarbruecken",
		"AT|Vienna|Wien:wien", "AT|Styria|Steiermark:graz", "AT|Upper Austria|Oberösterreich:linz,wels", "AT|Salzburg|Salzburg:salzburg", "AT|Tyrol|Tirol:innsbruck", "AT|Carinthia|Kärnten:klagenfurt,villach",
		"CH|Zurich|Zürich:zuerich,winterthur", "CH|Bern|Bern:bern", "CH|Basel-Stadt|Basel-Stadt:basel", "CH|Geneva|Genf:genf,geneve", "CH|Vaud|Waadt:lausanne", "CH|Lucerne|Luzern:luzern", "CH|St. Gallen|St. Gallen:st gallen", "CH|Zug|Zug:zug",
	} {
		names, towns, _ := strings.Cut(l, ":")
		n := strings.Split(names, "|")
		for t := range strings.SplitSeq(towns, ",") {
			out[n[0]+" "+t] = [2]string{n[1], n[2]}
		}
	}
	return out
}()

// state is the state the user's town lies in, in English and German.
func (p *person) state() ([2]string, bool) {
	name := p.city.name
	if p.city.place != nil {
		name = words(p.city.place.Name)
	}
	s, ok := statesOf[p.homeCode()+" "+name]
	return s, ok && p.city.name != ""
}

const usStates = `(alabama|alaska|arizona|arkansas|california|colorado|connecticut|delaware|florida|georgia|hawaii|idaho|illinois|indiana|iowa|kansas|kentucky|louisiana|maine|maryland|massachusetts|michigan|minnesota|mississippi|missouri|montana|nebraska|nevada|new hampshire|new jersey|new mexico|new york|north carolina|north dakota|ohio|oklahoma|oregon|pennsylvania|rhode island|south carolina|south dakota|tennessee|texas|utah|vermont|virginia|washington|west virginia|wisconsin|wyoming)`

var usStatesRx = regexp.MustCompile(`\b` + usStates + `\b`)

var (
	stateFieldRx  = regexp.MustCompile(`^((your |current )?(state|province|state province|province state|state region|state or province|state province region|federal state|bundesland|canton|kanton)|(in )?(what|which) (state|province|bundesland|federal state) (are|do|is|bist|wohnst|lebst) (you|du|your)?.{0,40}|in welchem bundesland .{0,30})$`)
	usStateRx     = regexp.MustCompile(`\b(us|u s|united states) state\b`)
	usZoneRx      = regexp.MustCompile(`\b(eastern|central|mountain|pacific|est|cst|mst|pst|edt|cdt|pdt) (standard |daylight )?(time ?zones?|time)\b`)
	cetWorkRx     = regexp.MustCompile(`\b(cet|cest|central european time( ?zone)?)\b`)
	literalZipRx  = regexp.MustCompile(`(?i)\bnon[- ]?U\.?S\.?\b[^"“”']{0,60}\b(?:enter|write|type|put|use)\s+["“']([^"”']{1,20})["”']`)
	workingFromRx = regexp.MustCompile(`\b(what|which) location\b.{0,50}\bwill you (be )?work(ing)? from\b`)
)

var (
	// inZoneRx: "in a European time zone", "within 3 hours of CET".
	inZoneRx = regexp.MustCompile(`\b(?:in|within|work from|based in|located in)\b (?:an? |the |one of the )?(?:(\d|one|two|three|four) hours? (?:of|from|to|difference (?:to|from)) (?:the )?)?((?:central )?europe\w*|emea|cet|cest|utc|gmt|eet|berlin|us|u s|north american?|american?|est|pst|et|pt|asian?|apac|australian?)(?: time(?: ?zones?)?| ?zone)?$`)
	// offsets are hours from UTC in winter.
	offsets = map[string]float64{"CET": 1, "CEST": 2, "EET": 2, "GMT": 0, "UTC": 0, "EST": -5, "ET": -5, "PST": -8, "PT": -8}
)

// betweenRx: "between US Mountain Time and Eastern European Time".
var betweenRx = regexp.MustCompile(`\bbetween (?:the )?(.{2,40}?(?: time)?(?: ?zone)?) and (?:the )?(.{2,40}?(?: time)?(?: ?zone)?)$`)

// offsetOf reads the name of a time zone.
func offsetOf(name string) (float64, bool) {
	for _, z := range []struct {
		rx    string
		hours float64
	}{{`\b(eastern european|eet)\b`, 2}, {`\b(central european|cet|berlin|paris)\b`, 1}, {`\b(western european|gmt|utc|london)\b`, 0}, {`\b(pacific|pst|pt)\b`, -8}, {`\b(mountain|mst|mt)\b`, -7},
		{`\b(central|cst|ct)\b`, -6}, {`\b(eastern|est|et)\b`, -5}} {
		if has(name, z.rx) {
			return z.hours, true
		}
	}
	return 0, false
}

// region answers about state, time zone and what a US form wants from somebody outside the US.
func region(p *person, r *reading) (*Answer, bool) {
	if p.home == nil {
		return nil, false
	}
	american := p.home.code == "US" || p.home.code == "CA" || p.home.code == "MX"
	const land, town = "fact:personal.country", "fact:personal.city"
	if m := literalZipRx.FindStringSubmatch(r.q.Label + " " + r.q.Hint); m != nil && r.free() && has(r.label, `\b(zip|postal)\b`) {
		return derived(m[1], p.home.code != "US", land)
	}
	states := len(match(`\b`+usStates+`\b`).FindAllString(r.label, -1))
	switch {
	case betweenRx.MatchString(r.ask) && r.simplePolar():
		m := betweenRx.FindStringSubmatch(r.ask)
		own, okOwn := offsets[strings.Fields(zones[p.homeCode()].name + " none")[0]]
		a, okA := offsetOf(m[1])
		b, okB := offsetOf(m[2])
		if !okOwn || !okA || !okB {
			return nil, true
		}
		v, ok := r.yesNo(own >= min(a, b) && own <= max(a, b), false)
		return derived(v, ok, land)
	case usStateRx.MatchString(r.label) && r.free() && has(r.ask, `^(in )?(what|which)\b`):
		if p.home.code == "US" {
			return nil, true
		}
		return derived(r.say("None, I live in "+p.home.en, "Keiner, ich lebe in "+p.home.de), true, land)
	case states >= 3 && r.simplePolar() && has(r.ask, `\b(live|reside|located|based|resident)\b`) && has(r.ask, `^(do|are) you\b`) && len(areasIn(r.q.Label)) <= 1:
		if p.home.code == "US" {
			return nil, true
		}
		v, ok := r.yesNo(false, false)
		return derived(v, ok, land)
	case stateFieldRx.MatchString(r.ask):
		if r.q.Choice() {
			return p.outsideStates(r)
		}
		s, ok := p.state()
		if !ok || !r.free() || r.q.Input == "date" {
			return nil, true
		}
		v := r.say(s[0], s[1])
		if len(strings.Fields(r.ask)) > 3 { // a sentence, not a line of an address
			v += ", " + r.say(p.home.en, p.home.de)
		}
		return derived(v, true, town)
	case workingFromRx.MatchString(r.label) && r.free():
		if !p.worksFromHome() || p.fact("personal.city") == "" {
			return nil, true
		}
		v := p.fact("personal.city")
		if code := p.fact("personal.postal_code"); code != "" && has(r.label, `\b(zip|postal|postleitzahl|plz)\b`) {
			v = code + " " + v
		}
		return derived(v+", "+r.say(p.home.en, p.home.de), true, town, land)
	case usZoneRx.MatchString(r.ask) && r.simplePolar() && has(r.ask, `^(are|do) you .{0,30}\b(based|located|live|reside|living)\b`):
		if american {
			return nil, true
		}
		v, ok := r.yesNo(false, false)
		return derived(v, ok, land)
	case inZoneRx.MatchString(r.ask) && has(r.ask, `\b(time ?zones?|hours?|time)\b`) && r.simplePolar():
		z, ok := offsets[strings.Fields(zones[p.homeCode()].name + " none")[0]]
		if !ok {
			return nil, true
		}
		m := inZoneRx.FindStringSubmatch(r.ask)
		out := unknown
		switch name := m[2]; {
		case m[1] != "" && has(name, `^(cet|cest|utc|gmt|eet|est|et|pst|pt|berlin|central european)`):
			hours, _ := number(m[1])
			ref, known := offsets[strings.ToUpper(strings.Fields(name)[0])]
			if strings.HasPrefix(name, "central european") || name == "berlin" {
				ref, known = 1, true
			}
			if known {
				out = triOf(math.Abs(z-ref) <= hours)
			}
		case m[1] == "" && has(name, `^(europe\w*|emea|cet|central european)`):
			out = yes // every zone listed for a home country is a European one
			if strings.HasPrefix(name, "c") && z != 1 {
				out = no
			}
		case m[1] == "" && has(name, `^(us|u s|american?|north american?|est|pst|et|pt|asian?|apac|australian?)`):
			out = no
		}
		if out == unknown {
			return nil, true
		}
		v, ok := r.yesNo(out == yes, false)
		return derived(v, ok, land)
	case cetWorkRx.MatchString(r.label) && r.simplePolar() && has(r.label, `\b(hours|schedule|overlap|zeiten|arbeitszeit\w*)\b`):
		// Working at the hours of one's own time zone; evenings and nights are another matter.
		if z, ok := zones[p.homeCode()]; !ok || !strings.HasPrefix(z.name, "CET") || has(r.label, `\b(evenings?|afternoon|nights?|weekends?|early|late|\d{1,2} \d\d|on ?call|shifts?|abends|nachts|wochenende\w*|if not|unless)\b`) {
			return nil, true
		}
		if !has(r.label, `\b(work for you|able|available|comfortable|okay|ok|can you|willing|fit|passt|moeglich|kannst|bereit)\b`) {
			return nil, true
		}
		v, ok := r.yesNo(true, false)
		return derived(v, ok, land)
	}
	return nil, false
}

// outsideStates picks the option for somebody who lives outside the states a list names.
func (p *person) outsideStates(r *reading) (*Answer, bool) {
	if s, ok := p.state(); ok {
		if v, ok := r.only(func(_ int, o string) bool { return o == words(s[0]) || o == words(s[1]) }); ok {
			return derived(v, true, "fact:personal.city")
		}
	}
	if p.home.code == "US" {
		return nil, true
	}
	v, ok := r.only(func(_ int, o string) bool {
		return has(o, `\b(outside (of )?(the )?(us|u s|usa|united states)|not (in|based in|located in) (the )?(us|u s|usa|united states)|non us|international)\b`) || notApplicableRx.MatchString(o) || restRx.MatchString(o)
	})
	return derived(v, ok, "fact:personal.country")
}
