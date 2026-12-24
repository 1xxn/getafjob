package answers

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/places"
)

// country is a country with its names in English and German, the words for its citizens and the regions it is in:
// E EU, A EEA without EU, S Switzerland, B United Kingdom, e euro, x rest of Europe, N North America, L Latin America,
// P Asia and Pacific, M Middle East and Africa.
type country struct {
	code, en, de, regions string
	names                 []string // normalized names and abbreviations
	people                []string // normalized adjectives and words for its citizens
}

var countries = func() []country {
	var out []country
	for l := range strings.Lines(countryTable) {
		f := strings.Split(strings.TrimSpace(l), "|")
		if len(f) != 6 {
			continue
		}
		c := country{code: f[0], en: f[1], de: f[2], regions: f[3], names: []string{words(f[1]), words(f[2])}}
		for _, n := range strings.Split(f[4], ",") {
			if n = words(n); n != "" {
				c.names = append(c.names, n)
			}
		}
		for _, n := range strings.Split(f[5], ",") {
			if n = words(n); n != "" {
				c.people = append(c.people, n)
			}
		}
		out = append(out, c)
	}
	return out
}()

// code|English|German|regions|other names|people
const countryTable = `
DE|Germany|Deutschland|Ee|federal republic of germany,allemagne,germania,alemania,alemanha,duitsland,tyskland,niemcy,niemczech,deu|german,deutsch,deutsche,deutscher,deutschen
AT|Austria|Österreich|Ee|autriche,oostenrijk,osterrike,ostrig,austrii,aut|austrian,österreichisch,österreichische,österreicher,österreicherin,österreichischen
CH|Switzerland|Schweiz|S|suisse,svizzera,suiza,suica,sveits,szwajcaria,szwajcarii,elvetia,swiss confederation,zwitserland,che|swiss,schweizer,schweizerin,schweizerisch,schweizerische
FR|France|Frankreich|Ee|francia,frankrijk,franca,frankrike,frankrig,francja,francji,franta,fra|french,französisch,französische,franzose,französin
IT|Italy|Italien|Ee|italia,italie,wlochy,wloszech,ita|italian,italienisch,italienische,italiener,italienerin
ES|Spain|Spanien|Ee|españa,espana,spanje,espagne,spagna,espanha,spania,hiszpania,hiszpanii|spanish,spaniard,spanisch,spanische,spanier,spanierin
PT|Portugal|Portugal|Ee|prt,portogallo,portugalia,portugalii|portuguese,portugiesisch,portugiesische,portugiese,portugiesin
NL|Netherlands|Niederlande|Ee|the netherlands,holland,nederland,pays bas,paises bajos,paesi bassi,paises baixos,holandia,holandii,olanda,nld|dutch,niederländisch,niederländische,niederländer,niederländerin
BE|Belgium|Belgien|Ee|belgique,belgië,belgica,belgio,belgia,belgii,bel|belgian,belgisch,belgische,belgier,belgierin
LU|Luxembourg|Luxemburg|Ee|lux|luxembourger,luxembourgish,luxemburger,luxemburgisch
IE|Ireland|Irland|Ee|republic of ireland,irl|irish,irisch,irische,ire
DK|Denmark|Dänemark|E|danmark,danemark,dinamarca,danimarca,dania,danii,denemarken,dnk|danish,dane,dänisch,dänische,däne,dänin
SE|Sweden|Schweden|E|sverige,suede,suecia,svezia,szwecja,szwecji,suedia,zweden,swe|swedish,swede,schwedisch,schwedische,schwede,schwedin
FI|Finland|Finnland|Ee|suomi,fin|finnish,finn,finnisch,finnische,finne,finnin
PL|Poland|Polen|E|polska,polsce,pologne,polonia,pol|polish,pole,polnisch,polnische,pole,polin
CZ|Czech Republic|Tschechien|E|czechia,tschechische republik,cze|czech,tschechisch,tschechische,tscheche,tschechin
SK|Slovakia|Slowakei|Ee|slovak republic,svk|slovak,slovakian,slowakisch,slowakische,slowake,slowakin
HU|Hungary|Ungarn|E|hun|hungarian,ungarisch,ungarische,ungar,ungarin
RO|Romania|Rumänien|E|roumanie,rumania,rumunia,rumunii,roemenie,rou|romanian,rumänisch,rumänische,rumäne,rumänin
BG|Bulgaria|Bulgarien|Ee|bgr|bulgarian,bulgarisch,bulgarische,bulgare,bulgarin
GR|Greece|Griechenland|Ee|hellas,grc|greek,griechisch,griechische,grieche,griechin
HR|Croatia|Kroatien|Ee|hrvatska,hrv|croatian,croat,kroatisch,kroatische,kroate,kroatin
SI|Slovenia|Slowenien|Ee|svn|slovenian,slovene,slowenisch,slowenische,slowene,slowenin
EE|Estonia|Estland|Ee|est|estonian,estnisch,estnische,este,estin
LV|Latvia|Lettland|Ee|lva|latvian,lettisch,lettische,lette,lettin
LT|Lithuania|Litauen|Ee|ltu|lithuanian,litauisch,litauische,litauer,litauerin
CY|Cyprus|Zypern|Ee|cyp|cypriot,zyprisch,zyprische,zyprer
MT|Malta|Malta|Ee|mlt|maltese,maltesisch,maltesische,malteser
NO|Norway|Norwegen|A|norge,norvege,noruega,norvegia,norwegia,norwegii,noorwegen,nor|norwegian,norwegisch,norwegische,norweger,norwegerin
IS|Iceland|Island|A|isl|icelandic,icelander,isländisch,isländische,isländer
LI|Liechtenstein|Liechtenstein|A|lie|liechtensteiner
GB|United Kingdom|Vereinigtes Königreich|B|uk,u k,great britain,großbritannien,england,scotland,wales,northern ireland,britain,gbr,united kingdom of great britain and northern ireland|british,briton,britisch,britische,brite,britin
UA|Ukraine|Ukraine|x|ukr|ukrainian,ukrainisch,ukrainische,ukrainer,ukrainerin
RU|Russia|Russland|x|russian federation,rus|russian,russisch,russische,russe,russin
BY|Belarus|Belarus|x|weißrussland,blr|belarusian,belarussisch
RS|Serbia|Serbien|x|srb|serbian,serb,serbisch,serbische,serbe,serbin
BA|Bosnia and Herzegovina|Bosnien und Herzegowina|x|bosnia,bosnia herzegovina,bih|bosnian,bosnisch,bosnische
ME|Montenegro|Montenegro|x|mne|montenegrin
MK|North Macedonia|Nordmazedonien|x|macedonia,mkd|macedonian,mazedonisch
AL|Albania|Albanien|x|alb|albanian,albanisch,albanische,albaner,albanerin
XK|Kosovo|Kosovo|x||kosovar,kosovan,kosovarisch
MD|Moldova|Moldau|x|republic of moldova,mda|moldovan,moldauisch
GE|Georgia|Georgien|x|geo|georgian,georgisch,georgische
AM|Armenia|Armenien|x|arm|armenian,armenisch,armenische
AZ|Azerbaijan|Aserbaidschan|x|aze|azerbaijani,aserbaidschanisch
TR|Turkey|Türkei|x|türkiye,turkiye,tur|turkish,turk,türkisch,türkische,türke,türkin
US|United States|USA|N|united states of america,usa,u s a,u s,vereinigte staaten,vereinigte staaten von amerika|american,us citizen,amerikanisch,amerikanische,amerikaner
CA|Canada|Kanada|N|can|canadian,kanadisch,kanadische,kanadier
MX|Mexico|Mexiko|NL|méxico,mex|mexican,mexikanisch,mexikanische
BR|Brazil|Brasilien|L|brasil,bra|brazilian,brasilianisch,brasilianische,brasilianer
AR|Argentina|Argentinien|L|arg|argentine,argentinian,argentinisch,argentinische
CL|Chile|Chile|L|chl|chilean,chilenisch,chilenische
CO|Colombia|Kolumbien|L|col|colombian,kolumbianisch,kolumbianische
PE|Peru|Peru|L|perú,per|peruvian,peruanisch,peruanische
UY|Uruguay|Uruguay|L|ury|uruguayan
VE|Venezuela|Venezuela|L|ven|venezuelan,venezolanisch
EC|Ecuador|Ecuador|L|ecu|ecuadorian
CR|Costa Rica|Costa Rica|L|cri|costa rican
IN|India|Indien|P|ind|indian,indisch,indische,inder,inderin
PK|Pakistan|Pakistan|P|pak|pakistani,pakistanisch,pakistanische
BD|Bangladesh|Bangladesch|P|bgd|bangladeshi
LK|Sri Lanka|Sri Lanka|P|lka|sri lankan
NP|Nepal|Nepal|P|npl|nepalese,nepali
CN|China|China|P|people s republic of china,chn|chinese,chinesisch,chinesische,chinese,chinesin
HK|Hong Kong|Hongkong|P|hong kong sar|hongkonger
TW|Taiwan|Taiwan|P|twn|taiwanese
JP|Japan|Japan|P|jpn|japanese,japanisch,japanische,japaner
KR|South Korea|Südkorea|P|korea,republic of korea,korea south,kor|south korean,korean,südkoreanisch
SG|Singapore|Singapur|P|sgp|singaporean
MY|Malaysia|Malaysia|P|mys|malaysian
ID|Indonesia|Indonesien|P|idn|indonesian,indonesisch
PH|Philippines|Philippinen|P|the philippines,phl|filipino,philippine
TH|Thailand|Thailand|P|tha|thai
VN|Vietnam|Vietnam|P|viet nam,vnm|vietnamese,vietnamesisch
AU|Australia|Australien|P|aus|australian,australisch,australische,australier
NZ|New Zealand|Neuseeland|P|nzl|new zealander
KZ|Kazakhstan|Kasachstan|P|kaz|kazakh,kazakhstani,kasachisch
UZ|Uzbekistan|Usbekistan|P|uzb|uzbek
IR|Iran|Iran|M|islamic republic of iran,irn|iranian,iranisch,iranische,iraner,iranerin
IQ|Iraq|Irak|M|irq|iraqi,irakisch,irakische
SY|Syria|Syrien|M|syrian arab republic,syr|syrian,syrisch,syrische,syrer,syrerin
IL|Israel|Israel|M|isr|israeli,israelisch
LB|Lebanon|Libanon|M|lbn|lebanese,libanesisch
JO|Jordan|Jordanien|M|jor|jordanian,jordanisch
SA|Saudi Arabia|Saudi-Arabien|M|sau|saudi,saudi arabian
AE|United Arab Emirates|Vereinigte Arabische Emirate|M|uae,are|emirati
QA|Qatar|Katar|M|qat|qatari
AF|Afghanistan|Afghanistan|P|afg|afghan,afghanisch,afghanische
EG|Egypt|Ägypten|M|egy|egyptian,ägyptisch,ägyptische
MA|Morocco|Marokko|M|mar|moroccan,marokkanisch,marokkanische
TN|Tunisia|Tunesien|M|tun|tunisian,tunesisch,tunesische
DZ|Algeria|Algerien|M|dza|algerian,algerisch
NG|Nigeria|Nigeria|M|nga|nigerian,nigerianisch
GH|Ghana|Ghana|M|gha|ghanaian,ghanaisch
KE|Kenya|Kenia|M|ken|kenyan,kenianisch
ET|Ethiopia|Äthiopien|M|eth|ethiopian,äthiopisch
CM|Cameroon|Kamerun|M|cmr|cameroonian,kamerunisch
ZA|South Africa|Südafrika|M|zaf|south african,südafrikanisch
CU|Cuba|Kuba|L|cub|cuban,kubanisch
KP|North Korea|Nordkorea|P|dprk,prk|north korean
HN|Honduras|Honduras|L|hnd|honduran
GT|Guatemala|Guatemala|L|gtm|guatemalan
SV|El Salvador|El Salvador|L|slv|salvadoran
NI|Nicaragua|Nicaragua|L|nic|nicaraguan
DO|Dominican Republic|Dominikanische Republik|L|dom rep|dominican
PY|Paraguay|Paraguay|L|pry|paraguayan
BO|Bolivia|Bolivien|L|bol|bolivian
JM|Jamaica|Jamaika|L|jam|jamaican
TZ|Tanzania|Tansania|M|tza|tanzanian
UG|Uganda|Uganda|M|uga|ugandan
SN|Senegal|Senegal|M|sen|senegalese
RW|Rwanda|Ruanda|M|rwa|rwandan
ZW|Zimbabwe|Simbabwe|M|zwe|zimbabwean
KW|Kuwait|Kuwait|M|kwt|kuwaiti
BH|Bahrain|Bahrain|M|bhr|bahraini
OM|Oman|Oman|M|omn|omani
YE|Yemen|Jemen|M|yem|yemeni
SD|Sudan|Sudan|M|sdn|sudanese
LY|Libya|Libyen|M|lby|libyan
KH|Cambodia|Kambodscha|P|khm|cambodian
MM|Myanmar|Myanmar|P|mmr,burma|burmese
KG|Kyrgyzstan|Kirgisistan|P|kgz|kyrgyz
TJ|Tajikistan|Tadschikistan|P|tjk|tajik
MN|Mongolia|Mongolei|P|mng|mongolian
MC|Monaco|Monaco|x|mco|monegasque
AD|Andorra|Andorra|x|andorra|andorran
`

// regions a form asks for, as the letters of countryTable.
var regionNames = []struct{ rx, letters string }{
	{`\b(eu|european union|europaeische\w* union|eu land|eu staatsangehoerigkeit|eu staatsbuergerschaft|eu passport|eu citizen\w*|eu buerger\w*)\b`, "E"},
	{`\b(eea|ewr|european economic area)\b`, "EA"},
	{`\b(efta)\b`, "AS"},
	{`\b(europe|europa|european countr\w*)\b`, "EASBx"},
	{`\b(emea)\b`, "EASBxM"},
	{`\b(latam|latin america|lateinamerika)\b`, "L"},
	{`\b(americas)\b`, "NL"},
	{`\b(north america|nordamerika)\b`, "N"},
	{`\b(asia|apac|asien)\b`, "P"},
}

// partNames are parts of a region with their countries. Where two of them could hold a country (Central and Western
// Europe), both do, and a list with both stays open.
var partNames = []struct {
	rx    *regexp.Regexp
	codes string
}{
	{regexp.MustCompile(`\b(western europe|west europe|westeuropa|europe west)\b`), "DE AT CH FR BE NL LU GB IE LI MC"},
	{regexp.MustCompile(`\b(central europe|mitteleuropa)\b`), "DE AT CH PL CZ SK HU SI LI"},
	{regexp.MustCompile(`\b(eastern europe|east europe|osteuropa|cee|europe east|central and eastern europe)\b`), "PL CZ SK HU RO BG UA MD EE LV LT RS HR SI BA ME MK AL"},
	{regexp.MustCompile(`\b(southern europe|south europe|suedeuropa)\b`), "IT ES PT GR MT CY HR SI AL"},
	{regexp.MustCompile(`\b(northern europe|nordics?|scandinavia|nordeuropa|skandinavien)\b`), "SE NO DK FI IS"},
	{regexp.MustCompile(`\bbenelux\b`), "BE NL LU"},
	{regexp.MustCompile(`\b(oceania|australasia|anz)\b`), "AU NZ"},
	{regexp.MustCompile(`\b(middle east|naher osten|mena)\b`), "IL LB JO SA AE QA KW BH OM YE IQ IR SY EG"},
	{regexp.MustCompile(`\b(africa|afrika)\b`), "EG MA TN DZ NG GH KE ET CM ZA TZ UG SN RW ZW SD LY"},
}

// area is a country or a region a question names.
type area struct {
	code    string // of a country
	letters string // of a region
	codes   string // of a part of the world: the countries in it
	dach    bool
}

func (a area) holds(c *country) bool {
	switch {
	case c == nil:
		return false
	case a.dach:
		return c.code == "DE" || c.code == "AT" || c.code == "CH"
	case a.code != "":
		return a.code == c.code
	case a.codes != "":
		return strings.Contains(a.codes, c.code)
	}
	return strings.ContainsAny(c.regions, a.letters)
}

var (
	// usRx finds the United States by its capitals: "us" is also a pronoun.
	usRx     = regexp.MustCompile(`\bU\.S\.(A\.)?|\bUSA?\b|\bUnited States\b|\bVereinigte\w* Staaten\b`)
	regionRx = func() []*regexp.Regexp {
		out := make([]*regexp.Regexp, len(regionNames))
		for i, r := range regionNames {
			out[i] = regexp.MustCompile(r.rx)
		}
		return out
	}()
	countryRx = func() *regexp.Regexp {
		var alts []string
		for _, c := range countries {
			for _, n := range c.names {
				if len(n) > 3 || n == "uk" || n == "uae" {
					alts = append(alts, regexp.QuoteMeta(n))
				}
			}
		}
		slices.SortFunc(alts, func(a, b string) int { return len(b) - len(a) })
		return regexp.MustCompile(`\b(` + strings.Join(alts, "|") + `)\b`)
	}()
	dachRx = regexp.MustCompile(`\bdach\b`)
	// adjectiveRx: "German work permit", "österreichischen Arbeitsmarkt".
	adjectiveRx = regexp.MustCompile(`\b(deutsche[nr]?|german|oesterreichische[nr]?|austrian|schweizer\w*|swiss|british|dutch|irish) (arbeitsmarkt|labou?r market|arbeitserlaubnis|work (permit|authori[sz]ation|visa)|residence permit|aufenthalt\w*|working permit)\b`)
)

// countryByName finds a country by one of its names or, with people, by the word for its citizens.
func countryByName(s string, people bool) *country {
	s = strings.TrimPrefix(words(s), "the ")
	if s == "" {
		return nil
	}
	for i := range countries {
		c := &countries[i]
		if slices.Contains(c.names, s) || strings.EqualFold(c.code, s) || people && slices.Contains(c.people, s) {
			return c
		}
	}
	if s == "us" {
		return countryByCode("US")
	}
	return nil
}

func countryByCode(code string) *country {
	for i := range countries {
		if countries[i].code == code {
			return &countries[i]
		}
	}
	return nil
}

// areasIn returns the countries and regions a text names.
func areasIn(raw string) []area {
	var out []area
	add := func(a area) {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	text := words(raw)
	if usRx.MatchString(raw) {
		add(area{code: "US"})
	}
	for _, n := range countryRx.FindAllString(text, -1) {
		if c := countryByName(n, false); c != nil && c.code != "US" {
			add(area{code: c.code})
		}
	}
	for _, m := range adjectiveRx.FindAllStringSubmatch(text, -1) {
		if c := countryByName(strings.TrimRight(m[1], ""), true); c != nil {
			add(area{code: c.code})
		}
	}
	parts := false
	for _, part := range partNames {
		if part.rx.MatchString(text) {
			add(area{codes: part.codes})
			parts = true
		}
	}
	for i, rx := range regionRx {
		if rx.MatchString(text) && (!parts || !strings.Contains(regionNames[i].rx, "europe|europa")) {
			add(area{letters: regionNames[i].letters})
		}
	}
	if dachRx.MatchString(text) {
		add(area{dach: true})
	}
	return out
}

// spot is a town a text names.
type spot struct {
	name  string // normalized
	code  string // country
	place *places.Place
}

// towns are cities outside Germany, Austria and Switzerland that forms ask about.
var towns = func() map[string]string {
	out := map[string]string{}
	for code, names := range map[string]string{
		"GB": "london,manchester,edinburgh,glasgow,birmingham,bristol,leeds,cambridge,oxford,belfast,cardiff,newcastle,liverpool,sheffield,nottingham,reading uk,newbury,leamington spa,keynsham,brighton",
		"IE": "dublin,cork,galway,limerick", "FR": "paris,lyon,toulouse,marseille,bordeaux,nantes,lille,montpellier,grenoble,rennes",
		"NL": "amsterdam,rotterdam,utrecht,eindhoven,the hague,den haag,delft,groningen,harderwijk", "BE": "brussels,antwerp,ghent,leuven,bruessel,tienen",
		"ES": "madrid,barcelona,valencia,malaga,seville,bilbao", "PT": "lisbon,lisboa,porto,braga", "IT": "milan,rome,turin,bologna,milano,roma,torino,florence",
		"PL": "warsaw,krakow,wroclaw,gdansk,poznan,warschau,krakau,lodz", "CZ": "prague,brno,prag", "HU": "budapest", "RO": "bucharest,cluj,cluj napoca,iasi,timisoara", "BG": "sofia,plovdiv,varna",
		"GR": "athens,thessaloniki,athen", "SE": "stockholm,gothenburg,malmo,malmoe", "DK": "copenhagen,aarhus,kopenhagen", "FI": "helsinki,espoo,tampere", "NO": "oslo,bergen,trondheim",
		"EE": "tallinn,tartu", "LV": "riga", "LT": "vilnius,kaunas", "HR": "zagreb", "SI": "ljubljana", "SK": "bratislava", "CY": "limassol,nicosia,paphos", "MT": "valletta",
		"RS": "belgrade,novi sad", "UA": "kyiv,kiev,lviv", "TR": "istanbul,ankara,izmir", "IL": "tel aviv,haifa,jerusalem", "AE": "dubai,abu dhabi",
		"US": "new york,new york city,nyc,san francisco,sf,bay area,san jose,palo alto,mountain view,menlo park,foster city,los angeles,san diego,seattle,austin,dallas,houston,denver,boulder,chicago,boston,atlanta,miami,tampa,washington dc,arlington,philadelphia,portland,salt lake city,raleigh,pittsburgh,detroit,minneapolis,phoenix,cambridge ma,charlottesville,nashville",
		"CA": "toronto,vancouver,montreal,ottawa,calgary,edmonton,waterloo", "MX": "mexico city,guadalajara,monterrey", "BR": "sao paulo,rio de janeiro", "AR": "buenos aires", "CL": "santiago,santiago de chile", "CO": "bogota,medellin", "PE": "lima",
		"IN": "bangalore,bengaluru,hyderabad,pune,mumbai,delhi,new delhi,chennai,gurgaon,noida", "SG": "singapore city", "JP": "tokyo,osaka", "KR": "seoul", "CN": "beijing,shanghai,shenzhen", "HK": "kowloon",
		"AU": "sydney,melbourne,brisbane,perth", "NZ": "auckland,wellington", "ZA": "cape town,johannesburg", "PH": "manila", "MY": "kuala lumpur", "TH": "bangkok", "ID": "jakarta", "VN": "hanoi,ho chi minh city", "EG": "cairo", "NG": "lagos", "KE": "nairobi",
	} {
		for n := range strings.SplitSeq(names, ",") {
			out[words(n)] = code
		}
	}
	return out
}()

const maxTownWords = 4

// capitalized reports whether a text writes the name with a capital.
func capitalized(raw, name string) bool {
	first, _, _ := strings.Cut(name, " ")
	return strings.Contains(raw, strings.ToUpper(first[:1])+first[1:]) || strings.Contains(raw, strings.ToUpper(first))
}

// spotsIn returns the towns a text names. In a sentence a place counts only when it is written with a capital and is
// not tiny: many small places are called like ordinary words.
func spotsIn(raw string, sentence bool) []spot {
	var out []spot
	add := func(s spot) {
		if !slices.ContainsFunc(out, func(o spot) bool { return o.name == s.name }) {
			out = append(out, s)
		}
	}
	ws := strings.Fields(words(raw))
	for i := 0; i < len(ws); {
		n := min(maxTownWords, len(ws)-i)
		for ; n > 0; n-- {
			name := strings.Join(ws[i:i+n], " ")
			if code, ok := towns[name]; ok && (!sentence || capitalized(raw, name)) {
				add(spot{name: name, code: code})
				break
			}
		}
		i += max(n, 1)
	}
	for _, found := range places.In(raw) {
		p := found[0]
		if sentence && (p.Population < 20_000 || !strings.Contains(raw, p.Name) && !strings.Contains(raw, p.English)) {
			continue
		}
		if _, foreign := towns[words(p.Name)]; foreign {
			continue
		}
		add(spot{name: words(p.Name), code: p.Country, place: &p})
	}
	return out
}

// near says whether two towns are the same, in reach of a daily commute, or too far for one.
type near int

const (
	unknownReach near = iota
	sameTown
	commutable
	tooFar
)

// Straight-line distances in kilometers that count as a daily commute and as too far for one; between them only the
// user knows.
const (
	commuteKm = 40
	farKm     = 100
)

func reach(a, b spot) near {
	switch {
	case a.name == "" || b.name == "":
		return unknownReach
	case a.name == b.name && a.code == b.code:
		return sameTown
	case a.place != nil && b.place != nil:
		if a.place.ID == b.place.ID {
			return sameTown
		}
		switch d := places.Distance(*a.place, *b.place); {
		case d <= commuteKm:
			return commutable
		case d >= farKm:
			return tooFar
		}
		return unknownReach
	case a.code != b.code && a.place == nil != (b.place == nil):
		return tooFar // one in Germany, Austria or Switzerland, the other a city abroad
	case a.code != b.code:
		return tooFar
	}
	return unknownReach
}
