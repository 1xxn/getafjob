package answers

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Consents are read by what they ask for. The user's mandate covers what an application cannot go out without: the
// privacy notice, the terms of the form, that the data is true, and notices that ask for nothing. Keeping the data for
// later jobs follows the user's own choice (preferences.talent_pool). Everything that goes further (marketing, text
// messages, background checks, recordings, agreements, signatures) is not covered and goes to the user.

// Consent is what a confirmation in a form is about.
type Consent string

// Consents.
const (
	ConsentNone    Consent = ""
	ConsentPrivacy Consent = "privacy" // processing of the data for this application, privacy notice
	ConsentTerms   Consent = "terms"   // terms of use of the form or career site
	ConsentTruth   Consent = "truth"   // the data is true and complete
	ConsentNotice  Consent = "notice"  // an information to take note of, without any promise
	ConsentLater   Consent = "later"   // keeping the data for later jobs, or writing about them
	ConsentBeyond  Consent = "beyond"  // more than this application needs
)

var (
	// laterRx: the data is kept for other jobs, or the applicant hears about them.
	laterRx = regexp.MustCompile(`\b(talent(en)? ?(pool\w*|community|network|netzwerk)|bewerberpool|future (\w+ ){0,2}(jobs?|roles?|positions?|openings?|opportunit\w*|vacanc\w*|consideration|recruitment\w*|recruiting|applications?|processes)|` +
		`stay in touch|(similar|other) (\w+ )?(jobs?|roles?|positions?|openings?|opportunit\w*|vacanc\w*)|job alerts?|jobalarm|thereafter|` +
		`(zu)?kunftig\w* (\w+ ){0,2}(stellen\w*|position\w*|vakanz\w*)|weitere\w* (berucksichtigung|stellen|positionen|vakanzen)|andere\w* (stellen|positionen|vakanzen)|` +
		`(offres|opportunites|postes) futur\w*|futur\w* (offres|opportunites|postes|oportunidades|vagas|ofertas|vacantes|opportunita|selezioni|posizioni)|vivier|bolsa de (empleo|trabajo)|altre posizioni|toekomstige (vacatures|functies)|` +
		`framtida (tjanster|jobb|rekrytering\w*)|fremtidige (stillinger|jobb?|muligheder|muligheter)|tulevi\w* (tehtav|rekrytoin)\w*)\b`)
	// goneRx: more than this application needs, whatever the user thinks about later jobs.
	goneRx = regexp.MustCompile(`\b(marketing|marketings|markedsforing\w*|marknadsforing\w*|markkinoin\w*|prospection|newsletters?|jobletter|promotion\w*|werb(ung|e\w*)|` +
		`background (check|screening|investigation)|credit (check|report)|drug (test|screen\w*)|criminal|vorstrafe\w*|fuhrungszeugnis|` +
		`record(ing|ings|ed|s)? (of|the|this|my|our|interview\w*)|interview recording|be recorded|aufzeichnung\w*|note ?takers?|transcri(be|bes|bed|ption|ptions|bing)|arbitration|waive\w*|non ?compete|non ?disclosure|nda|confidential information|wettbewerbsverbot|` +
		`electronic signature|electronically sign|undersigned|e ?signature|sign(ed|ature)? electronically|type your (full )?name|typing your|unterschrift|third parties|dritte weiter\w*|` +
		`sms|text messag\w*|whatsapp|photo|foto|bild(er|material)|video)\b`)
	laterAskRx = regexp.MustCompile(`\b(keep|retain\w*|store|storing|contact\w*|e ?mail me|consider\w*|notify|inform\w*|updates?|stay|touch|hear about|aufnehmen|aufgenommen|speicher\w*|gespeichert|kontakt\w*|interessant|pool\w*|processing|berucksichtig\w*)\b`)
	truthRx    = regexp.MustCompile(`\b(true|truthful\w*|accurate|correct|complete and|wahrheitsgem\w*|wahrheitsgetreu\w*|richtig(keit)?|vollstandig(keit)?|korrekt)\b`)
	// affirmRx: the sentence states something the applicant confirms.
	affirmRx  = regexp.MustCompile(`\b(i|we|my|by (submitting|clicking|checking|ticking|applying|continuing)|ich|meine[nrms]?|hiermit|mit (dem )?(absenden|klick|senden))\b`)
	privacyRx = regexp.MustCompile(`\b(privacy|data protection|data processing|personal (data|information)|personally identifiable|gdpr|ccpa|candidate notice|applicant notice|privacyverklaring|privacybeleid|persoonsgegevens|(collect|store|process|use|stores?|processing|storing) (my|your) (\w+ )?(data|information|details)|` +
		`datenschutz\w*|personenbezogen\w*|dsgvo|daten(verarbeitung|schutzhinweis\w*)|(verarbeitung|speicherung|nutzung) (meiner|ihrer|deiner|der) (\w+ )?daten|(meine|ihre|deine) daten|` +
		`politique de confidentialite|donnees personnelles|protection des donnees|rgpd|politica de privacida(de|d)|dados pessoais|datos personales|protec(cion|cao) de (datos|dados)|informativa (sulla|privacy)|dati personali|` +
		`integritetspolicy\w*|personuppgift\w*|personvern\w*|personopplysning\w*|privatlivspolitik\w*|persondata\w*|personlige oplysninger|personoplysning\w*|tietosuoja\w*|henkilotie\w*|polityk\w* prywatnosci|dan(e|ych) osobow\w*)\b`)
	termsRx = regexp.MustCompile(`\b(algemene voorwaarden|conditions (generales|d utilisation)|terminos y condiciones|termini e condizioni|termos (de uso|e condicoes)|vilkar|villkor\w*|kayttoehdo\w*|legal notice|mentions legales|rechtliche hinweise|terms (and conditions|of (use|service))|terms|nutzungsbedingungen|agb|geschaftsbedingungen|teilnahmebedingungen)\b`)
	agreeRx = regexp.MustCompile(`\b(agree\w*|accept\w*|consent\w*|acknowledge\w*|confirm\w*|certify|attest|declare|understand|have read|read and|einverstanden\w*|einwillig\w*|` +
		`(stimme|stimmen)|zustimm\w*|akzeptier\w*|bestatig\w*|versicher\w*|gelesen|gelezen|akkoord|zur kenntnis|taken note|reviewed|erklar\w*|` +
		`j accepte|je (consens|declare|certifie|reconnais)|acepto|he leido|consiento|declaro|concordo|aceito|dichiaro|accetto|acconsento|autorizzo|godkann\w*|samtycker|bekrefter|samtykker|erklaerer|bekraefter|accepterer|hyvaks\w*|lukenut|akceptuje|zgadzam|wyrazam)\b`)
	// demandRx: the text binds the applicant to something, so it is no mere notice.
	demandRx = regexp.MustCompile(`\b(agree\w*|consent\w*|authori[sz]e\w*|must|not (use|share|disclose|record)|prohibit\w*|forbid\w*|permitted|permission|polic(y|ies)|guidelines?|confidential\w*|nda|embargo\w*|sanction\w*|waive\w*|release|liab\w*|certify|terminat\w*|disqualif\w*|salary|references?|relocat\w*|on ?site|office|bound|obligat\w*|comply|commit\w*|einverstanden|verpflicht\w*)\b`)
	bindRx   = regexp.MustCompile(`\b(agree\w*|consent\w*|authori[sz]e\w*|must|waive\w*|release|liab\w*|certify|bound|obligat\w*|commit\w*)\b`)
	// noteOptRx is an option that only takes note; purposeRx a text that only says what questions are for.
	noteOptRx = regexp.MustCompile(`^(acknowledged?|understood|noted|got it|ok(ay)?|i understand|i acknowledge|verstanden|zur kenntnis genommen|i (acknowledge|confirm)( that)? i have (read|received)\b.*)$`)
	purposeRx = regexp.MustCompile(`\b(these|the following|following) (questions?|information) (\w+ )?(is|are|will be) (intended|used|asked|collected)\b`)
	ageRx16   = regexp.MustCompile(`\b(lebensjahr|years of age|years old|volljahrig)\b`)
	// notSharedRx: a promise not to pass data on asks for nothing more.
	notSharedRx = regexp.MustCompile(`\b(nicht an (unbefugte )?dritte weiter\w*|not (be )?(shared|disclosed|passed on|sold) (with|to) (any )?third parties)\b`)
	// refuseRx marks an option that says no, yesRx one that says yes to a consent.
	refuseRx = regexp.MustCompile(`\b(no|not|don t|do not|decline|disagree|refuse|nein|nicht|ablehn\w*|kein\w*)\b`)
	yesRx    = regexp.MustCompile(`^(yes|ja|ok|i (agree|accept|consent|acknowledge|confirm|understand|have read)|agree\w*|accept\w*|acknowledge\w*|confirm\w*|ich (stimme|akzeptiere|bestatige|willige|habe|bin)|einverstanden|zugestimmt|akzeptier\w*|bestatig\w*|gelesen)\b`)
)

// folded is lower case without accents and punctuation, words separated by single spaces.
func folded(s string) string {
	s = strings.NewReplacer("ä", "a", "ö", "o", "ü", "u", "Ä", "a", "Ö", "o", "Ü", "u", "ß", "ss", "é", "e", "è", "e", "ê", "e", "à", "a", "ç", "c",
		"å", "a", "Å", "a", "ø", "o", "Ø", "o", "æ", "ae", "Æ", "ae", "á", "a", "â", "a", "ã", "a", "í", "i", "ì", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ú", "u", "ù", "u", "ñ", "n", "ł", "l", "ś", "s", "ż", "z", "ć", "c", "ą", "a", "ę", "e").Replace(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// ClassifyConsent says what a confirmation is about; ConsentNone for anything that is not one.
func ClassifyConsent(q Question) Consent {
	options := slices.DeleteFunc(slices.Clone(q.Options), func(o string) bool { return folded(o) == "" })
	box := q.Input == "checkbox" || q.Input == "aria_checkbox" || q.Input == "aria_radio"
	text := notSharedRx.ReplaceAllString(folded(q.Label+" "+q.Hint), "")
	if ageRx16.MatchString(text) {
		return ConsentNone // a statement about the person
	}
	if !box && (len(options) == 0 || len(options) > 4) {
		// A line of text below "I have read the privacy notice": it wants a yes in words.
		if q.Input == "text" && len(options) == 0 && statedRx.MatchString(folded(q.Label)) && privacyRx.MatchString(text) && agreeRx.MatchString(text) &&
			!goneRx.MatchString(text) && !laterRx.MatchString(text) {
			return ConsentPrivacy
		}
		return ConsentNone
	}
	offered := folded(strings.Join(options, " "))
	if q.Input == "checkbox_group" || len(options) == 1 {
		text += " " + offered
	}
	privacy, terms := privacyRx.MatchString(text), termsRx.MatchString(text)
	truth := truthRx.MatchString(text) && affirmRx.MatchString(text)
	agree := agreeRx.MatchString(text) || agreeRx.MatchString(offered)
	// What an option offers counts too: "Yes, keep me posted about future jobs".
	consent := agree || privacy || terms || truth
	later := laterRx.MatchString(offered) || laterRx.MatchString(text) && (consent || laterAskRx.MatchString(text))
	gone := goneRx.MatchString(offered) || goneRx.MatchString(text) && (consent || later)
	switch {
	case gone:
		return ConsentBeyond
	case later:
		return ConsentLater
	case len(options) == 1 && noteOptRx.MatchString(folded(options[0])) && !privacy && !terms && !truth && !demandRx.MatchString(text),
		len(options) == 1 && yesRx.MatchString(folded(options[0])) && strings.HasPrefix(text, "i understand ") && !privacy && !truth && !demandRx.MatchString(text),
		purposeRx.MatchString(text) && has(text, `^i (understand|acknowledge)\b`) && !bindRx.MatchString(text) && !truth:
		return ConsentNotice
	case !privacy && !terms && !truth, !agree && !privacy && (!terms || !box):
		return ConsentNone
	case privacy:
		return ConsentPrivacy
	case terms:
		return ConsentTerms
	default:
		return ConsentTruth
	}
}

// statedRx starts a statement of the applicant.
var statedRx = regexp.MustCompile(`^(ich (habe|stimme|akzeptiere|willige)|hiermit|i (have|agree|accept|consent|acknowledge))\b`)

// Mandate accepts the required consents the user's mandate covers.
type Mandate struct{}

// Solve implements Solver.
func (Mandate) Solve(_ context.Context, k Knowledge, qs []Question) ([]*Answer, error) {
	out := make([]*Answer, len(qs))
	if !k.Mandate {
		return out, nil
	}
	for i, q := range qs {
		c := ClassifyConsent(q)
		if !q.Required || c == ConsentNone || c == ConsentBeyond || c == ConsentLater && k.Facts["preferences.talent_pool"] != "true" {
			continue
		}
		if v, ok := accept(q); ok {
			basis := "consent:" + string(c)
			if c == ConsentLater {
				basis = Basis(basis, "fact:preferences.talent_pool")
			}
			out[i] = &Answer{Value: v, Method: MethodConsent, Basis: basis}
		}
	}
	return out, nil
}

// accept is the value that says yes to a consent: the only option that does.
func accept(q Question) (string, bool) {
	if q.Input == "text" && !q.Choice() {
		if german(words(q.Label), "") {
			return "Ja", true
		}
		return "Yes", true
	}
	if !q.Choice() || q.Input == "checkbox" || q.Input == "aria_checkbox" || q.Input == "aria_radio" {
		return "Yes", len(q.Options) < 2 && !refuseRx.MatchString(folded(strings.Join(q.Options, " ")))
	}
	yes := ""
	for _, o := range q.Options {
		f := folded(o)
		if f == "" || refuseRx.MatchString(f) || !yesRx.MatchString(f) && len(q.Options) > 1 && !noteOptRx.MatchString(f) {
			continue
		}
		if yes != "" && yes != o {
			return "", false
		}
		yes = o
	}
	return yes, yes != ""
}
