package cvimport

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Sections of a CV.
const (
	secSummary      = "summary"
	secExperience   = "experience"
	secProjects     = "projects"
	secEducation    = "education"
	secSkills       = "skills"
	secLanguages    = "languages"
	secCertificates = "certificates"
	secContact      = "contact"
	secOther        = "other" // ends the sections above; its lines are not read
)

// sections are the usual headings in English and German, in lower case, words only.
var sections = index(map[string]string{
	secSummary: `summary|professional summary|career summary|executive summary|profile|professional profile|personal profile|profil|about me|about|
		über mich|kurzprofil|zusammenfassung|persönliches profil|personal statement|objective|career objective|introduction|ziel|berufsziel|qualifikationsprofil|wer ich bin`,
	secExperience: `experience|work experience|professional experience|relevant experience|work history|employment|employment history|career history|career|work|positions|
		professional background|professional career|appointments|academic appointments|research experience|industry experience|internships|internship|berufserfahrung|erfahrung|erfahrungen|
		berufliche erfahrung|berufliche erfahrungen|praktische erfahrung|praktische erfahrungen|werdegang|beruflicher werdegang|berufspraxis|berufstätigkeit|berufliche tätigkeit|berufliche tätigkeiten|
		berufliche stationen|stationen|beruflicher hintergrund|berufsweg|beruf|arbeitserfahrung|praxiserfahrung|praktika|praktikum|nebentätigkeiten|nebentätigkeit|nebenjobs|werkstudententätigkeit|
		tätigkeiten|berufslaufbahn|karriere|professional activities|employment before freelancing|anstellungen|festanstellungen`,
	secProjects: `projects|selected projects|key projects|project history|project experience|client projects|project list|projekte|ausgewählte projekte|projekthistorie|
		projekterfahrung|projekterfahrungen|projektliste|projektübersicht|referenzprojekte|kundenprojekte|projektreferenzen|personal projects|side projects|eigene projekte|private projekte|open source`,
	secEducation: `education|education and training|academic background|academic education|studies|qualifications|academic qualifications|schooling|ausbildung|aus und weiterbildung|
		studium|studium und schule|studium und ausbildung|ausbildung und studium|schule und studium|schule und ausbildung|bildung|bildungsweg|schulbildung|schulische ausbildung|schulausbildung|berufsausbildung|
		schul und berufsausbildung|schul und berufsbildung|schulbildung und ausbildung|akademische ausbildung|akademischer werdegang|hochschulbildung|hochschulausbildung|allgemeine und berufliche bildung|
		akademische laufbahn|schulischer werdegang|ausbildung und schule|schule|beruflicher bildungsweg|universitäre ausbildung`,
	secSkills: `skills|technical skills|key skills|core skills|hard skills|skills and tools|skills and technologies|technical expertise|expertise|core competencies|competencies|areas of expertise|
		technologies|technology|methods|methodologies|methoden|methodik|methodenkenntnisse|tech stack|technology stack|tools|toolbox|tools and technologies|technologies and tools|computer skills|it skills|digital skills|software|programming|programming languages|
		technical proficiencies|technical knowledge|kenntnisse|fähigkeiten|kenntnisse und fähigkeiten|fähigkeiten und kenntnisse|it kenntnisse|edv kenntnisse|edv|computerkenntnisse|fachkenntnisse|fachliche kenntnisse|
		fachliche kompetenzen|fachkompetenzen|technische kenntnisse|technische fähigkeiten|technische kompetenzen|technologien|technologien und tools|tools und technologien|werkzeuge|technischer stack|
		kompetenzen|kernkompetenzen|schwerpunkte|technische schwerpunkte|digitale kompetenzen|persönliche fähigkeiten|personal skills|programmierkenntnisse|softwarekenntnisse|methoden und werkzeuge|
		weitere kenntnisse|besondere kenntnisse|sonstige kenntnisse|zusatzqualifikationen|skills und tools|qualifikationen|know how|programmiersprachen|soft skills|persönliche stärken|stärken`,
	secLanguages: `languages|language skills|language|spoken languages|languages known|known languages|sprachen|sprachkenntnisse|fremdsprachen|fremdsprachenkenntnisse|sprachliche fähigkeiten|sprache`,
	secCertificates: `certifications|certification|certificates|certificates and courses|certifications and courses|licenses and certifications|licenses certifications|courses|training|trainings|
		professional development|courses and certifications|certifications and training|zertifikate|zertifizierungen|zertifikate und weiterbildungen|weiterbildung|weiterbildungen|fortbildung|fortbildungen|
		fort und weiterbildung|weiterbildungen und zertifikate|weiterbildung und zertifikate|kurse|schulungen|seminare|lehrgänge|zertifikate und kurse|zertifikate und schulungen|berufliche weiterbildung|fort und weiterbildungen`,
	secContact: `contact|contact details|contact information|personal details|personal information|personal data|details|kontakt|kontaktdaten|persönliche daten|persönliche angaben|persönliches|
		angaben zur person|zur person|persönliche informationen|anschrift und kontakt|address|adresse|bio`,
	secOther: `awards|honors|honours|awards and honors|honors and awards|grants|grants and awards|achievements|publications|selected publications|patents|talks|presentations|conferences|interests|
		research interests|hobbies|hobbies and interests|interests and hobbies|activities|volunteering|volunteer experience|volunteer work|references|referees|teaching|teaching experience|memberships|links|social|
		driving licence|driving license|extracurricular activities|leadership|additional information|miscellaneous|personal interests|auszeichnungen|preise|stipendien|stipendien und preise|publikationen|
		veröffentlichungen|vorträge|vorträge und veröffentlichungen|patente|interessen|hobbys|hobbies und interessen|hobbys und interessen|interessen und hobbys|freizeit|ehrenamt|ehrenamtliche tätigkeiten|
		ehrenamtliches engagement|engagement|gesellschaftliches engagement|soziales engagement|referenzen|führerschein|sonstiges|mitgliedschaften|lehre|lehrerfahrung|wehrdienst|zivildienst|wehrdienst und zivildienst|
		wehr und zivildienst|anlagen|weiteres|weitere angaben|weitere informationen|zusätzliche informationen|persönliche interessen|verfügbarkeit|availability|außerschulisches engagement|social media|profile links`,
})

// sectionStems name a section when a heading has them among other words ("Fachliche Kenntnisse und Tools").
var sectionStems = []struct {
	rx  *regexp.Regexp
	sec string
}{
	{regexp.MustCompile(`publi|veröffentl|vortr|talks|award|auszeich|hobb|interes|ehrenamt|engagement|volunt|referenz|references|mitglied|teaching|lehre\b|grants|patent`), secOther},
	{regexp.MustCompile(`zertifi|certif|weiterbild|fortbild|courses|schulungen|seminare|trainings|kurse\b`), secCertificates},
	{regexp.MustCompile(`sprachkennt|fremdsprach|\bsprachen\b|spoken|language skills`), secLanguages},
	{regexp.MustCompile(`projekt|project`), secProjects},
	{regexp.MustCompile(`berufserf|erfahrung|experience|werdegang|employment|praktik|berufspraxis|tätigkeit|internship|work history|career`), secExperience},
	{regexp.MustCompile(`ausbildung|studium|education|bildung|schul|academic|studies`), secEducation},
	{regexp.MustCompile(`kenntnis|skill|kompeten|competen|technolog|fähigk|tools|expertise|stack|werkzeug`), secSkills},
	{regexp.MustCompile(`profil|summary|über mich|about`), secSummary},
	{regexp.MustCompile(`persönlich|personal|kontakt|contact`), secContact},
}

func index(m map[string]string) map[string]string {
	out := map[string]string{}
	for sec, list := range m {
		for _, w := range strings.Split(list, "|") {
			out[strings.Join(strings.Fields(w), " ")] = sec
		}
	}
	return out
}

func set(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Split(list, "|") {
		if w = strings.Join(strings.Fields(w), " "); w != "" {
			out[w] = true
		}
	}
	return out
}

// plainWords is a text in lower case without anything but letters, digits and single spaces.
func plainWords(s string) string {
	s = strings.NewReplacer("&", " und ", "+", " und ", " and ", " und ", "'", "", "\u2019", "").Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

var sectionsJoined = func() map[string]string {
	out := map[string]string{}
	for k, sec := range sections {
		k = strings.ReplaceAll(k, " and ", " und ")
		out[k] = sec
		out[strings.ReplaceAll(k, " ", "")] = sec
		out[strings.ReplaceAll(k, " und ", " ")] = sec
	}
	return out
}()

// sectionOf names the section a heading starts, "" when the text is no usual heading.
func sectionOf(s string) string {
	if len(s) > 80 || strings.ContainsAny(s, "@0123456789") {
		return ""
	}
	w := plainWords(s)
	if w == "" {
		return ""
	}
	if sec, ok := sectionsJoined[w]; ok {
		return sec
	}
	if single(w) { // spaced out: E D U C A T I O N
		return sectionsJoined[strings.ReplaceAll(w, " ", "")]
	}
	return ""
}

// single reports whether a text is made of single letters.
func single(s string) bool {
	f := strings.Fields(s)
	n := 0
	for _, w := range f {
		if utf8.RuneCountInString(w) == 1 {
			n++
		}
	}
	return len(f) >= 4 && 5*n >= 4*len(f)
}

// Roles besides those of the vocabulary; people come from other trades, too.
var roleWords = set(`nurse|cook|koch|köchin|teacher|lehrer|lehrerin|soldat|soldatin|sachbearbeiter|sachbearbeiterin|kaufmann|kauffrau|verkäufer|verkäuferin|leiter|leiterin|head|lead|chief|
	cto|cio|ciso|ceo|vp|owner|founder|gründer|gründerin|cofounder|geschäftsführer|geschäftsführerin|assistent|assistentin|assistant|associate|hilfskraft|mitarbeiter|mitarbeiterin|fellow|postdoc|doktorand|
	doktorandin|professor|lecturer|dozent|dozentin|trainer|trainerin|coach|elektroniker|elektronikerin|mechaniker|mechanikerin|mechatroniker|mechatronikerin|elektriker|barista|kellner|kellnerin|waiter|waitress|
	fahrer|driver|supervisor|operator|clerk|agent|representative|referent|referentin|consultant|student|studentin|werkstudent|werkstudentin|praktikant|praktikantin|praktikum|schülerpraktikum|internship|intern|
	placement|trainee|volontär|volontärin|freelancer|freiberufler|freiberuflerin|freelance|apprentice|auszubildender|auszubildende|azubi|betreuer|betreuerin|ansprechpartner|redakteur|redakteurin|editor|journalist|
	writer|autor|autorin|grafiker|grafikerin|illustrator|fotograf|photographer|master|expert|experte|expertin|fachkraft|fachinformatiker|fachinformatikerin|informatiker|informatikerin|wissenschaftler|wissenschaftlerin|
	physiker|physikerin|mathematiker|mathematikerin|statistiker|accountant|buchhalter|buchhalterin|controller|controllerin|paramedic|sanitäter|pfleger|pflegerin|krankenpfleger|krankenschwester|erzieher|erzieherin|
	tutor|tutorin|researcher|scientist|advocate|evangelist|strategist|planner|planer|planerin|disponent|disponentin|einkäufer|einkäuferin|buyer|recruiter|recruiterin|lagerist|lageristin|linguist|economist|
	producer|artist|animator|principal|partner|director|direktor|direktorin|vorstand|prokurist|administrator|administratorin|officer|specialist|beauftragter|beauftragte|elternzeit|sabbatical|gutachter|tester|testerin|cleaner|
	handwerker|schreiner|tischler|maler|maurer|friseur|friseurin|bäcker|zimmermann|gärtner|landwirt|steward|flight|pilot|captain|sales|support|bundesfreiwilligendienst|zivildienst|wehrdienst|koordinator|koordinatorin|
	selbstständig|selbständig|selbstständiger|selbständiger|dozentur|entwicklungsleiter|abteilungsleiter|teamleitung|abteilungsleitung|projektleitung|bereichsleiter|gruppenleiter|architekt|architektin`)

var roleEndings = []string{"entwickler", "entwicklerin", "ingenieur", "ingenieurin", "engineer", "developer", "administrator", "administratorin",
	"berater", "beraterin", "leiter", "leiterin", "manager", "managerin", "techniker", "technikerin", "tester", "testerin", "betreuer", "betreuerin",
	"ownerin", "owner", "designer", "designerin", "analyst", "analystin", "architekt", "architektin", "spezialist", "spezialistin", "koordinator",
	"koordinatorin", "programmierer", "programmiererin", "mitarbeiter", "mitarbeiterin", "praktikum", "praktikant", "praktikantin", "helfer", "helferin",
	"assistent", "assistentin", "referent", "referentin", "kaufmann", "kauffrau", "elektroniker", "elektronikerin", "informatiker", "informatikerin",
	"student", "studentin", "fachkraft", "hilfskraft", "sprecher", "sprecherin", "verantwortlicher", "verantwortliche", "arbeiter", "arbeiterin", "pfleger", "pflegerin"}

// roleScore says how sure a text names a position.
func roleScore(s string) float64 {
	words := strings.Fields(plainWords(s))
	if len(words) == 0 || len(words) > 14 {
		return -1
	}
	score := 0.0
	for _, w := range words {
		if roleWords[w] {
			score = max(score, 3)
		}
		for _, e := range roleEndings {
			if strings.HasSuffix(w, e) {
				score = max(score, 4)
			}
		}
	}
	if score < 4 && vocab.IsKnownRole(s) {
		score = 4
	}
	return score
}

// Legal forms end a company's name, or stand in it.
var legalRx = regexp.MustCompile(`(?i)(?:^|[\s,(])(?:g?gmbh(?:\s*&\s*co\.?\s*(?:kg(?:aa)?|ohg))?|mbh|ag(?:\s*&\s*co\.?\s*kg(?:aa)?)?|se(?:\s*&\s*co\.?\s*kg(?:aa)?)?|kgaa|kg|ohg|gbr|ug(?:\s*\(haftungsbeschränkt\))?|e\.\s?k\.?|e\.\s?v\.?|e\.\s?g\.?|partg(?:\s*mbb)?|` +
	`inc\.?|incorporated|ltd\.?|limited|llc|llp|plc|corp\.?|corporation|co\.|pvt\.?(?:\s*ltd\.?)?|pty(?:\s*ltd\.?)?|b\.\s?v\.?|n\.\s?v\.?|s\.\s?a\.?(?:\s?s\.?)?|s\.?r\.?l\.?|s\.\s?l\.?(?:\s?u\.?)?|s\.?p\.?a\.?|sarl|sàrl|sas|` +
	`ab|as|asa|a/s|aps|oyj?|sp\.\s?z\s?o\.\s?o\.?|d\.\s?o\.\s?o\.?|s\.r\.o\.?|a\.s\.?|kft\.?|zrt\.?|lda\.?|ltda\.?|gesmbh|ges\.m\.b\.h\.?)(?:$|[\s,)])`)

// legalStrict leaves out forms that are words elsewhere ("as", "ab", "se", "co.").
var legalWeakRx = regexp.MustCompile(`(?:^|[\s,(])(?:ab|as|se|co\.|sas|ag|kg|ug)(?:$|[\s,)])`)

func hasLegalForm(s string) bool {
	m := legalRx.FindString(strings.ReplaceAll(s, "\n", " "))
	return m != "" && !legalWeakRx.MatchString(m) // in lower case these are words
}

var orgStems = regexp.MustCompile(`(?i)universit|hochschule|\bfh\b|\btu\b|college|\binstitut|akademie|academy|\bschool\b|klinik|hospital|krankenhaus|krankenkasse|versicherung|insurance|\bbank\b|banking|sparkasse|stadtwerke|` +
	`behörde|ministerium|landesamt|bundesamt|stadtverwaltung|landkreis|gemeinde|agentur|agency|\bstudios?\b|\bgroup\b|gruppe|konzern|holding|systems?\b|systemhaus|\blabs?\b|laborator|\bmedia\b|medien|solutions|technologies|` +
	`consulting|services\b|partners\b|software\b|\bgames\b|studio|verlag|werke?\b|werkstatt|fabrik|\bfoundation\b|stiftung|verband|verbund|verein|telecom|telekom|broadband|\bmotors\b|airlines|logistics|logistik|traders|health\b|retail|` +
	`autohaus|gasthaus|restaurant|hotel|handelshaus|ingenieurbüro|\bbüro\b|rechenzentrum|hosting|digital\b|internet|payments|analytics\b|robotics|bundeswehr|company|\bcorporation|industries|instruments|energ|pharma|reederei|spedition|start-?up|` +
	`praxis\b|kanzlei|zentrum|center\b|centre\b|\bnetworks?\b|devices|\btoys\b|schmiede|baumarkt|supermarkt|markt\b|laden\b`)

// companyScore says how sure a text names an employer or a school.
func companyScore(s string) float64 {
	switch {
	case hasLegalForm(s):
		return 5
	case orgStems.MatchString(s):
		return 3
	}
	if r := firstRune(s); unicode.IsUpper(r) || unicode.IsDigit(r) {
		return 0.5
	}
	return -1
}

// countries in English and German with the names people write.
var countries = set(`germany|deutschland|austria|österreich|switzerland|schweiz|netherlands|the netherlands|niederlande|poland|polen|france|frankreich|spain|spanien|italy|italien|portugal|ireland|irland|denmark|dänemark|
	sweden|schweden|norway|norwegen|finland|finnland|belgium|belgien|luxembourg|luxemburg|czechia|czech republic|tschechien|tschechische republik|united kingdom|uk|u k|england|scotland|schottland|wales|vereinigtes königreich|großbritannien|
	romania|rumänien|hungary|ungarn|bulgaria|bulgarien|croatia|kroatien|serbia|serbien|slovenia|slowenien|slovakia|slowakei|greece|griechenland|turkey|türkei|türkiye|ukraine|russia|russland|belarus|estonia|estland|latvia|lettland|
	lithuania|litauen|iceland|island|malta|cyprus|zypern|albania|albanien|bosnia and herzegovina|bosnien und herzegowina|north macedonia|nordmazedonien|kosovo|montenegro|moldova|liechtenstein|
	usa|us|u s a|united states|united states of america|vereinigte staaten|canada|kanada|mexico|mexiko|brazil|brasilien|argentina|argentinien|chile|colombia|kolumbien|peru|india|indien|pakistan|bangladesh|bangladesch|sri lanka|nepal|
	china|japan|south korea|südkorea|korea|taiwan|vietnam|thailand|indonesia|indonesien|malaysia|singapore|singapur|philippines|philippinen|australia|australien|new zealand|neuseeland|israel|uae|united arab emirates|
	vereinigte arabische emirate|saudi arabia|saudi arabien|egypt|ägypten|morocco|marokko|tunisia|tunesien|algeria|algerien|nigeria|ghana|kenya|kenia|south africa|südafrika|ethiopia|äthiopien|iran|iraq|irak|syria|syrien|lebanon|libanon|
	jordan|jordanien|georgia|georgien|armenia|armenien|azerbaijan|aserbaidschan|kazakhstan|kasachstan`)

// cities outside Germany, Austria and Switzerland; places knows those three.
var cities = set(`london|manchester|birmingham|leeds|liverpool|bristol|sheffield|edinburgh|glasgow|cardiff|belfast|nottingham|newcastle|cambridge|oxford|brighton|reading|coventry|leicester|southampton|york|bath|preston|wakefield|
	dublin|cork|galway|limerick|paris|lyon|marseille|toulouse|nice|nantes|bordeaux|lille|strasbourg|straßburg|grenoble|rennes|montpellier|amsterdam|rotterdam|the hague|den haag|utrecht|eindhoven|groningen|delft|leiden|haarlem|
	brussels|brüssel|antwerp|antwerpen|ghent|gent|leuven|luxembourg|copenhagen|kopenhagen|aarhus|odense|stockholm|gothenburg|göteborg|malmö|uppsala|lund|västerås|linköping|oslo|bergen|trondheim|stavanger|helsinki|espoo|tampere|turku|
	warsaw|warschau|warszawa|krakow|kraków|krakau|wroclaw|wrocław|breslau|gdansk|gdańsk|danzig|poznan|poznań|posen|lodz|łódź|katowice|prague|prag|praha|brno|brünn|ostrava|bratislava|kosice|budapest|debrecen|bucharest|bukarest|bucurești|cluj napoca|cluj|
	timisoara|iasi|sofia|plovdiv|zagreb|split|rijeka|ljubljana|maribor|belgrade|belgrad|novi sad|sarajevo|skopje|athens|athen|thessaloniki|istanbul|ankara|izmir|kyiv|kiev|kiew|lviv|lemberg|kharkiv|odesa|odessa|moscow|moskau|saint petersburg|minsk|
	tallinn|tartu|riga|vilnius|kaunas|reykjavik|madrid|barcelona|valencia|sevilla|seville|malaga|málaga|bilbao|zaragoza|lisbon|lissabon|lisboa|porto|braga|coimbra|rome|rom|roma|milan|mailand|milano|turin|torino|naples|neapel|bologna|florence|florenz|
	new york|new york city|brooklyn|san francisco|los angeles|san diego|san jose|seattle|portland|austin|dallas|houston|chicago|boston|denver|atlanta|miami|philadelphia|phoenix|washington|washington dc|minneapolis|detroit|pittsburgh|raleigh|boise|san marcos|
	salt lake city|mountain view|palo alto|menlo park|sunnyvale|cupertino|redmond|toronto|vancouver|montreal|ottawa|calgary|mexico city|sao paulo|são paulo|rio de janeiro|buenos aires|santiago|bogota|bogotá|lima|
	bangalore|bengaluru|mumbai|delhi|new delhi|hyderabad|chennai|pune|kolkata|ahmedabad|gurgaon|gurugram|noida|karachi|lahore|islamabad|dhaka|colombo|kathmandu|beijing|peking|shanghai|shenzhen|hangzhou|guangzhou|hong kong|taipei|tokyo|tokio|osaka|kyoto|
	seoul|singapore|singapur|kuala lumpur|jakarta|bangkok|hanoi|ho chi minh city|manila|sydney|melbourne|brisbane|perth|adelaide|auckland|wellington|tel aviv|haifa|jerusalem|dubai|abu dhabi|riyadh|doha|cairo|kairo|casablanca|rabat|tunis|algiers|lagos|abuja|
	accra|nairobi|cape town|kapstadt|johannesburg|addis ababa|tehran|teheran|baghdad|damascus|damaskus|aleppo|beirut|amman|tbilisi|tiflis|yerevan|baku|almaty|tashkent`)

var usState = regexp.MustCompile(`^(?:A[KLRZ]|C[AOT]|D[CE]|FL|GA|HI|I[ADLN]|K[SY]|LA|M[ADEINOST]|N[CDEHJMVY]|O[HKR]|PA|RI|S[CD]|T[NX]|UT|V[AT]|W[AIVY])$`)

var notPlaceRx = regexp.MustCompile(`(?i)bereich|abteilung|department|division|\bteam\b|fakultät|faculty|schwerpunkt`)

// minPlace is the size from which a German place name counts without a postal code; smaller ones are often names.
const minPlace = 9000

// placeScore says how sure a text is a place.
func placeScore(s string) float64 {
	s = strings.TrimSpace(s)
	if usState.MatchString(s) {
		return 4
	}
	if utf8.RuneCountInString(s) > 45 || s == "" || notPlaceRx.MatchString(s) {
		return -2
	}
	name, inner, brackets := strings.Cut(strings.TrimSuffix(s, ")"), "(")
	w := plainWords(name)
	if brackets && w == "" {
		w, inner = plainWords(inner), ""
	}
	switch {
	case countries[w] || cities[w]:
		return 4
	case brackets && countries[plainWords(inner)]:
		return 4
	}
	if !unicode.IsUpper(firstRune(s)) || strings.ContainsAny(name, "0123456789") {
		return -2
	}
	for _, p := range places.Lookup(strings.TrimSpace(name)) {
		if p.Population >= minPlace || brackets {
			return 4
		}
	}
	if brackets { // Forst (Lausitz)
		for _, p := range places.Lookup(s) {
			if p.Population > 0 {
				return 4
			}
		}
	}
	if len(places.Lookup(strings.TrimSpace(name))) > 0 {
		return 1.5
	}
	return -1
}

// spokenLanguages maps the English and German names of languages.
var spokenLanguages = set(`english|englisch|german|deutsch|french|französisch|spanish|spanisch|italian|italienisch|portuguese|portugiesisch|dutch|niederländisch|holländisch|polish|polnisch|russian|russisch|ukrainian|ukrainisch|turkish|türkisch|
	arabic|arabisch|chinese|chinesisch|mandarin|cantonese|kantonesisch|japanese|japanisch|korean|koreanisch|hindi|urdu|bengali|bangla|punjabi|tamil|telugu|marathi|gujarati|malayalam|kannada|nepali|sinhala|persian|persisch|farsi|dari|pashto|kurdish|kurdisch|
	hebrew|hebräisch|greek|griechisch|romanian|rumänisch|hungarian|ungarisch|czech|tschechisch|slovak|slowakisch|bulgarian|bulgarisch|croatian|kroatisch|serbian|serbisch|bosnian|bosnisch|slovenian|slowenisch|macedonian|mazedonisch|albanian|albanisch|
	danish|dänisch|swedish|schwedisch|norwegian|norwegisch|finnish|finnisch|icelandic|isländisch|estonian|estnisch|latvian|lettisch|lithuanian|litauisch|irish|irisch|welsh|walisisch|catalan|katalanisch|basque|baskisch|galician|galicisch|luxembourgish|luxemburgisch|
	swiss german|schweizerdeutsch|vietnamese|vietnamesisch|thai|thailändisch|indonesian|indonesisch|malay|malaiisch|tagalog|filipino|swahili|suaheli|amharic|amharisch|igbo|yoruba|hausa|zulu|afrikaans|latin|latein|altgriechisch|esperanto|georgian|georgisch|
	armenian|armenisch|azerbaijani|aserbaidschanisch|kazakh|kasachisch|uzbek|usbekisch|belarusian|belarussisch|maltese|maltesisch|sign language|gebärdensprache|deutsche gebärdensprache`)

// softSkills are no technical skills: forms and matching have no use for them.
var softSkills = set(`teamfähigkeit|zuverlässigkeit|kommunikationsfähigkeit|kommunikationsstärke|kommunikation|belastbarkeit|flexibilität|selbstständigkeit|selbständigkeit|selbstständiges arbeiten|eigenverantwortung|lernbereitschaft|motivation|pünktlichkeit|
	organisationstalent|organisationsfähigkeit|durchsetzungsvermögen|einsatzbereitschaft|engagement|kreativität|problemlösung|problemlösungsfähigkeit|analytisches denken|verantwortungsbewusstsein|hilfsbereitschaft|empathie|konfliktfähigkeit|kundenorientierung|
	teamwork|team player|teamplayer|communication|communication skills|leadership|problem solving|time management|zeitmanagement|adaptability|flexibility|creativity|reliability|critical thinking|collaboration|attention to detail|work ethic|motivated|
	self motivated|interpersonal skills|organisation|organization|negotiation|verhandlungsgeschick|teamführung|mitarbeiterführung|führungserfahrung|stressresistenz|sorgfalt|neugier|offenheit|präsentationsfähigkeit|public speaking|mentoring|decision making|
	multitasking|emotional intelligence|analytical thinking|analytische fähigkeiten|schnelle auffassungsgabe|auffassungsgabe|ehrgeiz|kritikfähigkeit|interkulturelle kompetenz|moderation|präsentation`)

// moreTech are technologies the vocabulary of the matching does not know.
var moreTech = set(`vaadin|onnx|s3|glue|athena|redshift|kinesis|sqs|sns|ecs|fargate|cloudfront|cloudwatch|route 53|step functions|eventbridge|control tower|rds|aurora|cosmos db|azure devops|azure ad|wpf|winforms|wcf|vb.net|vba|vb6|visual basic|asp.net|blazor|maui|
	xamarin|testcontainers|delphi|postgis|geotools|qgis|arcgis|archunit|structurizr|enterprise architect|archimate|saltstack|salt|nagios|zabbix|icinga|checkmk|prtg|sophos|fortinet|fortigate|palo alto|check point|pfsense|wireshark|nmap|metasploit|nessus|
	veeam|commvault|exchange|microsoft exchange|microsoft 365|office 365|m365|sharepoint|teams|intune|sccm|citrix|hyper-v|jboss|wildfly|weblogic|websphere|tomcat|jetty|apache camel|camel|activemq|artemis|ibm mq|zeromq|maven|gradle|ant|npm|yarn|pnpm|
	sonarqube|sonar|nexus|artifactory|harbor|vault|consul|nomad|packer|vagrant|fastlane|swiftui|uikit|core data|combine|coroutines|ktor|dagger|retrofit|appium|testng|testrail|xray|cucumber|robot framework|postman|soapui|insomnia|mockito|
	spacy|nltk|xgboost|lightgbm|jax|weights & biases|ray|dask|polars|matplotlib|seaborn|plotly|streamlit|jupyter|tensorrt|cuda|opencl|onnx runtime|gazebo|ros|ros2|cmake|gdb|make|bazel|conan|clang|gcc|llvm|valgrind|qt|boost|stl|gtk|opengl|vulkan|
	i2c|spi|uart|can|canopen|modbus|profinet|opc ua|ble|bluetooth|zigbee|lora|lorawan|arm cortex-m|stm32|esp32|raspberry pi|arduino|labview|autocad|solidworks|svn|subversion|mercurial|perforce|tfs|trello|asana|notion|miro|user story mapping|
	bootstrap|material ui|less|stylus|gulp|grunt|babel|eslint|three.js|d3|d3.js|webgl|web components|lit|ember|backbone|knockout|meteor|remix|gatsby|astro|htmx|alpine.js|jamstack|express|fastify|koa|hapi|koin|spring|spring boot|spring security|spring data|
	jsf|primefaces|struts|gwt|servlets|jsp|zend|laminas|cakephp|codeigniter|yii|wordpress|woocommerce|joomla|prestashop|oxid|shopware|magento|typo3|neos|contao|sitecore|liferay|hybris|sap hybris|mm|sd|fi|co|abap|s/4hana|sap ui5|successfactors|navision|
	dynamics|business central|datev|odoo|jbase|informix|db2|sybase|firebird|access|teradata|exasol|vertica|greenplum|duckdb|trino|presto|hbase|couchbase|couchdb|arangodb|influxdb|timescaledb|etcd|memcached|hazelcast|solr|lucene|pentaho|talend|
	informatica|ssis|ssrs|ssas|qlik|qlikview|qlik sense|metabase|superset|grafana|cognos|microstrategy|google analytics|matomo|word|powerpoint|outlook|ms office|microsoft office|windows|macos|suse|fedora|arch linux|alma linux|rocky linux|
	latex|markdown|xml|xslt|json|yaml|soap|uml|bpmn|camunda|prince2|togaf|safe|scrum|kanban|devops|wireguard|openvpn|ipsec|tls|ldap|kerberos|radius|switching|routing|bgp|ospf|mpls|sd-wan|juniper|cisco|aruba|mikrotik|ubiquiti|asterisk|voip|sip|
	photoshop|illustrator|indesign|after effects|premiere|sketch|adobe xd|invision|zeplin|prototyping|wireframing|user research|usability testing|blender|unity|unreal|maya|substance|zbrush|copilot|claude|chatgpt|openai|gemini|llamaindex|langgraph|
	burp suite|splunk|crowdstrike|sentinelone|defender|elk|graylog|fluentd|fluentbit|thanos|cortex|pagerduty|opsgenie|backstage|crossplane|kustomize|skaffold|tilt|cilium|calico|openshift|okd|k3s|proxmox|ceph|gluster|netapp|san|nas|zfs|
	circleci|travis ci|teamcity|bamboo|azure pipelines|bitbucket pipelines|drone|tekton|spinnaker|octopus deploy|liquibase|flyway|jooq|mybatis|querydsl|lombok|akka|play framework|vert.x|helidon|graalvm|kotlin multiplatform|compose|
	rxjava|reactor|spring batch|elm|purescript|reasonml|f#|nim|crystal|d|ada|pascal|smalltalk|lisp|scheme|prolog|apl|rpg|pl/i|jcl|cics|as/400|awk|sed|tcl|batch|applescript|autohotkey|vim|emacs|intellij|vs code|visual studio|eclipse|xcode|android studio|
	keycloak|auth0|okta|cognito|openid|saml|jwt|swagger|openapi|asyncapi|raml|pact|wiremock|locust|artillery|grpc|thrift|avro|protobuf|parquet|iceberg|hudi|delta lake|great expectations|fivetran|airbyte|stitch|segment|snowplow|looker studio|
	data vault|star schema|data warehouse|data modeling|datenmodellierung|incident response|on-call|observability|monitoring|virtualisierung|virtualization|firewalls|linux administration|netzwerke|datenbanken|it-sicherheit|informationssicherheit|
	celery|sqlalchemy|pulsar|puppeteer|karma|jasmine|mobx|zustand|solidjs|electron|tauri|ionic|cordova|sbt|zephyr|yocto|can bus|plc|sps|simatic|tia portal|codesys|jamf|xen|kvm|nutanix|bacula|flux|apache|iis|aws cdk|cdk|aws lambda|lambda|
	kali linux|opnsense|sinatra|craft cms|asp.net core|sap hana|sap fiori|sapui5|dynamics 365|power automate|power apps|ksql|debezium|nifi|oracle|firebase|supabase|hasura|prisma|typeorm|sequelize|fpga|bdd|cobit|azure ml|transformers|
	openai api|pinecone|weaviate|qdrant|faiss|chroma|pgvector|gradio|dash|beam|apache beam|dataflow|pub/sub|cloud run|app engine|cloudflare|akamai|vercel|netlify|heroku|digitalocean|
	gitlab ci/cd|gitlab runner|github copilot|github enterprise|claude code|jetbrains ai|docker compose|docker swarm|docker desktop|jenkins pipelines|terraform cloud|terraform enterprise|vault enterprise|argo workflows|argo rollouts|
	apache kafka|apache airflow|apache spark|apache flink|apache cassandra|apache tomcat|apache maven|apache http server|kafka streams|kafka connect|unity catalog|vue router|vue.js|nuxt.js|next.js|angular material|react router|react query|redux toolkit|
	vmware vsphere|vmware esxi|vmware nsx|red hat|red hat enterprise linux|red hat openshift|visual studio code|spring cloud|spring mvc|google kubernetes engine|google bigquery|amazon s3|amazon ec2|amazon rds|aws glue|azure ai|azure data factory|
	azure synapse|azure kubernetes service|azure active directory|ibm db2|ibm mainframe|ms sql server|microsoft sql server|microsoft teams|microsoft exchange server|entra id|elastic search|elastic stack|elk stack|prometheus operator|new relic|cisco ios|sap bw|sap abap`)

// isTech reports whether a whole text is the name of a technology.
func isTech(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > 60 {
		return false
	}
	if moreTech[s] || techNames[strings.TrimSpace(vocab.Normalize(s))] {
		return true
	}
	return false
}

// techNames are the names and spellings of the vocabulary, normalized.
var techNames = func() map[string]bool {
	out := map[string]bool{}
	for _, k := range vocab.Skills {
		out[strings.TrimSpace(vocab.Normalize(k.Name))] = true
		for _, a := range k.Aliases {
			out[strings.TrimSpace(vocab.Normalize(a))] = true
		}
	}
	return out
}()
