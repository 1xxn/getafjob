package matching

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Postings with signs of fraud, and those online for more than a year, are never applied to without the user: they stay in
// the list as "maybe", with the reason. One clear sign is enough; what companies write to warn of fraud is none.

// longOnline is how old a posting may be for the agent to apply by itself.
const longOnline = 365 * 24 * time.Hour

var doubts = []struct {
	code string
	near []string // words one of which has to be there, in small letters; the pattern is only tried around them
	rx   *regexp.Regexp
}{
	{"doubt.fee", []string{" fee", "deposit", "starter kit", "gebühr", "gebuehr", "vorkasse"}, regexp.MustCompile(`(?i)\byou(?:'ll| will)? (?:must|need to|have to|are required to|should|will)? ?(?:first )?(?:pay|transfer|deposit|purchase)\b[^.\n]{0,40}\b(?:fee|deposit|training|starter kit|equipment)\b|\b(?:refundable|small|one-time) (?:registration|application|training|processing) fee\b|\b(?:schulungs|bearbeitungs|anmelde|registrierungs)geb(?:ü|ue)hr\b[^.\n]{0,40}(?:€|euro|zahl|überweis)|\bin vorkasse (?:gehen|treten)\b`)},
	{"doubt.account", []string{"bank account", "paypal", "transfer agent", "processing agent", "finanzagent", "konto"}, regexp.MustCompile(`(?i)\b(?:through|via|to|into|using|with|receive[^.\n]{0,30} on) your (?:own |personal |private )?(?:bank account|paypal)\b[^.\n]{0,60}\b(?:forward|transfer|clients?|customers?|commission|keep)\b|\b(?:money transfer|payment processing) agent\b|\bfinanzagent\w*\b|\b(?:über|auf) (?:dein|ihr)(?:em|en|e)? (?:eigenes |privates |private[ns]? )?(?:bank)?konto\b[^.\n]{0,60}\b(?:weiter|kunden|überweis\w*|provision)`)},
	{"doubt.ident", []string{"-ident", "videoident", "postident"}, regexp.MustCompile(`(?i)\b(?:test|probe|app-?test|produkttest)\w*\b[^.\n]{0,80}\b(?:video|post)-?ident\b|\b(?:video|post)-?ident\b[^.\n]{0,60}\b(?:test\w*|vor dem (?:gespräch|interview))\b`)},
	{"doubt.chat", []string{"telegram", "wechat", "t.me/"}, regexp.MustCompile(`(?i)\b(?:contact|message|write to|text|add|apply|interview|bewirb|schreib|kontaktier\w*|melde)\b[^.\n]{0,50}\b(?:on|via|over|per|über|auf|bei) (?:telegram|wechat)\b[^.\n]{0,30}(?:\+?\d[\d ()/-]{6,}|@\w{3,})|\bt\.me/\w{4,}`)},
	{"doubt.quick", []string{"no experience", "keine vor", "keine erfahrung", "keine kenntnisse"}, regexp.MustCompile(`(?i)\b(?:earn|verdien\w*)\b[^.\n]{0,25}(?:€|\$|£|euro|usd|eur)[^.\n]{0,20}\b(?:per|a|pro|am|in der) (?:day|week|tag|woche)\b[^\n]{0,200}\b(?:no experience|keine (?:vor)?(?:erfahrung|kenntnisse))|\b(?:no experience|keine (?:vor)?(?:erfahrung|kenntnisse))\b[^\n]{0,200}\b(?:earn|verdien\w*)\b[^.\n]{0,25}(?:€|\$|£|euro|usd|eur)[^.\n]{0,20}\b(?:per|a|pro|am|in der) (?:day|week|tag|woche)\b`)},
}

// warnsRx are sentences of employers about fraud in their name.
var warnsRx = regexp.MustCompile(`(?i)\b(?:never|not|nie|niemals|keine[nrs]?|beware|scam\w*|fraud\w*|betrug\w*|betrüg\w*|phishing|impersonat\w*)\b`)

// around is how many bytes before and after its word a sign may reach.
const around = 260

// doubt returns the sign of fraud a text shows, "" for none.
func doubt(text string) string {
	low := strings.ToLower(text)
	if len(low) != len(text) { // a letter that changes its length: the positions would not fit
		text = low
	}
	for _, d := range doubts {
		for _, word := range d.near {
			for at := 0; ; {
				n := strings.Index(low[at:], word)
				if n < 0 {
					break
				}
				at += n + len(word)
				part := strings.ToValidUTF8(text[max(0, at-around):min(len(text), at+around)], "")
				m := d.rx.FindStringIndex(part)
				if m != nil && (d.code == "doubt.quick" || !warnsRx.MatchString(part[max(0, m[0]-120):min(len(part), m[1]+60)])) {
					return d.code
				}
			}
		}
	}
	return ""
}

// doubtful is the reason why the agent does not apply by itself, if there is one.
func (p *Prepared) doubtful(now time.Time) (Reason, bool) {
	if code := p.doubt(); code != "" {
		return Reason{Code: code}, true
	}
	if !p.Job.Posted.IsZero() && now.Sub(p.Job.Posted) > longOnline {
		return Reason{Code: "doubt.old", Params: map[string]string{"months": strconv.Itoa(int(now.Sub(p.Job.Posted).Hours() / 24 / 30.44))}}, true
	}
	return Reason{}, false
}
