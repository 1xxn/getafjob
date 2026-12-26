package matching

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/places"
)

// A posting that only says "Remote" often says elsewhere where one has to live. In order of trust: what its title and
// text demand, the currency of its pay, and where the company's other jobs are. What contradicts itself stays open.

// candidatesIn are sentences that say where the people have to be. "The company is based in ..." is none.
var candidatesIn = regexp.MustCompile(`(?i)(?:` + strings.Join([]string{
	`\b(?:must|need to|needs to|have to|required? .{0,50}to|requires? .{0,50}to|only .{0,30}who|should) (?:currently |already |physically |also |permanently )*(?:be |live|reside)\b.{0,30}?\b(?:in|within)\b`,
	`\b(?:candidates?|applicants?|people|anyone|those|you) (?:who |are |must |be |currently |to |already )*(?:based|located|residing|living|live|resident|residents) (?:in|within|of)\b`,
	`\b(?:work|working|live|remote|remotely|based|hire|hiring) (?:for us )?(?:from )?anywhere (?:in|within|across)\b`,
	`\b(?:work(?:ing)?|hire|hiring|employ|fully|100 ?%|position|role|job) (?:fully |100 ?% |completely |is )*(?:remote|remotely|from home)[ ,(-]*(?:from |based |but |within |in |across |anywhere |home |only )*(?:in|within|from|across)\b`,
	`\bas long as (?:it is|it's|you are|you're) (?:based |located )?(?:in|within)\b`,
	`\b(?:able to|can|we) (?:only |currently |only currently )*(?:hire|employ)(?: people| candidates)? (?:only )?(?:in|within|from)\b`,
	`\b(?:authori[sz]ed|authori[sz]ation|eligible|right|permit) to work (?:lawfully |legally )?(?:in|within)\b`,
	`\b(?:open|limited|restricted) (?:only )?to (?:candidates|applicants|people|residents|anyone|those) (?:in|from|within|of)\b`,
	`\b(?:limited|restricted) to\b`,
	`\b(?:wohnsitz|wohnort|wohnhaft|lebensmittelpunkt)\b.{0,20}?\b(?:in|innerhalb)\b`,
	`\b(?:remote|homeoffice|home office|mobil(?:es arbeiten)?|von zu ?hause|von ueberall|von überall) (?:aus )?(?:in(?:nerhalb)?|aus|von)(?: ganz)?\b`,
}, "|") + `)`)

var (
	// basedOnly is "US-based candidates only" and "(US only)": the place stands before the demand.
	basedOnly = regexp.MustCompile(`(?i)\b([\p{L}. ]{2,30})[- ]based (?:candidates?|applicants?|residents?)\b[^.]{0,20}\bonly\b|\bto ([\p{L}. ]{2,30})-based candidates\b|(?:^|[(:,|] ?)([\p{L}.]{2,15}(?: [\p{L}]{2,10})?) only\b`)
	wideDE    = regexp.MustCompile(`(?i)\b(deutschlandweit|bundesweit|österreichweit|schweizweit)e?[rnsm]?\b[^.]{0,40}\b(remote|homeoffice|home office|mobil)|\b(?:remote|homeoffice|home office|mobil)[^.]{0,40}\b(deutschlandweit|bundesweit|österreichweit|schweizweit)`)
	// whileRx are sentences about a time abroad.
	whileRx = regexp.MustCompile(`(?i)\b(days|weeks|months|tagen?|wochen|monaten?|workation|ausland|abroad|temporar\w*|vor(?:ü|ue)bergehend)\b`)
	// notLimit are sentences about pay, benefits of one country, customers and wishes.
	notLimit    = regexp.MustCompile(`(?i)401|\b(prefer\w*|pay|salary|salaries|compensation|gehalt\w*|verg(?:ü|ue)tung|ideally|bevorzugt|idealerweise|nice to have|benefits?|if you(?:'re| are| live)|e-?verify|h-?1b|customers?|clients?|kunden|not required|equal opportunity)\b`)
	anywhereRx  = regexp.MustCompile(`(?i)\b(?:hire|hiring|work|working|live|living|based|remote|remotely|candidates|applicants|open)\b[^.,;]{0,20}(?:\b(?:anywhere in the world|anywhere on earth)\b)|\b(?:remote|remotely|open to (?:candidates|applicants|people))\b[ ,(-]{1,3}(?:worldwide|weltweit)\b|\bvon überall (?:auf|in) der welt\b`)
	titlePartRx = regexp.MustCompile(`[,()\[\]|/&]| [-–] | and `)
	// furtherRx ends what a demand is about: "within the US to accommodate EMEA time zones".
	furtherRx = regexp.MustCompile(`(?i) (?:to|but|so|because|um|aber) `)
	// listedRx opens a list of countries a company hires in.
	listedRx   = regexp.MustCompile(`(?i)\b(?:hire|employ)\b[^.\n:]{0,40}\b(?:following|these)\b[^.\n:]{0,40}:`)
	sentenceRx = regexp.MustCompile(`[!?\n•;]+|\.(?:\s+|$)`)
)

// demandReach is how many bytes after a demand still belong to it.
const demandReach = 250

// listReach is how many bytes a list of countries may take.
const listReach = 1500

// settled reads where a job may be done from that only says "Remote". ok is false when nothing certain tells.
func settled(j Job, written string) (area, bool) {
	var found [][]string
	title := titleArea(j.Title)
	if len(title) > 0 {
		found = append(found, title)
	}
	anywhere := false
	text := strings.NewReplacer("U.S.A.", "USA", "U.S.", "US", "U.K.", "UK", "*", "", "\u00a0", " ").Replace(j.Description)
	if m := listedRx.FindStringIndex(text); m != nil {
		var codes []string
		list, _, _ := strings.Cut(text[m[1]:min(len(text), m[1]+listReach)], ". ")
		for _, a := range places.AreasIn(strings.ToValidUTF8(list, "")) {
			codes = append(codes, a.Countries...)
		}
		if len(codes) > 0 {
			found = append(found, codes)
			text = text[:m[0]] + "\n" + text[m[1]+len(list):]
		}
	}
	for _, s := range sentenceRx.Split(text, -1) {
		if len(s) < 6 || whileRx.MatchString(s) {
			continue
		}
		if !notLimit.MatchString(s) {
			if codes := demanded(s); len(codes) > 0 {
				found = append(found, codes)
				continue
			}
		}
		anywhere = anywhere || anywhereRx.MatchString(s)
	}
	if len(found) > 0 {
		codes := found[0]
		for _, f := range found[1:] {
			codes = slices.DeleteFunc(slices.Clone(codes), func(c string) bool { return !slices.Contains(f, c) })
		}
		// "EMEA" in a title is a market as often as a home: it shuts out, but does not let in
		return area{codes: codes, maybe: len(found) == 1 && len(title) > 1}, len(codes) > 0
	}
	if anywhere {
		return area{all: true}, true
	}
	switch strings.ToUpper(j.SalaryCurrency) {
	case "CHF":
		return area{codes: []string{"CH"}}, true
	case "GBP", "£":
		return area{codes: []string{"GB"}}, true
	}
	return companyArea(j.Elsewhere, written)
}

// titleArea is a country or region that stands alone in a part of the title: "Solutions Engineer, US", "SRE (EMEA)".
func titleArea(title string) []string {
	var out []string
	for _, part := range titlePartRx.Split(title, -1) {
		part = strings.TrimSpace(part)
		for _, a := range places.AreasIn(part) {
			if !a.City && a.Name == strings.TrimSpace(normalize(strings.ReplaceAll(part, ".", ""))) || len(part) <= 3 && !a.City {
				out = append(out, a.Countries...)
			}
		}
	}
	return out
}

var genitives = strings.NewReplacer("Deutschlands", "Deutschland", "Österreichs", "Österreich", "Europas", "Europa", "der Schweiz", "Schweiz")

// demanded are the countries a sentence demands people to be in.
func demanded(s string) []string {
	var out []string
	add := func(text string) {
		for _, a := range places.AreasIn(genitives.Replace(text)) {
			out = append(out, a.Countries...)
		}
	}
	for _, m := range candidatesIn.FindAllStringIndex(s, -1) {
		rest := strings.ToValidUTF8(s[m[1]:min(len(s), m[1]+demandReach)], "")
		if cut := furtherRx.FindStringIndex(rest); cut != nil {
			rest = rest[:cut[0]]
		}
		add(rest)
	}
	for _, m := range basedOnly.FindAllStringSubmatch(s, -1) {
		add(m[1] + ", " + m[2] + ", " + m[3])
	}
	if m := wideDE.FindString(s); m != "" {
		switch m = strings.ToLower(m); {
		case strings.Contains(m, "österreichweit"):
			out = append(out, "AT")
		case strings.Contains(m, "schweizweit"):
			out = append(out, "CH")
		default:
			out = append(out, "DE")
		}
	}
	return out
}

// companyArea is the country of the company's other open jobs when all of them are in one, or those where German is
// spoken when the posting is in German.
func companyArea(elsewhere []string, written string) (area, bool) {
	var codes []string
	jobs := 0
	for _, loc := range elsewhere {
		for i, a := range places.JobAreas(loc) {
			if len(a.Countries) != 1 {
				continue
			}
			if i == 0 {
				jobs++
			}
			if !slices.Contains(codes, a.Countries[0]) {
				codes = append(codes, a.Countries[0])
			}
		}
	}
	if len(codes) == 1 && jobs >= 3 {
		return area{codes: codes}, true
	}
	if written == "de" {
		codes = slices.DeleteFunc(codes, func(c string) bool { return c != "DE" && c != "AT" && c != "CH" })
		return area{codes: codes}, len(codes) == 1
	}
	return area{}, false
}
