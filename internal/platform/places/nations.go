package places

import (
	"regexp"
	"slices"
	"strings"
)

// Forms name countries, regions and cities in questions, options and job locations. A place is read as a set of
// ISO country codes, so "Berlin", "Deutschland" and "DE" are the same and "EMEA" contains them.

// nation is a country with the names forms use, its people and its larger cities, all normalized.
type nation struct {
	code   string
	names  string // names and spellings, separated by "|"
	people string // citizens and the adjective
	cities string
}

// nations are the countries that forms in the crawled region ask about.
var nations = []nation{
	{"DE", "germany|deutschland|allemagne|alemania|duitsland|bundesrepublik deutschland|deu", "german|deutsch|deutsche|deutscher", "berlin|hamburg|munich|muenchen|cologne|koeln|frankfurt|frankfurt am main|stuttgart|duesseldorf|dusseldorf|leipzig|dresden|hannover|hanover|nuremberg|nuernberg|karlsruhe|bonn|mannheim|heidelberg|freiburg|dortmund|aachen|bremen|potsdam|chemnitz|muenster|regensburg|darmstadt|mainz|wiesbaden|kassel|walldorf|" +
		"nrw|nordrhein westfalen|north rhine westphalia|bayern|bavaria|baden wuerttemberg|hessen|sachsen|saxony|niedersachsen|lower saxony|rheinland pfalz|brandenburg|thueringen|schleswig holstein"},
	{"AT", "austria|oesterreich|autriche|aut", "austrian|oesterreichisch|oesterreichischer|oesterreichische|oesterreichischen", "vienna|wien|graz|linz|salzburg|innsbruck|tirol|tyrol|steiermark|styria|vorarlberg"},
	{"CH", "switzerland|schweiz|suisse|svizzera|che", "swiss|schweizer|schweizerisch", "zurich|zuerich|geneva|genf|geneve|basel|bern|berne|lausanne|lugano|zug|winterthur|lucerne|luzern|st gallen"},
	{"LI", "liechtenstein", "", "vaduz"},
	{"FR", "france|frankreich", "french|franzoesisch", "paris|lyon|marseille|toulouse|lille|bordeaux|nantes|strasbourg|montpellier|grenoble|puteaux"},
	{"NL", "netherlands|the netherlands|niederlande|nederland|holland", "dutch|niederlaendisch", "amsterdam|rotterdam|utrecht|the hague|den haag|eindhoven|hoofddorp|delft|groningen"},
	{"BE", "belgium|belgien|belgie|belgique", "belgian|belgisch", "brussels|bruessel|ghent|gent|antwerp|antwerpen|leuven|diegem"},
	{"LU", "luxembourg|luxemburg", "", ""},
	{"ES", "spain|spanien|espana", "spanish|spanisch", "barcelona|madrid|valencia|malaga|sevilla|seville|bilbao"},
	{"PT", "portugal", "portuguese|portugiesisch", "lisbon|lisboa|lissabon|porto|braga"},
	{"IT", "italy|italien|italia", "italian|italienisch", "milan|milano|mailand|rome|roma|turin|torino|bologna|pisa"},
	{"IE", "ireland|irland|republic of ireland", "irish|irisch", "dublin|cork|galway|limerick|shannon"},
	{"DK", "denmark|daenemark|danmark", "danish|daenisch", "copenhagen|kopenhagen|koebenhavn|kobenhavn|aarhus"},
	{"SE", "sweden|schweden|sverige", "swedish|schwedisch", "stockholm|gothenburg|goeteborg|malmo|malmoe|uppsala"},
	{"NO", "norway|norwegen|norge", "norwegian|norwegisch", "oslo|bergen|trondheim|stavanger"},
	{"FI", "finland|finnland|suomi", "finnish|finnisch", "helsinki|espoo|tampere|turku|oulu"},
	{"IS", "iceland", "icelandic", "reykjavik"},
	{"PL", "poland|polen|polska", "polish|polnisch", "warsaw|warschau|warszawa|krakow|krakau|wroclaw|breslau|gdansk|danzig|poznan|lodz|katowice"},
	{"CZ", "czech republic|czechia|tschechien|tschechische republik", "czech|tschechisch", "prague|prag|praha|brno"},
	{"SK", "slovakia|slowakei", "slovak|slowakisch", "bratislava|kosice"},
	{"HU", "hungary|ungarn", "hungarian|ungarisch", "budapest|debrecen"},
	{"RO", "romania|rumaenien", "romanian|rumaenisch", "bucharest|bucarest|bukarest|cluj|cluj napoca|brasov|iasi|timisoara"},
	{"BG", "bulgaria|bulgarien", "bulgarian|bulgarisch", "sofia|plovdiv|varna"},
	{"GR", "greece|griechenland", "greek|griechisch", "athens|athen|thessaloniki"},
	{"HR", "croatia|kroatien", "croatian|kroatisch", "zagreb|rijeka"},
	{"SI", "slovenia|slowenien", "slovenian|slowenisch", "ljubljana"},
	{"EE", "estonia|estland", "estonian|estnisch", "tallinn|tartu"},
	{"LV", "latvia|lettland", "latvian|lettisch", "riga"},
	{"LT", "lithuania|litauen", "lithuanian|litauisch", "vilnius|kaunas"},
	{"MT", "malta", "maltese", "valletta"},
	{"CY", "cyprus|zypern", "cypriot|zyprisch", "limassol|nicosia|paphos"},
	{"GB", "united kingdom|uk|u k|great britain|britain|england|scotland|wales|northern ireland|vereinigtes koenigreich|grossbritannien", "british|britisch", "london|manchester|edinburgh|glasgow|cambridge|oxford|bristol|leeds|birmingham|belfast|newcastle|cardiff|liverpool"},
	{"US", "united states|united states of america|usa|u s|u s a|vereinigte staaten|vereinigte staaten von amerika|amerika", "american|amerikanisch",
		"new york|new york city|nyc|san francisco|bay area|sf bay area|silicon valley|seattle|austin|boston|chicago|los angeles|denver|atlanta|miami|san diego|san jose|palo alto|mountain view|menlo park|sunnyvale|redwood city|foster city|torrance|houston|dallas|san antonio|philadelphia|phoenix|portland|washington dc|washington d c|raleigh|charlotte|ann arbor|minneapolis|tampa|pittsburgh|nashville|west coast|east coast|california|texas|florida|massachusetts|pennsylvania|virginia|maryland|illinois|colorado|north carolina|oregon|ohio|michigan|minnesota|iowa|arizona|new jersey"},
	{"CA", "canada|kanada", "canadian|kanadisch", "toronto|vancouver|montreal|ottawa|calgary|edmonton|waterloo|ontario|quebec|british columbia|alberta"},
	{"MX", "mexico|mexiko", "mexican", "mexico city|ciudad de mexico|guadalajara|monterrey"},
	{"BR", "brazil|brasilien|brasil", "brazilian|brasilianisch", "sao paulo|rio de janeiro|brasilia"},
	{"AR", "argentina|argentinien", "argentinian", "buenos aires"},
	{"CL", "chile", "chilean", ""},
	{"CO", "colombia|kolumbien", "colombian", "bogota|medellin"},
	{"PE", "peru", "peruvian", "lima"},
	{"CR", "costa rica", "", ""},
	{"RS", "serbia|serbien", "serbian|serbisch", "belgrade|belgrad|novi sad"},
	{"BA", "bosnia|bosnia and herzegovina|bosnien|bosnien und herzegowina", "bosnian", "sarajevo"},
	{"ME", "montenegro", "", "podgorica"},
	{"AL", "albania|albanien", "albanian", "tirana|tirane"},
	{"MK", "north macedonia|nordmazedonien", "", "skopje"},
	{"UA", "ukraine", "ukrainian|ukrainisch", "kyiv|kiev|lviv"},
	{"MD", "moldova|moldau", "", "chisinau"},
	{"BY", "belarus", "", "minsk"},
	{"RU", "russia|russland", "russian|russisch", "moscow|moskau"},
	{"TR", "turkey|tuerkei|tuerkiye", "turkish|tuerkisch", "istanbul|ankara|izmir"},
	{"GE", "", "georgian", "tbilisi"}, // the name alone may be the US state
	{"AM", "armenia|armenien", "armenian", "yerevan"},
	{"KZ", "kazakhstan|kasachstan", "", "almaty|astana"},
	{"IL", "israel", "israeli", "tel aviv|haifa|jerusalem"},
	{"AE", "united arab emirates|uae|vereinigte arabische emirate", "", "dubai|abu dhabi"},
	{"SA", "saudi arabia|saudi arabien", "", "riyadh|jeddah"},
	{"EG", "egypt|aegypten", "egyptian", "cairo|kairo"},
	{"MA", "morocco|marokko", "", "casablanca|rabat"},
	{"ZA", "south africa|suedafrika", "", "cape town|johannesburg"},
	{"NG", "nigeria", "", "lagos"},
	{"KE", "kenya|kenia", "", "nairobi"},
	{"ET", "ethiopia|aethiopien", "", "addis ababa"},
	{"IN", "india|indien", "indian|indisch", "bangalore|bengaluru|hyderabad|pune|mumbai|delhi|new delhi|chennai|gurgaon|gurugram|noida"},
	{"PK", "pakistan", "", "karachi|lahore"},
	{"CN", "china", "chinese|chinesisch", "shanghai|beijing|shenzhen"},
	{"HK", "hong kong", "", ""},
	{"TW", "taiwan", "", "taipei|taipei city"},
	{"JP", "japan", "japanese|japanisch", "tokyo|tokio|osaka"},
	{"KR", "south korea|korea|suedkorea", "korean", "seoul"},
	{"SG", "singapore|singapur", "", ""},
	{"MY", "malaysia", "", "kuala lumpur"},
	{"ID", "indonesia|indonesien", "", "jakarta"},
	{"PH", "philippines|philippinen", "", "manila"},
	{"VN", "vietnam", "", "hanoi|ho chi minh city"},
	{"TH", "thailand", "", "bangkok"},
	{"AU", "australia|australien", "australian|australisch", "sydney|melbourne|brisbane|perth"},
	{"NZ", "new zealand|neuseeland|nz", "", "auckland|wellington"},
}

var (
	eu = []string{"DE", "AT", "FR", "NL", "BE", "LU", "ES", "PT", "IT", "IE", "DK", "SE", "FI", "PL", "CZ", "SK", "HU", "RO", "BG",
		"GR", "HR", "SI", "EE", "LV", "LT", "MT", "CY"}
	// FreeMovement is where a citizen of the EU may work: the EEA and Switzerland. "EU" in the profile means this.
	FreeMovement = append(slices.Clone(eu), "IS", "NO", "LI", "CH")
	europe       = append(slices.Clone(FreeMovement), "GB", "RS", "BA", "ME", "AL", "MK", "UA", "MD", "BY")
	africaMiddle = []string{"TR", "IL", "AE", "SA", "EG", "MA", "ZA", "NG", "KE", "ET"}
	latam        = []string{"MX", "BR", "AR", "CL", "CO", "PE", "CR"}
	northAmerica = []string{"US", "CA"}
	apac         = []string{"IN", "PK", "CN", "HK", "TW", "JP", "KR", "SG", "MY", "ID", "PH", "VN", "TH", "AU", "NZ"}
)

// regions are the groups of countries forms name.
var regions = map[string][]string{
	"eu": eu, "european union": eu, "europaeische union": eu, "europaeischen union": eu, "eea": FreeMovement, "ewr": FreeMovement,
	"eu eea": FreeMovement, "efta": {"IS", "NO", "LI", "CH"}, "dach": {"DE", "AT", "CH"}, "dach region": {"DE", "AT", "CH"},
	"europe": europe, "europa": europe, "european region": europe, "emea": append(slices.Clone(europe), africaMiddle...),
	"latam": latam, "latin america": latam, "lateinamerika": latam, "south america": {"BR", "AR", "CL", "CO", "PE"},
	"noram": northAmerica, "north america": northAmerica, "nordamerika": northAmerica, "amer": append(slices.Clone(northAmerica), latam...),
	"americas": append(slices.Clone(northAmerica), latam...), "apac": apac, "asia": apac, "nordics": {"DK", "SE", "NO", "FI", "IS"},
	"benelux": {"BE", "NL", "LU"},
}

// Area is what a text names: a country, a city of it or a region.
type Area struct {
	Name      string // normalized, as written
	Countries []string
	City      bool
}

// gazetteer finds the places by their normalized name.
var gazetteer = func() map[string]Area {
	g := map[string]Area{}
	for _, n := range nations {
		for _, name := range splitNames(n.names) {
			g[name] = Area{Name: name, Countries: []string{n.code}}
		}
		for _, c := range splitNames(n.cities) {
			g[c] = Area{Name: c, Countries: []string{n.code}, City: true}
		}
	}
	for name, codes := range regions {
		g[name] = Area{Name: name, Countries: codes}
	}
	return g
}()

func splitNames(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "|")
}

const maxPlaceWords = 5

// codeRx finds country codes, which only count in capitals: "US" is a country, "us" is not.
var codeRx = regexp.MustCompile(`\b(USA?|U\.S\.(?:A\.?)?|UK|U\.K\.?|GB|EU)(?:[^A-Za-z0-9]|$)`)

// Job locations also have codes behind a place or alone ("Berlin, DE", "DE_Ulm", "CH-Bronschhofen"), and US states that
// look the same.
var (
	placeCodeRx = regexp.MustCompile(`(?:^|[,(\-_/ ])(DE|AT|CH|FR|NL|BE|LU|ES|PT|IT|IE|DK|SE|NO|FI|PL|CZ|SK|HU|RO|BG|GR|HR|SI|EE|LV|LT|MT|GB|BR|MX|TW|NZ|AU|JP|SG)(?:$|[),;\-_/ ])`)
	stateRx     = regexp.MustCompile(`(?:,\s*|\bRemote[ ,-]+)(AL|AK|AZ|AR|CA|CO|CT|FL|GA|HI|ID|IL|IN|IA|KS|KY|LA|ME|MD|MA|MI|MN|MS|MO|MT|NE|NV|NH|NJ|NM|NY|NC|ND|OH|OK|OR|PA|RI|SC|SD|TN|TX|UT|VT|VA|WA|WV|WI|WY|DC)\b|\b(NYC|SF|NY)\b`)
	// stateNames leaves out Georgia, which is a country too.
	stateNames = regexp.MustCompile(`\b(Alabama|Alaska|Arizona|Arkansas|California|Colorado|Connecticut|Delaware|Florida|Hawaii|Idaho|Illinois|Indiana|Iowa|Kansas|Kentucky|Louisiana|Maine|Maryland|Massachusetts|Michigan|Minnesota|Mississippi|Missouri|Montana|Nebraska|Nevada|New Hampshire|New Jersey|New Mexico|New York|North Carolina|North Dakota|Ohio|Oklahoma|Oregon|Pennsylvania|Rhode Island|South Carolina|South Dakota|Tennessee|Texas|Utah|Vermont|Virginia|Washington|Wisconsin|Wyoming)\b`)
)

// AreasIn returns the countries, regions and known cities a text names, in order and without repeats.
func AreasIn(text string) []Area {
	var out []Area
	add := func(p Area) {
		if !slices.ContainsFunc(out, func(o Area) bool { return o.Name == p.Name }) {
			out = append(out, p)
		}
	}
	for _, m := range codeRx.FindAllStringSubmatch(text, -1) {
		switch strings.ReplaceAll(m[1], ".", "") {
		case "EU":
			add(Area{Name: "eu", Countries: eu})
		case "UK", "GB":
			add(Area{Name: "uk", Countries: []string{"GB"}})
		default:
			add(Area{Name: "us", Countries: []string{"US"}})
		}
	}
	words := strings.Fields(key(text))
	for i := 0; i < len(words); {
		n := min(maxPlaceWords, len(words)-i)
		for ; n > 0; n-- {
			name := strings.Join(words[i:i+n], " ")
			if p, ok := gazetteer[name]; ok && name != "eu" && name != "u s" && name != "uk" && name != "u k" {
				add(p)
				break
			}
		}
		i += max(n, 1)
	}
	return out
}

// JobAreas reads a job location ("Berlin, Germany; Remote - US"), whose parts are places and little else.
func JobAreas(location string) []Area {
	var out []Area
	for part := range strings.FieldsFuncSeq(location, func(r rune) bool { return r == ';' || r == '|' }) {
		found := AreasIn(part)
		if m := stateRx.FindStringSubmatch(part); m != nil && !slices.ContainsFunc(found, func(p Area) bool { return p.Countries[0] == m[1] }) {
			found = []Area{{Name: key(part), Countries: []string{"US"}, City: true}} // "Cambridge, MA"
		}
		if len(found) == 0 && stateNames.MatchString(part) {
			found = []Area{{Name: key(part), Countries: []string{"US"}, City: true}}
		}
		if len(found) == 0 {
			if ps := In(part); len(ps) > 0 { // smaller towns in Germany, Austria and Switzerland
				found = []Area{{Name: key(ps[0][0].Name), Countries: []string{ps[0][0].Country}, City: true}}
			}
		}
		if m := placeCodeRx.FindStringSubmatch(part); m != nil && (m[1] != "MT" || !stateRx.MatchString(part)) && (len(found) == 0 || found[0].City) {
			found = []Area{{Name: key(part), Countries: []string{m[1]}, City: true}} // the code is more certain than the name
		}
		out = append(out, found...)
	}
	return out
}

// SameCity reports whether two names mean the same city ("Munich", "München").
func SameCity(a, b string) bool {
	if na := key(a); na == "" || na == key(b) {
		return na != ""
	}
	pa, pb := Lookup(a), Lookup(b)
	return len(pa) > 0 && len(pb) > 0 && pa[0].ID == pb[0].ID
}

// CountryCode returns the ISO code of a country as a user or a form writes it, "" if it is none.
func CountryCode(name string) string {
	n := key(name)
	if len(n) == 2 {
		up := strings.ToUpper(n)
		if up == "UK" {
			up = "GB"
		}
		if slices.ContainsFunc(nations, func(x nation) bool { return x.code == up }) {
			return up
		}
	}
	if p, ok := gazetteer[n]; ok && !p.City && len(p.Countries) == 1 {
		return p.Countries[0]
	}
	for _, x := range nations {
		if slices.Contains(splitNames(x.people), n) {
			return x.code
		}
	}
	return allCountries()[n]
}

// Names are what a country and its people are called, normalized; the people's adjective comes first.
func Names(code string) (names, people []string) {
	for _, n := range nations {
		if n.code == code {
			return splitNames(n.names), splitNames(n.people)
		}
	}
	return nil, nil
}

// RegionsOf are the regions a country lies in, smallest first, for lists that offer only regions.
func RegionsOf(code string) []string {
	var out []string
	for _, r := range []string{"dach", "nordics", "benelux", "eu", "european union", "eea", "europe", "noram", "north america", "latam", "latin america",
		"apac", "asia", "americas", "emea"} {
		if slices.Contains(regions[r], code) {
			out = append(out, r)
		}
	}
	return out
}

// Permitted are the countries of a permit to work: country names, or "EU", which includes the EEA and Switzerland.
func Permitted(permit []string) []string {
	var out []string
	for _, entry := range permit {
		if strings.EqualFold(strings.TrimSpace(entry), "EU") {
			out = append(out, FreeMovement...)
		} else if c := CountryCode(entry); c != "" {
			out = append(out, c)
		} else if areas := AreasIn(entry); len(areas) > 0 {
			out = append(out, areas[0].Countries...)
		}
	}
	return out
}

// Allowed reports whether a permit includes a country.
func Allowed(permit []string, code string) bool { return slices.Contains(Permitted(permit), code) }

// InEU reports a member state of the European Union.
func InEU(code string) bool { return slices.Contains(eu, code) }
