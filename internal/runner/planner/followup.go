package planner

import (
	"cmp"
	"regexp"
	"slices"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// "If yes, which one?" has nothing to answer after a no. Only the page knows which question it hangs on: the one right
// before it, or before other questions that hang on the same one.

// asked is the last question that stands on its own, with what was said to it.
type asked struct {
	source  string
	yes, no bool
	listed  bool // one of a list was picked, and not "other"
}

func askedOf(f browser.Field, v executor.Value, ok bool) asked {
	if !ok || len(f.Options) == 0 && f.Kind != "text" && f.Kind != "textarea" {
		return asked{}
	}
	out := asked{source: v.Source, listed: len(f.Options) > 0 && !otherOptRx.MatchString(executor.Normalize(v.Text))}
	if i, polar := executor.Match(v.Text, []string{"Yes", "No"}); polar {
		out.yes, out.no = i == 0, i == 1
	}
	return out
}

var (
	otherOptRx = regexp.MustCompile(`^(other|others|andere\w*|sonstige\w*|something else|none)\b`)
	ifOtherRx  = regexp.MustCompile(`^(if|falls|wenn|in case)( you)?( have)?( (selected|chose|chosen|choose|answered|ticked|picked|mentioned|gewaehlt))? (other|andere\w*|sonstige\w*)\b`)
	hangsRx    = regexp.MustCompile(`^(if|falls|wenn|in case)( you)?( have)?( (selected|chose|chosen|choose|answered|ticked|picked|mentioned|gewaehlt))? (other|andere\w*|sonstige\w*)\b|^(\d+ )?(if|falls|wenn|in case)\b.{0,60}?\b(yes|no|not|so|ja|nein|applicable|zutreffend)\b|^(if|falls|wenn) (you )?(answered|selected|ticked|checked) (yes|no)\b`)
	ifSoRx     = regexp.MustCompile(`^(\d+ )?(if|falls|wenn|in case)\b.{0,60}?\b(yes|so|ja|applicable|zutreffend)\b`)
	ifNotRx    = regexp.MustCompile(`^(\d+ )?(if|falls|wenn|in case)\b.{0,60}?\b(no|not|nein)\b`)
)

// afterIfRx is what a question asks once its condition is met.
var afterIfRx = regexp.MustCompile(`(?i)^\W*(?:if|falls|wenn)\b.{0,20}?["“']?\b(?:yes|no|not|so|ja|nein)\b["”']?[^,:?]{0,40}?[,:]\s*(\S.{8,})$`)

// unlocked answers a question whose condition is met as if it stood alone: "If yes, will you need sponsorship?"
func (p *Planner) unlocked(f browser.Field, before asked, pg page) (executor.Value, bool) {
	n := executor.Normalize(cleanLabel(f.Label))
	m := afterIfRx.FindStringSubmatch(f.Label)
	met := before.yes
	if !ifSoRx.MatchString(n) {
		met = ifNotRx.MatchString(n) && before.no
	}
	if m == nil || !met {
		return executor.Value{}, false
	}
	f.Label = m[1]
	v, ok := p.answer(f, pg)
	if ok {
		v, ok = choose(f, v)
	}
	return v, ok
}

// moot answers a question whose condition is not met: "not applicable", where the field takes that.
func (a asked) moot(f browser.Field, language string) (executor.Value, bool) {
	n := executor.Normalize(cleanLabel(f.Label))
	if ifOtherRx.MatchString(n) {
		a.no, a.yes = a.listed, false // "if you selected other, please specify" after another choice
	}
	so, not := ifOtherRx.MatchString(n) || ifSoRx.MatchString(n), ifNotRx.MatchString(n)
	if so && not { // the first of the two is the condition
		so = len(ifSoRx.FindString(n)) < len(ifNotRx.FindString(n))
		not = !so
	}
	if moot := so && a.no || not && a.yes; !moot {
		return executor.Value{}, false
	}
	v := executor.Value{Text: "N/A", Source: a.source}
	switch f.Kind {
	case "text", "textarea", "richtext":
		if f.InputType == "number" || f.InputType == "date" {
			return v, false
		}
		v.Text = cmp.Or(map[string]string{"de": "Nicht zutreffend"}[language], v.Text)
		return v, true
	case "select", "radio", "combobox":
		labels := optionLabels(f)
		if i := slices.IndexFunc(labels, notForMeRx.MatchString); i >= 0 {
			v.Text = labels[i]
			return v, true
		}
	}
	return v, false
}
