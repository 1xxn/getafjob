package discovery

import (
	"regexp"
	"strings"
)

// Region (ADR 0038, #689): company sources keep jobs in Germany, Austria and Switzerland and remote jobs open to
// them. A location is out of the region only when it names a place elsewhere and nothing in the region; a place the
// lists do not know is kept, because a missed job costs more than a stored one.

var (
	// dachPlace names the region: countries and the larger cities.
	dachPlace = regexp.MustCompile(`\b(germany|deutschland|austria|osterreich|oesterreich|switzerland|schweiz|suisse|` +
		`svizzera|dach|deu|aut|che|berlin|hamburg|munich|munchen|muenchen|cologne|koln|koeln|frankfurt|stuttgart|` +
		`dusseldorf|duesseldorf|leipzig|dresden|hannover|hanover|nuremberg|nurnberg|nuernberg|karlsruhe|bonn|potsdam|` +
		`essen|dortmund|mannheim|heidelberg|freiburg|aachen|bremen|munster|muenster|augsburg|regensburg|ingolstadt|` +
		`wolfsburg|walldorf|darmstadt|wiesbaden|mainz|kiel|rostock|jena|erlangen|ulm|vienna|wien|graz|linz|salzburg|` +
		`innsbruck|klagenfurt|zurich|zuerich|geneva|geneve|genf|basel|bern|berne|lausanne|lugano|zug|winterthur|` +
		`luzern|lucerne|st gallen)\b`)
	// dachCode is a country code of the region standing alone ("Remote - AT", "Basel (CH)").
	dachCode = regexp.MustCompile(`(^|[,;(/|-])\s*(de|at|ch)\s*($|[,;)/|-])`)
	// openTo are the regions of a remote job that include the region. "Anywhere" is not one: "Ukraine Anywhere" or
	// "Anywhere in the US" name the country, and a bare "Remote - Anywhere" names no place elsewhere.
	openTo = regexp.MustCompile(`\b(europe|european|emea|eu|eea|cet|cest|worldwide|global|international|world)\b`)
	// elsewhere names places outside the region: countries, continents, US states and the larger cities.
	elsewhere = regexp.MustCompile(`\b(usa|us|u s|united states|america|americas|north america|latin america|latam|` +
		`apac|asia|africa|oceania|middle east|canada|mexico|brazil|argentina|chile|colombia|peru|uk|united kingdom|` +
		`great britain|england|scotland|wales|ireland|france|spain|portugal|italy|netherlands|belgium|luxembourg|` +
		`denmark|sweden|norway|finland|iceland|poland|czech republic|czechia|slovakia|hungary|romania|bulgaria|greece|` +
		`croatia|slovenia|serbia|ukraine|estonia|latvia|lithuania|turkey|israel|india|pakistan|china|hong kong|taiwan|` +
		`japan|korea|singapore|australia|new zealand|philippines|vietnam|indonesia|malaysia|thailand|uae|dubai|` +
		`saudi arabia|egypt|nigeria|kenya|south africa|united arab emirates|abu dhabi|qatar|doha|kuwait|bahrain|oman|` +
		`jordan|lebanon|riyadh|jeddah|morocco|tunisia|ghana|rwanda|ethiopia|cairo|lagos|nairobi|cape town|johannesburg|` +
		`russia|belarus|moldova|albania|north macedonia|bosnia|montenegro|kosovo|malta|cyprus|armenia|azerbaijan|` +
		`kazakhstan|uzbekistan|bangladesh|sri lanka|nepal|cambodia|uruguay|paraguay|bolivia|ecuador|venezuela|` +
		`costa rica|panama|guatemala|puerto rico|dominican republic|vereinigte staaten|vereinigtes konigreich|grossbritannien|` +
		`frankreich|spanien|italien|niederlande|belgien|danemark|schweden|norwegen|finnland|polen|tschechien|ungarn|` +
		`rumanien|kroatien|griechenland|irland|turkei|indien|kanada|brasilien|mexiko|london|paris|amsterdam|dublin|` +
		`madrid|barcelona|lisbon|warsaw|krakow|wroclaw|prague|budapest|bucharest|sofia|athens|stockholm|copenhagen|` +
		`oslo|helsinki|milan|rome|brussels|tallinn|riga|vilnius|kyiv|istanbul|tel aviv|new york|nyc|san francisco|` +
		`bay area|silicon valley|seattle|austin|boston|chicago|los angeles|denver|atlanta|miami|toronto|vancouver|` +
		`montreal|bangalore|bengaluru|hyderabad|pune|mumbai|delhi|chennai|tokyo|seoul|shanghai|beijing|sydney|` +
		`melbourne|sao paulo|manchester|edinburgh|glasgow|cambridge|oxford|bristol|belfast|cork|lyon|toulouse|` +
		`valencia|porto|rotterdam|eindhoven|the hague|utrecht|antwerp|gothenburg|malmo|aarhus|gdansk|poznan|brno|cluj|` +
		`belgrade|zagreb|ljubljana|bratislava|lviv|haifa|mexico city|guadalajara|bogota|medellin|buenos aires|` +
		`santiago|lima|montevideo|ottawa|calgary|edmonton|halifax|waterloo|bellevue|redmond|mountain view|palo alto|` +
		`menlo park|sunnyvale|san jose|san mateo|santa clara|cupertino|oakland|san diego|irvine|sacramento|portland|` +
		`phoenix|dallas|houston|raleigh|durham|cary|pittsburgh|philadelphia|arlington|reston|detroit|minneapolis|` +
		`salt lake city|nashville|columbus|indianapolis|st louis|kansas city|brooklyn|jersey city|princeton|` +
		`ann arbor|boulder|gurgaon|gurugram|noida|kolkata|ahmedabad|manila|jakarta|kuala lumpur|bangkok|ho chi minh|` +
		`hanoi|shenzhen|hangzhou|guangzhou|osaka|taipei|perth|brisbane|adelaide|auckland|wellington|alabama|alaska|arizona|arkansas|california|colorado|connecticut|delaware|florida|georgia|` +
		`hawaii|idaho|illinois|indiana|iowa|kansas|kentucky|louisiana|maine|maryland|massachusetts|michigan|` +
		`minnesota|mississippi|missouri|montana|nebraska|nevada|new hampshire|new jersey|new mexico|north carolina|` +
		`north dakota|ohio|oklahoma|oregon|pennsylvania|rhode island|south carolina|south dakota|tennessee|texas|` +
		`utah|vermont|virginia|washington|wisconsin|wyoming|ontario|quebec|british columbia|alberta)\b`)
	// stateCode is a US state or Canadian province after a city ("Austin, TX", "Toronto, ON").
	stateCode = regexp.MustCompile(`,\s*(AL|AK|AZ|AR|CA|CO|CT|DE|FL|GA|HI|ID|IL|IN|IA|KS|KY|LA|ME|MD|MA|MI|MN|MS|MO|` +
		`MT|NE|NV|NH|NJ|NM|NY|NC|ND|OH|OK|OR|PA|RI|SC|SD|TN|TX|UT|VT|VA|WA|WV|WI|WY|DC|ON|BC|QC|AB)\b`)
	nonPlace = regexp.MustCompile(`[^a-z0-9,;()/|-]+`)
)

// InDACH reports whether a posting is in Germany, Austria or Switzerland, or remote and open to them: remote
// without a region, or for Europe, EMEA or the world. "Remote - US" or "London, UK" is not; a location no list
// knows is.
func InDACH(p Posting) bool {
	loc := strings.TrimSpace(nonPlace.ReplaceAllString(Fold(p.Location), " "))
	if loc == "" || dachPlace.MatchString(loc) {
		return true
	}
	if dachCode.MatchString(loc) && !otherState(p.Location) {
		return true // among other US states "DE" is Delaware ("Atlanta, GA; Wilmington, DE")
	}
	remote := p.Workplace == WorkplaceRemote || strings.Contains(loc, "remote") || strings.Contains(loc, "anywhere")
	if remote && openTo.MatchString(loc) {
		return true // "Remote (US or EMEA)"
	}
	return !elsewhere.MatchString(loc) && !stateCode.MatchString(p.Location)
}

// InScope reports whether a company source keeps a posting: an IT job in the region (ADR 0038).
func InScope(p Posting) bool { return IsITJob(p) && InDACH(p) }

// otherState reports a US state or Canadian province code other than DE in a raw location.
func otherState(raw string) bool {
	for _, m := range stateCode.FindAllStringSubmatch(raw, -1) {
		if m[1] != "DE" {
			return true
		}
	}
	return false
}
