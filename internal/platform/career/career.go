// Package career adds up the years someone has worked in their profession, so that the profile, the letters and the forms
// all say the same number.
package career

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Position is a station of a CV; its dates are YYYY-MM, MM/YYYY or YYYY.
type Position struct {
	Title, Start, End string
	Current           bool
}

var (
	// learningRx are positions people hold to learn or beside their studies.
	learningRx = regexp.MustCompile(`(?i)(^|[^\pL])(` +
		`werk(s)?student(in)?|werksstudierende[rn]?|werkstudierende[rn]?|student(in|en)?job|studentische[rn]? (hilfskraft|mitarbeiter(in)?|aushilfe|besch(ä|ae)ftigte[rn]?|t(ä|ae)tigkeit)|studentische hilfskr(ä|ae)fte|wissenschaftliche hilfskraft|hiwi|` +
		`(working|dual|phd|doctoral|master'?s?|bachelor'?s?|graduate|undergraduate|exchange|visiting) student|student (assistant|worker|employee|job|developer|engineer|trainee|research(er)?( assistant)?|teaching assistant|consultant|programmer)|student(in)?$|` +
		`intern|internship|interns|(pflicht|sch(ü|ue)ler|auslands|studien|vor|orientierungs)?praktik(um|ant|antin)|praxis(semester|phase)|internship semester|placement student|industrial placement|co-?op( student)?|` +
		`trainee|traineeship|volont(ä|ae)r(in)?|volontariat|apprentice|apprenticeship|azubi|auszubildende[rn]?|ausbildung|berufsausbildung|lehrling|lehre|umschulung|umsch(ü|ue)ler(in)?|retraining|bootcamp|weiterbildung|` +
		`dual(es|er|e)? (studium|student(in)?|studierende[rn]?)|studium|diplomand(in)?|masterand(in)?|bachelorand(in)?|(master|bachelor|diplom)(arbeit|thesis)|(master'?s?|bachelor'?s?) thesis|thesis|abschlussarbeit|` +
		`ferien(job|arbeit)|nebenjob|studentenjob|aushilfsjob|minijob)($|[^\pL])`)
	// aboutLearnersRx are professional positions that have such a word in their name.
	aboutLearnersRx = regexp.MustCompile(`(?i)(internship|intern|trainee|apprenticeship|apprentice|graduate student|weiterbildung|ausbildung|thesis|bootcamp)s?[ -](program(me)?|coordinat\w*|manage(r|ment)|lead|trainer|instructor|supervis\w*|leit\w+|verantwort\w*|referent\w*)|` +
		`(leit\w+|verantwort\w*|referent\w*|head|manager|lead|director|teacher|trainer|instructor|supervisor|mentor)( der| des| of| for| für| in der| -)? (internships?|interns|trainees?|apprentices(hips)?|ausbildung|weiterbildung|bootcamp)|intern (und|&|/|\+) extern|intern/extern`)
)

// Professional reports whether a position counts as professional experience: no student job, internship, training or study.
func Professional(title string) bool {
	return !learningRx.MatchString(aboutLearnersRx.ReplaceAllString(strings.Join(strings.Fields(title), " "), " "))
}

// Years are the full years the professional positions cover together, overlaps counted once. A position with a month
// counts its end month; a year alone ends in January of that year ("2019 - 2021" is two years). ok is false when a date of
// one of them cannot be read or none is left, so nothing is guessed.
func Years(ps []Position, now time.Time) (years int, ok bool) {
	type span struct{ from, to int }          // to is exclusive
	today := now.Year()*12 + int(now.Month()) // the current month counts
	var spans []span
	for _, p := range ps {
		if !Professional(p.Title) {
			continue
		}
		from, ok := month(p.Start)
		if !ok {
			return 0, false
		}
		to := today
		if !p.Current {
			if to, ok = month(p.End); !ok {
				return 0, false
			}
			if len(strings.TrimSpace(p.End)) > len("2006") {
				to++
			}
			to = min(to, today) // a contract end ahead counts until now
		}
		if from < 1950*12 || to <= from {
			return 0, false
		}
		spans = append(spans, span{from, to})
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	months, end := 0, 0
	for _, s := range spans {
		if from := max(s.from, end); s.to > from {
			months += s.to - from
			end = s.to
		}
	}
	return months / 12, len(spans) > 0
}

// month reads YYYY-MM, MM/YYYY or YYYY as months since year 0; a year alone is its January.
func month(s string) (int, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01", "2006", "1/2006", "1.2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Year()*12 + int(t.Month()) - 1, true
		}
	}
	return 0, false
}

const words = `ein|eine|einem|einer|einen|zwei|drei|vier|fünf|sechs|sieben|acht|neun|zehn|elf|zwölf|dreizehn|vierzehn|fünfzehn|sechzehn|siebzehn|achtzehn|neunzehn|zwanzig|` +
	`one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty`

var (
	numbers = map[string]int{"eine": 1, "einem": 1, "einer": 1, "einen": 1}
	// statedRx: "sieben Jahre Berufserfahrung", "over 10 years of professional experience", "7+ years' experience".
	statedRx = regexp.MustCompile(`(?i)(?:^|[^\pL\d.,-])(\d{1,2}|` + words + `)\s?\+?[ -](?:jahre?n?|years?)['’]?s?(?:lange[rn]?)?\s+(?:of |an )?((?:[\pL-]+ ){0,3}?)(?:berufserfahrung|berufspraxis|erfahrung|experience)(\s+(?:\pL+\s+)?(?:mit|with|in|im|using|als|as)\s+[^.;,\n]*)?`)
	// ofAllRx are words in front of "experience" that leave it the whole career.
	ofAllRx = regexp.MustCompile(`(?i)^((relevant|solid|proven|hands-on|practical|full-time|professional|work|working|industry|job|einschlägige[rn]?|praktische[rn]?|fundierte[rn]?|berufliche[rn]?|beruflicher|relevante[rn]?|umfassende[rn]?|breite[rn]?|langjährige[rn]?|it|the|der|total|overall|combined)[ -]?)*$`)
)

func init() {
	for i, w := range strings.Split(words, "|")[5:24] {
		numbers[w] = i + 2
	}
	for i, w := range strings.Split(words, "|")[24:] {
		numbers[w] = i + 1
	}
	numbers["ein"] = 1
}

// roleRx is a sentence about the person up to the number: "Backend engineer with over".
var roleRx = regexp.MustCompile(`(?i)(engineer|developer|programmer|administrator|architect|analyst|consultant|scientist|manager|designer|tester|specialist|lead|entwickler|ingenieur|architekt|berater|spezialist|informatiker|leiter)(in)?[^.;\n]{0,40}\b(with|mit)( \pL+){0,2}\s*$`)

// Stated is the experience a text such as the summary of a CV states for the person: "Backend engineer with seven years of
// experience". whole is false when the sentence goes on with one thing only ("in Go"): narrow says so for what follows.
// "5 years of experience with Go" alone says nothing about the person's career. years is 0 without a statement.
func Stated(text string, narrow func(string) bool) (years int, whole bool) {
	for _, m := range statedRx.FindAllStringSubmatchIndex(text, -1) {
		group := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		n, err := strconv.Atoi(group(1))
		if err != nil {
			n = numbers[strings.ToLower(group(1))]
		}
		if !ofAllRx.MatchString(group(2)) || n < 1 || n > 50 {
			continue
		}
		all := group(3) == "" || !narrow(group(3))
		switch {
		case all && !whole:
			years, whole = n, true
		case all || !whole && roleRx.MatchString(text[:m[2]]):
			years = max(years, n)
		}
	}
	return years, whole
}
