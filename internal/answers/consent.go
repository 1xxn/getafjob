package answers

import (
	"context"
	"regexp"
	"strings"
	"unicode"
)

// Consents are read by what they ask for. The user's mandate covers what an application cannot go out without: the
// privacy notice, the terms of the form, and that the data is true. Everything that goes further (marketing, talent
// pools, background checks, recordings, signatures) is not covered and goes to the user.

// Consent is what a confirmation in a form is about.
type Consent string

// Consents.
const (
	ConsentNone    Consent = ""
	ConsentPrivacy Consent = "privacy" // processing of the data for this application, privacy notice
	ConsentTerms   Consent = "terms"   // terms of use of the form or career site
	ConsentTruth   Consent = "truth"   // the data is true and complete
	ConsentBeyond  Consent = "beyond"  // more than this application needs
)

var (
	beyondRx = regexp.MustCompile(`\b(marketing|newsletters?|job alerts?|jobalarm|jobletter|promotion\w*|werb(ung|e\w*)|` +
		`talent ?(pool|community|network|netzwerk)|future (\w+ ){0,2}(jobs?|roles?|positions?|openings?|opportunit\w*|vacanc\w*|consideration|recruitment\w*|recruiting|applications?|processes)|stay (in touch|connected)|similar (jobs?|roles?|positions?|vacanc\w*)|other (jobs?|roles?|positions?|openings?|opportunit\w*|vacanc\w*)|` +
		`(zu)?kunftig\w* (\w+ ){0,2}(stellen\w*|position\w*|vakanz\w*)|weitere\w* berucksichtigung|talent ?pool\w*|weitere\w* (stellen|positionen|vakanzen)|andere\w* (stellen|positionen|vakanzen)|bewerberpool|` +
		`background (check|screening|investigation)|credit (check|report)|drug (test|screen\w*)|criminal|vorstrafe\w*|fuhrungszeugnis|` +
		`record(ing|ings|ed|s)? (of|the|this|my|our|interview\w*)|interview recording|be recorded|aufzeichnung\w*|note ?takers?|transcri(be|bes|bed|ption|ptions|bing)|arbitration|waive\w*|non ?compete|wettbewerbsverbot|` +
		`electronic signature|e ?signature|sign(ed|ature)? electronically|unterschrift|third parties|dritte weiter\w*|` +
		`sms|text messages?|whatsapp|photo|foto|bild(er|material)|video|thereafter)\b`)
	truthRx = regexp.MustCompile(`\b(true|truthful\w*|accurate|correct|complete and|wahrheitsgem\w*|wahrheitsgetreu\w*|richtig(keit)?|vollstandig(keit)?|korrekt)\b`)
	// affirmRx: the sentence states something the applicant confirms.
	affirmRx  = regexp.MustCompile(`\b(i|we|my|by (submitting|clicking|checking|ticking|applying|continuing)|ich|meine[nrms]?|hiermit|mit (dem )?(absenden|klick|senden))\b`)
	privacyRx = regexp.MustCompile(`\b(privacy|data protection|data processing|personal (data|information)|personally identifiable|gdpr|ccpa|candidate notice|applicant notice|privacyverklaring|privacybeleid|(collect|store|process|use|stores?|processing|storing) (my|your) (\w+ )?(data|information|details)|` +
		`datenschutz\w*|personenbezogen\w*|dsgvo|daten(verarbeitung|schutzhinweis\w*)|(verarbeitung|speicherung|nutzung) (meiner|ihrer|deiner|der) (\w+ )?daten|(meine|ihre|deine) daten)\b`)
	termsRx = regexp.MustCompile(`\b(terms (and conditions|of (use|service))|terms|nutzungsbedingungen|agb|geschaftsbedingungen|teilnahmebedingungen)\b`)
	agreeRx = regexp.MustCompile(`\b(agree\w*|accept\w*|consent\w*|acknowledge\w*|confirm\w*|certify|attest|declare|understand|have read|read and|einverstanden\w*|einwillig\w*|` +
		`(stimme|stimmen)|zustimm\w*|akzeptier\w*|bestatig\w*|versicher\w*|gelesen|gelezen|akkoord|zur kenntnis|taken note|reviewed|erklar\w*)\b`)
	ageRx16 = regexp.MustCompile(`\b(lebensjahr|years of age|years old|volljahrig)\b`)
	// notSharedRx: a promise not to pass data on asks for nothing more.
	notSharedRx = regexp.MustCompile(`\b(nicht an (unbefugte )?dritte weiter\w*|not (be )?(shared|disclosed|passed on|sold) (with|to) (any )?third parties)\b`)
	// refuseRx marks an option that says no, yesRx one that says yes to a consent.
	refuseRx = regexp.MustCompile(`\b(no|not|don t|do not|decline|disagree|refuse|nein|nicht|ablehn\w*|kein\w*)\b`)
	yesRx    = regexp.MustCompile(`^(yes|ja|ok|i (agree|accept|consent|acknowledge|confirm|understand|have read)|agree\w*|accept\w*|acknowledge\w*|confirm\w*|ich (stimme|akzeptiere|bestatige|willige|habe|bin)|einverstanden|zugestimmt|akzeptier\w*|bestatig\w*|gelesen)\b`)
)

// folded is lower case without accents and punctuation, words separated by single spaces.
func folded(s string) string {
	s = strings.NewReplacer("ä", "a", "ö", "o", "ü", "u", "Ä", "a", "Ö", "o", "Ü", "u", "ß", "ss", "é", "e", "è", "e", "ê", "e", "à", "a", "ç", "c").Replace(s)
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
	choice := q.Input == "checkbox" || q.Input == "aria_checkbox" || q.Input == "aria_radio" || q.Choice() && len(q.Options) <= 4
	if !choice {
		return ConsentNone
	}
	text := notSharedRx.ReplaceAllString(folded(q.Label+" "+q.Hint), "")
	if ageRx16.MatchString(text) {
		return ConsentNone // a statement about the person
	}
	if q.Input == "checkbox_group" || len(q.Options) == 1 {
		text += " " + folded(strings.Join(q.Options, " "))
	}
	privacy, terms := privacyRx.MatchString(text), termsRx.MatchString(text)
	truth := truthRx.MatchString(text) && affirmRx.MatchString(text)
	agree := agreeRx.MatchString(text) || (q.Choice() && agreeRx.MatchString(folded(strings.Join(q.Options, " "))))
	// What an option offers counts too: "Yes, keep me posted about future jobs".
	if beyondRx.MatchString(folded(strings.Join(q.Options, " "))) || agree && beyondRx.MatchString(text) {
		return ConsentBeyond
	}
	if !privacy && !terms && !truth || !agree && !privacy {
		return ConsentNone
	}
	switch {
	case beyondRx.MatchString(text):
		return ConsentBeyond
	case privacy:
		return ConsentPrivacy
	case terms:
		return ConsentTerms
	default:
		return ConsentTruth
	}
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
		if !q.Required || c == ConsentNone || c == ConsentBeyond {
			continue
		}
		if v, ok := accept(q); ok {
			out[i] = &Answer{Value: v, Method: MethodConsent, Basis: Basis("consent:" + string(c))}
		}
	}
	return out, nil
}

// accept is the value that says yes to a consent: the only option that does.
func accept(q Question) (string, bool) {
	if !q.Choice() || q.Input == "checkbox" || q.Input == "aria_checkbox" || q.Input == "aria_radio" {
		return "Yes", len(q.Options) < 2 && !refuseRx.MatchString(folded(strings.Join(q.Options, " ")))
	}
	yes := ""
	for _, o := range q.Options {
		f := folded(o)
		if refuseRx.MatchString(f) || !yesRx.MatchString(f) && len(q.Options) > 1 {
			continue
		}
		if yes != "" && yes != o {
			return "", false
		}
		yes = o
	}
	return yes, yes != ""
}
