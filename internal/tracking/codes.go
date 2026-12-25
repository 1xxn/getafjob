package tracking

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/1xxn/getafjob/internal/platform/mail"
)

var (
	// codeWord names a one-time code; askCode asks to type one in.
	codeWord = pattern(`\b((security|verification|confirmation|access|sign-?in|log-?in|one-?time|activation|authentication) ?(code|password|passcode|pin)` +
		`|(sicherheits|bestaetigungs|verifizierungs|verifikations|einmal|zugangs|anmelde|aktivierungs|pruef|zugriffs)-?(code|kennwort|passwort|pin)` +
		`|passcode|otp|2fa)\b`)
	askCode = pattern(`\b(enter|use|type|paste|copy)\b.{0,40}\bcode\b|\bcode\b.{0,80}\b(ein|eingeben|einzugeben|enter|ist|lautet|is|expires?|will expire|gueltig)\b|\b(dein|ihr|your) code\b`)
	// notCode are the other codes of a mail about a job.
	notCode = pattern(`\b(code of conduct|code review|coding|source code|zip code|postcode|promo code|qr-?code|clean code|verhaltenskodex)\b`)

	// confirmAsk asks to confirm an address or an account by a link.
	confirmAsk = pattern(`\b(confirm|verify|activate|validate)\b.{0,40}\b(e-?mail|account|application|registration|identity|profile)\b` +
		`|\b(bestätige|bestätigen sie|verifiziere|verifizieren sie|aktiviere|aktivieren sie)\b.{0,60}\b(e-?mail\S*|konto|\w*konto|adresse|registrierung|bewerbung|anmeldung|profil)\b` +
		`|\b(e-?mail\S*|konto|\w*konto|adresse|registrierung|bewerbung|anmeldung|profil)\b.{0,60}\b(zu )?(bestätigen|verifizieren|aktivieren|freischalten)\b` +
		`|\b(registrierung|anmeldung|bewerbung|registration|sign-?up|account setup)\b.{0,40}\b(abzuschließen|abschließen|abgeschlossen)\b|\b(complete|finish)\b.{0,20}\b(registration|sign-?up|account)\b` +
		`|\breset (your|the) password\b|\bpasswort zurück(zu)?setzen\b`)
	weConfirm = pattern(`\b(hiermit|wir) bestätigen\b|\bbestätigen wir\b|\bbestätigen (ihnen|dir)\b|\b(we|to) confirm (that|your interview|receipt)\b|\bconfirms (that|receipt)\b`)

	tokenRx = regexp.MustCompile(`[A-Za-z0-9]*[A-Za-z][A-Za-z0-9]*(?:-[A-Za-z0-9]+)*|\d+(?:[- ]\d+)*`)
	urlRx   = regexp.MustCompile(`https?://[^\s<>"'\])]+`)

	confirmPath = regexp.MustCompile(`(?i)(confirm|verif|activat|validat|token|bestaetig|aktivier|reset|optin|opt-in|registr|signup|complete)`)
	otherPath   = regexp.MustCompile(`(?i)(privacy|datenschutz|impressum|imprint|legal|terms|agb|unsubscribe|abmelden|help|hilfe|support|faq|facebook|linkedin|xing|instagram|twitter|\.(png|gif|jpe?g|svg|css)$)`)
)

// findCode returns the code or the confirmation link a waiting form wants, one of the two.
func findCode(subject, body string, links []mail.Link) (code, link string) {
	text := subject + "\n" + body
	low := strings.Join(sentences(text), "\n")
	low = notCode.ReplaceAllString(low, "")
	if codeWord.MatchString(low) || askCode.MatchString(low) {
		if code = pickCode(subject, body); code != "" {
			return code, ""
		}
	}
	if confirmAsk.MatchString(low) && !weConfirm.MatchString(low) {
		return "", pickLink(body, links)
	}
	return "", ""
}

// pickCode finds the code: a group of digits or a mixed token that stands alone or right behind the word for it.
func pickCode(subject, body string) string {
	subject, body = urlRx.ReplaceAllString(subject, " "), urlRx.ReplaceAllString(body, " ")
	best, points := "", 0
	seen := map[string]int{}
	for i, line := range append([]string{subject}, strings.Split(body, "\n")...) {
		line = strings.TrimSpace(line)
		fold := umlauts.Replace(strings.ToLower(line))
		for _, at := range tokenRx.FindAllStringIndex(line, -1) {
			t := line[at[0]:at[1]]
			c, ok := asCode(t)
			if !ok {
				continue
			}
			before, after := strings.ToLower(line[:at[0]]), strings.ToLower(line[at[1]:])
			if strings.HasPrefix(after, ":") && len(after) > 1 && unicode.IsDigit(rune(after[1])) || strings.HasPrefix(after, "/") ||
				strings.HasPrefix(after, ".") && len(after) > 1 && unicode.IsDigit(rune(after[1])) || strings.HasSuffix(before, ":") && len(before) > 1 && unicode.IsDigit(rune(before[len(before)-2])) {
				continue // part of a time, a date or a path
			}
			p := 1
			switch {
			case t == strings.Trim(line, " *.:"):
				p += 4
			case codeBefore.MatchString(umlauts.Replace(before)):
				p += 4
			case strings.Contains(fold, "code") || codeWord.MatchString(fold):
				p += 2
			}
			if i == 0 {
				p++
			}
			if countWord.MatchString(after) || phoneBefore.MatchString(before) {
				p -= 5
			}
			if len(c) == 4 && (strings.HasPrefix(c, "20") || strings.HasPrefix(c, "19")) {
				p -= 3 // a year
			}
			if len(c) == 5 && len(after) > 1 && unicode.IsUpper([]rune(strings.TrimSpace(line[at[1]:]) + " ")[0]) {
				p -= 3 // a postcode and its town
			}
			if seen[c]++; seen[c] > 1 {
				p += 2
			}
			if p > points {
				best, points = c, p
			}
		}
	}
	if points < 3 {
		return ""
	}
	return best
}

var (
	codeBefore  = regexp.MustCompile(`\b\w*(code|kennwort|passwort|password|passcode|pin|otp)\b\W{0,3}(lautet|ist|is|:)?\W{0,4}$`)
	countWord   = regexp.MustCompile(`^ ?(minuten|minutes|min|stunden|hours|std|tage|days|uhr|eur|euro|€|%|jobs|neue)\b`)
	phoneBefore = regexp.MustCompile(`(tel\S*|phone|call us at|rufen\D*|fax\S*|\+\d*|\d) ?$`)
)

// asCode normalizes a token that could be a one-time code: 4 to 10 digits, also in groups, or 6 to 12 letters and
// digits mixed as no word is.
func asCode(t string) (string, bool) {
	digits, upper, lower := 0, 0, 0
	for i, r := range t {
		switch {
		case unicode.IsDigit(r):
			digits++
		case unicode.IsUpper(r):
			if i > 0 {
				upper++
			}
		case unicode.IsLower(r):
			lower++
		}
	}
	letters := len(t) - digits - strings.Count(t, " ") - strings.Count(t, "-")
	if letters == 0 {
		if digits < 4 || digits > 10 {
			return "", false
		}
		return strings.ReplaceAll(t, " ", ""), true
	}
	if n := len(t); n < 5 || n > 14 || strings.Contains(t, " ") {
		return "", false
	}
	// "R-10442" is a job number, "h7Kq2MpX" a code, "SuccessFactors" a name.
	if t[1] == '-' {
		return "", false
	}
	return t, digits > 0 && (digits < len(t)-1)
}

// pickLink finds the link that confirms: the one whose address or text says so, else the only one that is not for
// something else.
func pickLink(body string, links []mail.Link) string {
	for _, at := range urlRx.FindAllString(body, 50) {
		at = strings.TrimRight(at, ".,;:!?")
		if !slices.ContainsFunc(links, func(l mail.Link) bool { return l.URL == at }) {
			links = append(slices.Clip(links), mail.Link{URL: at})
		}
	}
	var rest []string
	for _, l := range links {
		u, err := url.Parse(l.URL)
		if err != nil || u.Scheme != "https" || otherPath.MatchString(u.Host+u.Path) {
			continue
		}
		label := strings.Join(sentences(l.Label), " ")
		if confirmPath.MatchString(u.RequestURI()) || confirmPath.MatchString(label) || strings.Contains(label, "bestaetigen") {
			return l.URL
		}
		if !slices.Contains(rest, l.URL) {
			rest = append(rest, l.URL)
		}
	}
	if len(rest) == 1 {
		return rest[0]
	}
	return ""
}
