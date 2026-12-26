// Package jobkind tells sorts of employers and jobs that people leave out in one word: consultancies, temporary work,
// gambling, on-call duty. The rules read the company, the title and the text of a posting and have to be sure.
package jobkind

import (
	"regexp"
	"strings"
)

// Kind is a sort of employer or job.
type Kind string

// Kinds.
const (
	TempWork   Kind = "temp_work"  // temporary employment and recruiters hiring for somebody else
	Consulting Kind = "consulting" // projects at customers
	Agency     Kind = "agency"     // advertising and web agencies
	Defense    Kind = "defense"
	Finance    Kind = "finance" // banks and insurers
	Gambling   Kind = "gambling"
	Crypto     Kind = "crypto"
	Public     Kind = "public"
	Startup    Kind = "startup"
	OnCall     Kind = "on_call"
	Shifts     Kind = "shifts"
	Lead       Kind = "lead" // manag(?:e|ing) (?:people|teams?)
	Student    Kind = "student"
)

// Kinds lists all kinds in the order the interface shows them.
var Kinds = []Kind{TempWork, Consulting, Agency, Defense, Finance, Gambling, Crypto, Public, Startup, OnCall, Shifts, Lead, Student}

type rule struct {
	kind Kind
	// What gives a posting away: its company, its title, its text. A text rule has to be sure, a posting that only
	// mentions the word is not of the kind.
	company, title, text *regexp.Regexp
}

func rx(s string) *regexp.Regexp { return regexp.MustCompile(`\b(?:` + s + `)\b`) }

var rules = []rule{
	{TempWork,
		rx(`hays|randstad|adecco|brunel|ferchau|akkodis|modis|michael page|page ?group|robert half|robert walters|computer futures|progressive recruitment|manpower\w*|gulp|amadeus fire|dis ag|orizon|tempton|sthree|harvey nash|nigel frank|personaldienstleist\w*|personalservice|personalberatung|zeitarbeit|staffing|recruit(ing|ment)( \w+)?`),
		nil,
		rx(`arbeitnehmerueberlassung|zeitarbeit(sfirma|sunternehmen)?|im rahmen der (anue|personalvermittlung)|personaldienstleister|(fuer|im auftrag) (unseren|unseres|einen unserer) (kunden|mandanten)( suchen)?|unser (kunde|mandant) (ist|sucht)|(on behalf of|for) (our|one of our) clients? (we|is|are|a|an)|our client(,| is| are)`)},
	{Consulting,
		rx(`\w*consult\w*|\w*beratung\w*|advisory|accenture|capgemini|adesso|msg( systems)?|sopra steria|\w+ reply|reply|cgi|deloitte|kpmg|pwc|pricewaterhouse\w*|ernst (and|&) young|bearingpoint|ntt data|infosys|tata consultancy|tcs|cognizant|wipro|materna|valantic|mhp|exxeta|iteratec|codecentric|inovex|jambit|tng technology|thoughtworks|epam|gft|dxc|atos|eviden|senacor|cofinpro|q_?perior|zuehlke|netlight|andrena|maibornwolff|opitz|computacenter|bechtle`),
		rx(`\w*consultants?|\w*berater(in)?`),
		rx(`(vor ort )?(bei|beim) (unseren )?kunden vor ort|at (the |our )?(client|customer)s? sites?|in (spannenden |wechselnden )?kundenprojekten|(for|with) (our )?clients? across (various|different|multiple) industries|projekte (bei|fuer) unsere\w* kunden aus (verschiedenen|unterschiedlichen)`)},
	{Agency,
		rx(`\w*agentur\w*|agency|agencies`), nil,
		rx(`(fuehrende|inhabergefuehrte|unsere|als) (\w+ )?(digital|werbe|web|internet|kreativ|marketing)agentur|(we are|as) an? (\w+ )?(digital|creative|web|marketing|advertising) agency`)},
	{Defense,
		rx(`\w*rheinmetall\w*|hensoldt|helsing|mbda|diehl defen[cs]e|knds|krauss maffei wegmann|heckler\w*|bundeswehr|bwi( gmbh)?|tkms|\w* defen[cs]e`),
		rx(`defen[cs]e|military|ruestung\w*|wehrtechnik`),
		rx(`ruestungs(industrie|konzern|unternehmen)|wehrtechni\w+|verteidigungsindustrie|defen[cs]e (industry|sector|technology|company|contractor)|(for|fuer) (the |die )?(bundeswehr|armed forces|streitkraefte)`)},
	{Finance,
		rx(`(\w+ )?bank|\w*(landes|volks|direkt|gross|privat|bau|noten)bank\w*|bankhaus|bank (of|fuer|ag|gmbh) ?\w*|\w*sparkassen?\w*|\w*versicherung\w*|\w*insurance|\w*bausparkasse|raiffeisen\w*|allianz|axa|ergo( group)?|generali|munich re|hannover rueck|commerzbank|deutsche bank|ing( diba)?|n26|trade republic|jpmorgan\w*|goldman sachs|finanz informatik|bnp paribas|huk coburg|signal iduna|debeka|talanx|provinzial`),
		nil,
		rx(`(we are|we re|as|wir sind|als) (an? |eine? |the |die )?(\w+ ){0,2}(bank|neobank|insurer|insurance company|versicherung|versicherer|versicherungskonzern)`)},
	{Gambling,
		rx(`\w*casino\w*|tipico|bwin|entain|bet365|flutter|loewen (entertainment|play)|merkur( group)?|gauselmann|evolution gaming|betsson|kindred|lottoland|lotto\w*|playtech|unibet`),
		rx(`casino|i ?gaming|betting|sportsbook`),
		rx(`online ?casinos?|sportwetten|sports betting|i ?gaming|gluecksspiel(anbieter|branche|industrie)?|gambling (industry|company|operator)`)},
	{Crypto,
		rx(`\w*crypto\w*|\w*blockchain\w*|\w*coin(base)?|kraken|binance|ledger|consensys|bitpanda|bitvavo|chainlink( labs)?|ripple`),
		rx(`blockchain|crypto(currency)?|web ?3|smart contracts?|solidity|defi|protocol engineer`),
		rx(`crypto ?(currenc\w+|exchange|assets?|native|industry|trading)|kryptowaehrung\w*|blockchain (company|industry|technology|protocol|startup)|web ?3 (company|startup|space|industry)|defi`)},
	{Public,
		rx(`bundesamt\w*|landesamt\w*|\w*ministerium\w*|bundesagentur\w*|stadt(verwaltung)? \w+|landkreis \w+|itzbund|dataport|\w*polizei\w*|bundes(druckerei|bank|netzagentur)|land \w+|bezirksamt \w+|\w*behoerde\w*|ministry\w*`),
		nil, rx(`tvoed|tv ?l|tv ?h|entgeltgruppe e ?\d+|oeffentlichen dienst|besoldungsgruppe`)},
	{Startup,
		nil, rx(`founding \w+`),
		rx(`(we are|we re|wir sind|as) (an?|ein) (\w+ ){0,3}start ?up|(pre )?seed (funded|stage|round)|series a|early stage (start ?up|company)|(junges|wachsendes|schnell wachsendes) start ?up`)},
	{OnCall,
		nil, nil, rx(`rufbereitschaft|bereitschaftsdienste?|on ?call (rotation|duty|support|schedule|shifts?)|(participate|take part|share) in (the |our )?on ?call|pager duty`)},
	{Shifts,
		nil, rx(`schichtdienst|schichtleit\w+|night shift`),
		rx(`schicht(dienst|arbeit|betrieb|system|modell)|wechselschicht|(drei|3|zwei|2) ?schicht\w*|(rotating|night|24 7) shifts?|shift (work|pattern|rotation|system)`)},
	{Lead,
		nil, rx(`head of|(engineering|team|development|it) manager(in)?|team ?lead\w*|leitungs\w+|teamleit\w+|abteilungsleit\w+|bereichsleit\w+|gruppenleit\w+|director|vp|vice president|c[tis]o|leit(er|erin|ung)`),
		rx(`(disziplinarische|fachliche und disziplinarische) (fuehrung|verantwortung)|personalverantwortung|(manage|lead) (a|the|our) team of \d+|direct reports`)},
	{Student,
		nil, rx(`werkstudent\w*|praktik\w+|ausbildung\w*|auszubildende\w*|azubi\w*|dual(es|er)? stud\w+|trainee\w*|working student|student|intern(ship)?|apprentice\w*|abschlussarbeit|(bachelor|master)(arbeit| thesis)|thesis`), nil},
}

// Posting is what a kind is recognized by.
type Posting struct{ Company, Title, Text string }

// Of tells of which kinds a posting is. Each rule stands for itself; a posting that merely mentions a word
// ("defense in depth", "our clients") is of no kind.
func Of(p Posting) []Kind {
	company, title, text := plain(p.Company), plain(p.Title), plain(p.Text)
	var out []Kind
	for _, r := range rules {
		if r.company != nil && r.company.MatchString(company) || r.title != nil && r.title.MatchString(title) || r.text != nil && r.text.MatchString(text) {
			out = append(out, r.kind)
		}
	}
	return out
}

var folder = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "é", "e", "è", "e", "&", " and ")

// plain folds a text and keeps words only.
func plain(s string) string {
	return strings.Join(strings.FieldsFunc(folder.Replace(strings.ToLower(s)), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), " ")
}
