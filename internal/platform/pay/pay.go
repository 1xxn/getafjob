// Package pay knows what full-time IT jobs usually pay in Germany a year before tax: official medians by occupation.
//
// Source: Statistisches Bundesamt (Destatis), Genesis-Online, table 62361-0034, year 2025, read on 26 December 2026; licence
// Datenlizenz Deutschland Namensnennung 2.0 (www.govdata.de/dl-de/by-2-0), own selection and mapping to titles. The tables of
// the Bundesagentur für Arbeit also know the states, but may only be used commercially with a permission of theirs.
package pay

import (
	"regexp"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Usual is what an occupation pays: half of the people earn more, half earn less.
type Usual struct {
	Field  string // i18n key below pay.field.
	Median int    // EUR a year, with bonuses and the 13th salary
}

// Year is the year the medians are from.
const Year = 2025

// URL is the table they come from.
const URL = "https://genesis.destatis.de/datenbank/online/statistic/62361/table/62361-0034"

// fields in the order they are tried. The occupation (KldB 2010) stands behind each.
var fields = []struct {
	rx *regexp.Regexp
	Usual
}{
	{regexp.MustCompile(` (intern|internship|praktik\w*|werkstudent\w*|working student|apprentice\w*|ausbildung|trainee|student\w*) `), Usual{}},                                                                                     // none
	{regexp.MustCompile(` (engineering manager|development manager|(head|director|vp|vice president|leiter\w*|leitung|teamleit\w*) .{0,20}(engineering|entwicklung|development|softwareentwicklung)) `), Usual{"dev_lead", 110_886}}, // 43494
	{regexp.MustCompile(` (cto|cio|it (manager|director|leiter\w*|leitung)|(head|director|leiter\w*|leitung) .{0,12}(it|infrastructure|informatik)) `), Usual{"it_lead", 120_000}},                                                   // 43194
	{regexp.MustCompile(` (product|project|projekt|produkt|account|sales|marketing) ?(manager\w*|owner|leiter\w*|lead)? `), Usual{}},
	{regexp.MustCompile(` (\w*consultant\w*|\w*berater\w*|(business|system|requirements) ?analyst\w*|systemanaly\w*|requirements engineer\w*) `), Usual{"consulting", 78_500}},                                                                                                                                                                                                                // 432
	{regexp.MustCompile(` (system ?administrat\w*|systemadministrat\w*|administrator\w*|sysadmin|it support|support engineer|helpdesk|service desk) `), Usual{"admin", 67_884}},                                                                                                                                                                                                               // 43343
	{regexp.MustCompile(` (devops|sre|site reliability|platform engineer\w*|cloud (engineer|architect)\w*|infrastructure engineer\w*|network (engineer|architect)\w*|netzwerk\w*|dba|database (engineer|administrator)\w*) `), Usual{"operations", 75_073}},                                                                                                                                   // 433
	{regexp.MustCompile(` (software\w*|developer|\w*entwickler\w*|programm\w*|(backend|back end|frontend|front end|full ?stack|full stack|web|mobile|ios|android|embedded|application|java|python|go|golang|php|c|net|react|javascript|typescript|ruby|rust|scala|kotlin|test automation|qa|machine learning|ml|data|ai) (engineer|developer|architect)\w*) `), Usual{"development", 75_854}}, // 434
}

// inIT is the median of all IT occupations (43), for titles no field names.
var inIT = Usual{"it", 75_840}

// Of returns the usual pay for a job title; ok is false for titles that are not of an IT occupation, and for students.
func Of(title string) (u Usual, ok bool) {
	t := " " + vocab.Normalize(title) + " "
	for _, f := range fields {
		if f.rx.MatchString(t) {
			return f.Usual, f.Median > 0
		}
	}
	return inIT, vocab.IsITJob(title, "")
}
