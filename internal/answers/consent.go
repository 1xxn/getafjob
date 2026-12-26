package answers

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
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
	ConsentRules   Consent = "rules"   // a promise to follow the rules of the interviews: no AI tools, no recording
	ConsentLater   Consent = "later"   // keeping the data for later jobs, or writing about them
	ConsentBeyond  Consent = "beyond"  // more than this application needs
)

var (
	// laterRx: the data is kept for other jobs, or the applicant hears about them.
	laterRx = regexp.MustCompile(`\b((contact|inform|notify|reach out to) (me|you)\b.{0,20}\b(about|regarding|for)\b.{0,40}\b(jobs?|roles?|positions?|opportunit\w*|vacanc\w*|openings?)|(for|over|ueber|fuer) (two|three|\d|zwei|drei) (years|jahre)\b.{0,60}\b(suitable|other|further|openings|jobs|positions|stellen)|suitable (openings|jobs|positions|roles)|talent(en)? ?(pool\w*|community|network|netzwerk)|bewerberpool|future (\w+ ){0,2}(jobs?|roles?|positions?|openings?|opportunit\w*|vacanc\w*|consideration|recruitment\w*|recruiting|applications?|processes)|` +
		`stay in touch|(similar|other) (\w+ )?(jobs?|roles?|positions?|openings?|opportunit\w*|vacanc\w*)|job alerts?|jobalarm|thereafter|` +
		`(zu)?kunftig\w* (\w+ ){0,2}(stellen\w*|position\w*|vakanz\w*)|weitere\w* (berucksichtigung|stellen|positionen|vakanzen)|andere\w* (stellen|positionen|vakanzen)|` +
		`(offres|opportunites|postes) futur\w*|futur\w* (offres|opportunites|postes|oportunidades|vagas|ofertas|vacantes|opportunita|selezioni|posizioni)|vivier|bolsa de (empleo|trabajo)|cvtheque|altre posizioni|toekomstige (vacatures|functies)|` +
		`framtida (tjanster|jobb|rekrytering\w*)|fremtidige (stillinger|jobb?|muligheder|muligheter)|tulevi\w* (tehtav|rekrytoin)\w*)\b`)
	// goneRx: more than this application needs, whatever the user thinks about later jobs.
	goneRx = regexp.MustCompile(`\b(train\w* (of )?(our |the |an? )?(ai|models?|algorithms?|machine learning)|marketing|marketings|markedsforing\w*|marknadsforing\w*|markkinoin\w*|prospection|newsletters?|jobletter|promotion\w*|werb(ung|e\w*)|` +
		`background (check|screening|investigation)|credit (check|report)|drug (test|screen\w*)|criminal|vorstrafe\w*|fuhrungszeugnis|` +
		`record(ing|ings|ed|s)? (of|the|this|my|our|interview\w*)|interview recording|be recorded|aufzeichnung\w*|note ?takers?|transcri(be|bes|bed|ption|ptions|bing)|arbitration|waive\w*|non ?compete|non ?disclosure|nda|confidential information|wettbewerbsverbot|` +
		`electronic signature|electronically sign|undersigned|e ?signature|sign(ed|ature)? electronically|type your (full )?name|typing your|unterschrift|third parties|dritte weiter\w*|` +
		`sms|texts|text messag\w*|whatsapp|photo|foto|bild(er|material)|video)\b`)
	laterAskRx = regexp.MustCompile(`\b(keep|retain\w*|store|storing|contact\w*|e ?mail me|consider\w*|notify|inform\w*|updates?|stay|touch|hear about|aufnehmen|aufgenommen|speicher\w*|gespeichert|kontakt\w*|interessant|pool\w*|processing|berucksichtig\w*)\b`)
	truthRx    = regexp.MustCompile(`\b(true|truthful\w*|accurate|correct|complete and|honest\w*|misleading|false (or|and) \w+ (statements?|information)|falsche\w* angaben|wahrheitsgem\w*|wahrheitsgetreu\w*|correctness|accuracy|truthfulness|richtig(keit)?|vollstandig(keit)?|korrekt)\b`)
	// affirmRx: the sentence states something the applicant confirms.
	affirmRx  = regexp.MustCompile(`\b(i|we|my|everything you|all (the )?(information|details|answers) you|misleading|false (or|and)|falsche\w* angaben|by (submitting|clicking|checking|ticking|applying|continuing)|ich|meine[nrms]?|hiermit|mit (dem )?(absenden|klick|senden))\b`)
	privacyRx = regexp.MustCompile(`\b(privacy|data protection|data processing|personal (data|information)|personally identifiable|gdpr|ccpa|candidate notice|applicant notice|privacyverklaring|privacybeleid|persoonsgegevens|share (my|your|the) (\w+ )?(data|information|details) with (us|the company|our (team|recruiters?|company))|(collect|store|process|use|stores?|keep|save|processing|storing) (my|your) (\w+ )?(data|information|details|documents|application|cv|resume)|` +
		`datenschutz\w*|personenbezogen\w*|dsgvo|daten(verarbeitung|schutzhinweis\w*)|(verarbeitung|speicherung|nutzung) (meiner|ihrer|deiner|der) (\w+ )?daten|(meine|ihre|deine) daten|` +
		`politique de confidentialite|donnees personnelles|protection des donnees|rgpd|politica de privacida(de|d)|dados pessoais|datos personales|protec(cion|cao) de (datos|dados)|informativa (sulla|privacy)|dati personali|` +
		`integritetspolicy\w*|personuppgift\w*|personvern\w*|personopplysning\w*|privatlivspolitik\w*|persondata\w*|personlige oplysninger|personoplysning\w*|tietosuoja\w*|henkilotie\w*|polityk\w* prywatnosci|dan(e|ych) osobow\w*|date(lor|le)? (cu caracter )?personal\w*|politic\w* de confidentialitate|prelucrar\w* datelor)\b`)
	termsRx = regexp.MustCompile(`\b(algemene voorwaarden|conditions (generales|d utilisation)|terminos y condiciones|termini e condizioni|termos (de uso|e condicoes)|vilkar|villkor\w*|kayttoehdo\w*|legal notice|mentions legales|rechtliche hinweise|terms (and conditions|of (use|service))|terms|nutzungsbedingungen|agb|geschaftsbedingungen|teilnahmebedingungen)\b`)
	agreeRx = regexp.MustCompile(`\b(agree\w*|accept\w*|consent\w*|acknowledge\w*|confirm\w*|certify|attest|declare|understand|have read|read and|einverstanden\w*|einwillig\w*|` +
		`(stimme|stimmen)|zustimm\w*|akzeptier\w*|bestatig\w*|versicher\w*|gelesen|gelezen|akkoord|zur kenntnis|taken note|reviewed|erklar\w*|` +
		`j accepte|je (consens|declare|certifie|reconnais)|acepto|he leido|consiento|declaro|concordo|aceito|dichiaro|accetto|acconsento|autorizzo|godkann\w*|samtycker|bekrefter|samtykker|erklaerer|bekraefter|accepterer|hyvaks\w*|lukenut|akceptuje|zgadzam|wyrazam|sunt de acord|imi dau acordul|am citit)\b`)
	// demandRx: the text binds the applicant to something, so it is no mere notice.
	demandRx = regexp.MustCompile(`\b(agree\w*|consent\w*|authori[sz]e\w*|must|not (use|share|disclose|record)|prohibit\w*|forbid\w*|permitted|permission|polic(y|ies)|guidelines?|confidential\w*|nda|embargo\w*|sanction\w*|waive\w*|release|liab\w*|certify|terminat\w*|(not|no|unable|cannot) (\w+ ){0,4}sponsor\w*|disqualif\w*|salary|references?|relocat\w*|on ?site|office|bound|obligat\w*|comply|commit\w*|einverstanden|verpflicht\w*)\b`)
	bindRx   = regexp.MustCompile(`\b(agree\w*|consent\w*|authori[sz]e\w*|must|waive\w*|release|liab\w*|certify|bound|obligat\w*|commit\w*)\b`)
	// noticeRxs: a box under a plain information about what happens next.
	noticeRxs = regexp.MustCompile(`\b(confirmation (message|e ?mail)|(check|look (at|in)) your (spam|junk)|spam (filter|folder|ordner)|next steps|you will (hear|receive)|we will (contact|get back|reply|respond)|you may be asked)\b`)
	// noteOptRx is an option that only takes note; purposeRx a text that only says what questions are for.
	noteOptRx = regexp.MustCompile(`^(acknowledged?( confirm)?|understood|noted|got it|ok(ay)?|i understand|i acknowledge|verstanden|zur kenntnis genommen|i (acknowledge|confirm)( that)? i have (read|received)\b.*)$`)
	purposeRx = regexp.MustCompile(`\b(these|the following|following) (questions?|information) (\w+ )?(is|are|will be) (intended|used|asked|collected)\b`)
	ageRx16   = regexp.MustCompile(`\b(lebensjahr|years of age|years old|volljahrig)\b`)
	notDoneRx = regexp.MustCompile(`^i (have not|haven t|do not|don t|am not|will not) (read|agree|accept|consent|acknowledge)|^ich (habe|stimme|akzeptiere) .*\bnicht\b`)
	// factRx16 asks whether something is so, askedRx16 whether the applicant agrees.
	factRx16 = regexp.MustCompile(`^(do|does|did|have|has|are|is|were|was) (you|there|any|your|a)\b`)
	// selfRx states something about the applicant that no mandate covers, whatever consent stands beside it.
	selfRx = regexp.MustCompile(`\b(confirm|acknowledge|agree|certify) (that )?you (are|have|did|do|will) (not|never)\b|\bi (am|m|will be) (at least|over|not|currently|legally|fully|eligible|authori[sz]ed|able|based|located|a |an |the )|\bi (possess|hold|meet|reside|live|speak|have (never|no|at least|the right|a valid|\d))\b|\bich (bin (mindestens|nicht|derzeit)|wohne|besitze|verfuege|erfuelle|habe (kein|noch nie))\w*\b`)
	// inquiresRx lets the employer ask others about the applicant, which the statement on checks covers.
	inquiresRx = regexp.MustCompile(`\bauthori[sz]e\w*\b.{0,120}\b(verify|verification|obtain|contact|investigat\w*|references?|inquir\w*|release)\b`)
	askedRx16  = regexp.MustCompile(`\b(agree\w*|consent\w*|accept\w*|acknowledge\w*|understand|confirm|read|okay|ok|happy|comfortable|willing|allow|permit|permission|authori[sz]e|give|grant|interested|want|wish|like|aware|fine|open)\b`)
	pastRx16   = regexp.MustCompile(`^(do you have|are there|gibt es|hast du) .*\b(concerns?|questions?|objections?|worries|fragen|bedenken)\b|^(have you|did you|do you have (any )?(\w+ )?experience|are you familiar|hast du|haben sie)\b.*\b(implement\w*|work\w*|built|build|design\w*|manag\w*|handl\w*|experience|familiar|used|gearbeitet|erfahrung)\b`)
	// notSharedRx: a promise not to pass data on asks for nothing more.
	notSharedRx = regexp.MustCompile(`\b(nicht an (unbefugte )?dritte weiter\w*|not (be )?(shared|disclosed|passed on|sold) (with|to) (any )?third parties)\b`)
	// machineRx: the employer reads the application with the help of AI, which is one way to process it.
	machineRx = regexp.MustCompile(`\b(ai|artificial intelligence|automated)\b.{0,120}\b(review\w*|evaluat\w*|screen\w*|summari\w*|assess\w*|reading)\b.{0,60}\b(applications?|candidacy|candidates?|resumes?|profiles?)\b`)
	// ruleRx is a rule for the interviews, ownWorkRx a statement on how the application itself was made: only the
	// applicant can give that one.
	ruleRx    = regexp.MustCompile(`\b(policy|rules|guidelines?|do not use|not (use|record)|prohibit\w*|forbid\w*|do not have permission|without permission)\b`)
	talkRx    = regexp.MustCompile(`\b(interviews?|recruitment process|recruiting process|selection process|hiring process)\b`)
	ownWorkRx = regexp.MustCompile(`\b(own (work|words)|written (by|without)|submit\w*|attest\w*|personally (completed|written|answered)|policy for applications?|materials?|my answers|cover letter|resume)\b`)
	bindingRx = regexp.MustCompile(`\b(marketing|promotion\w*|arbitration|waive\w*|non ?disclosure|nda|signature|electronically|undersigned|type your|sms|text messag\w*|whatsapp|photo|background|credit|drug|criminal|third parties|train\w*|deepfake)\b`)
	// offerRx are messages nobody needs for an application. Without the user's word the answer is no.
	offerRx = regexp.MustCompile(`\b(marketing|promotion\w*|newsletters?|sms|texts|text messag\w*|whatsapp|werbung|werbe\w*)\b`)
	// refuseRx marks an option that says no, yesRx one that says yes to a consent.
	refuseRx = regexp.MustCompile(`\b(no|not|don t|do not|decline|disagree|refuse|nein|nicht|ablehn\w*|kein\w*)\b`)
	yesRx    = regexp.MustCompile(`^(yes|ja|ok|i (agree|accept|consent|acknowledge|confirm|understand|have read)|agree\w*|accept\w*|acknowledge\w*|confirm\w*|ich (stimme|akzeptiere|bestatige|willige|habe|bin)|einverstanden|zugestimmt|akzeptier\w*|bestatig\w*|gelesen)\b`)
)

// folded is lower case without accents and punctuation, words separated by single spaces.
func folded(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(foreign.Replace(strings.NewReplacer("ß", "ss").Replace(s))) {
		switch {
		case unicode.Is(unicode.Mn, r): // the accent of the letter before
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// ClassifyConsent says what a confirmation is about; ConsentNone for anything that is not one.
func ClassifyConsent(q Question) Consent {
	if words(q.Label) == "" {
		return ConsentNone // a line of dashes: nobody knows what the box says
	}
	options := slices.DeleteFunc(slices.Clone(q.Options), func(o string) bool { return folded(o) == "" })
	box := q.Input == "checkbox" || q.Input == "aria_checkbox" || q.Input == "aria_radio"
	text := notSharedRx.ReplaceAllString(folded(q.Label+" "+q.Hint), "")
	if own := folded(asking(q.Label)); ageRx16.MatchString(text) || pastRx16.MatchString(own) || factRx16.MatchString(own) && !askedRx16.MatchString(own) {
		return ConsentNone // a statement about the person, or a question about what they have done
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
	if notDoneRx.MatchString(folded(q.Label)) || has(text, `\b(matters|is (very )?important|is key)\b`) && !box || strings.HasSuffix(strings.TrimSpace(q.Label), "?") && !agreeRx.MatchString(text) && !agreeRx.MatchString(offered) && !laterRx.MatchString(text) && len(options) != 1 && !box {
		return ConsentNone // "I have not read it", "Do you know our privacy policy by heart?"
	}
	if len(options) == 1 && noteOptRx.MatchString(folded(options[0])) && privacyRx.MatchString(folded(q.Label)) && len(strings.Fields(q.Label)) <= 6 {
		return ConsentPrivacy // taking note of a notice, whatever it goes on to say below
	}
	privacy, terms := privacyRx.MatchString(text), termsRx.MatchString(text)
	truth := truthRx.MatchString(text) && affirmRx.MatchString(text)
	agree := agreeRx.MatchString(match(`\bconfirmation (message|e ?mail|mail)\b|\breceive (this|the|a) confirmation\b`).ReplaceAllString(text, "")) || agreeRx.MatchString(offered)
	// What an option offers counts too: "Yes, keep me posted about future jobs".
	consent := agree || privacy || terms || truth
	later := laterRx.MatchString(offered) || laterRx.MatchString(text) && (consent || laterAskRx.MatchString(text))
	if agree && !laterRx.MatchString(text) && !bindingRx.MatchString(text) && !ownWorkRx.MatchString(text) {
		switch {
		case machineRx.MatchString(text) && !has(text, `\b(interviews?|record\w*|transcri\w*)\b`):
			if !has(folded(q.Label+" "+offered), `\bconsent\w*\b`) {
				return ConsentNotice // that they do so; agreeing to a verdict by a machine is another matter
			}
		case !privacy && ruleRx.MatchString(text) && talkRx.MatchString(text) && !has(text, `\b(we|our team|us) (\w+ )?(record|transcribe)|notetaker|consent to\b`):
			return ConsentRules
		}
	}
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
	case box && len(options) == 0 && !agree && !privacy && !terms && !truth && noticeRxs.MatchString(text) && !demandRx.MatchString(text):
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

// asking is the sentence of a label that asks, or the label.
func asking(label string) string {
	for _, s := range slices.Backward(sentences(label)) {
		if strings.Contains(s, "?") {
			return s
		}
	}
	return label
}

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
		if q.Required && c == ConsentBeyond && offerRx.MatchString(folded(q.Label)) {
			if v, ok := refuse(q); ok {
				out[i] = &Answer{Value: v, Method: MethodConsent, Basis: "consent:none"}
			}
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(q.Label), "?") && stated(words(q.Label)) {
			continue // a matter the user has or has not settled themselves, such as recorded interviews
		}
		if c == ConsentRules && k.Facts["statement.interview_rules"] != "agree" {
			continue // the mandate promises nothing about how the user behaves
		}
		if said := folded(q.Label); selfRx.MatchString(said) || inquiresRx.MatchString(said) && k.Facts["statement.checks"] != "agree" {
			continue
		}
		if !q.Required || c == ConsentNone || c == ConsentBeyond || c == ConsentLater && k.Facts["preferences.talent_pool"] != "true" {
			continue
		}
		if v, ok := accept(q); ok {
			basis := "consent:" + string(c)
			switch c {
			case ConsentRules:
				basis = "fact:statement.interview_rules"
			case ConsentLater:
				basis = Basis(basis, "fact:preferences.talent_pool")
			default:
			}
			out[i] = &Answer{Value: v, Method: MethodConsent, Basis: basis}
		}
	}
	return out, nil
}

// refuse is the plain no of a yes/no question.
func refuse(q Question) (string, bool) {
	if len(q.Options) != 2 || !slices.ContainsFunc(q.Options, func(o string) bool { return stance(words(o)) > 0 }) {
		return "", false
	}
	return read(q, "").only(func(_ int, o string) bool { return has(o, `^(no|nein)$`) })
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
