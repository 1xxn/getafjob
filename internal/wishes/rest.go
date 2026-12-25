package wishes

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// rest is what of a part nobody has understood yet.
type rest struct {
	t    text
	p    part
	s    []byte // the folded part with what was understood blanked
	full bool   // something was there at all
}

func newRest(t text, p part) *rest {
	return &rest{t: t, p: p, s: []byte(t.of(p)), full: strings.TrimSpace(t.of(p)) != ""}
}

func (r *rest) folded() string { return string(r.s) }
func (r *rest) any() bool      { return r.full }

func (r *rest) cut(from, to int) {
	for i := from; i < to; i++ {
		r.s[i] = ' '
	}
}

func (r *rest) cutPart(p part) { r.cut(p.from-r.p.from, p.to-r.p.from) }
func (r *rest) clear()         { r.cut(0, len(r.s)) }

func (r *rest) original(from, to int) string { return r.t.said(part{r.p.from + from, r.p.from + to}) }

// place finds a place in what is left.
func (r *rest) place(rd *reader) (part, string, bool) {
	t := rd.t
	masked := t
	masked.folded = t.folded[:r.p.from] + string(r.s) + t.folded[r.p.to:]
	look := reader{t: masked}
	return look.placeAt(r.p, false)
}

var wordRx = regexp.MustCompile(`[a-z0-9€%+#.'-]+`)

// content returns the stretches of words that are no fillers.
func (r *rest) content() []part {
	var out []part
	for _, at := range wordRx.FindAllIndex(r.s, -1) {
		w := strings.Trim(string(r.s[at[0]:at[1]]), ".'-")
		if w == "" || fillers[w] {
			continue
		}
		out = append(out, part{at[0], at[1]})
	}
	return out
}

func (r *rest) words() []string {
	var out []string
	for _, p := range r.content() {
		if w := r.original(p.from, p.to); w != "" {
			out = append(out, w)
		}
	}
	return out
}

func (r *rest) foldedWords() []string {
	var out []string
	for _, p := range r.content() {
		out = append(out, string(r.s[p.from:p.to]))
	}
	return out
}

// title returns the job title in what is left, as written: "Senior Go Entwickler".
func (r *rest) title() string {
	ps := r.content()
	if len(ps) == 0 {
		return ""
	}
	name := r.original(ps[0].from, ps[len(ps)-1].to)
	if len(strings.Fields(name)) > 6 || !vocab.IsKnownRole(name) {
		return ""
	}
	if strings.ToLower(name) == name {
		name = strings.Join(mapped(strings.Fields(name), capital), " ")
	}
	return plural(name)
}

func mapped(in []string, f func(string) string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = f(s)
	}
	return out
}

// plural takes the plural off the usual role nouns: "Backend Developers" is one title.
func plural(s string) string {
	return regexp.MustCompile(`(?i)\b(developer|engineer|architect|administrator|analyst|scientist|manager|tester)s\b`).ReplaceAllString(s, "$1")
}

// skills takes the technologies out of what is left.
func (r *rest) skills() []string {
	var out []string
	ps := r.content()
	for i := 0; i < len(ps); i++ {
		for n := min(3, len(ps)-i); n > 0; n-- {
			name := r.original(ps[i].from, ps[i+n-1].to)
			tech, ok := skillNamed(name)
			if !ok {
				continue
			}
			if !slices.Contains(out, tech) {
				out = append(out, tech)
			}
			r.cut(ps[i].from, ps[i+n-1].to)
			i += n - 1
			break
		}
	}
	return out
}

func skillNamed(name string) (string, bool) {
	key := strings.TrimSpace(vocab.Normalize(name))
	for _, s := range vocab.Skills {
		if strings.TrimSpace(vocab.Normalize(s.Name)) == key || slices.ContainsFunc(s.Aliases, func(a string) bool { return strings.TrimSpace(vocab.Normalize(a)) == key }) {
			return s.Name, true
		}
	}
	return "", false
}

// company returns the employer in what is left: after a preposition ("not at Acme"), with a legal form, or as the
// next one of a list.
func (r *rest) company(list bool) (string, bool) {
	s := r.folded()
	from := -1
	if m := companyRx.FindStringIndex(s); m != nil {
		from = m[1]
	} else if m := regexp.MustCompile(`^(?:bei|zu|zur|zum|at|to|fuer|for) `).FindStringIndex(s); m != nil {
		from = m[1]
	}
	if from < 0 && (list || legalRx.MatchString(s)) {
		if ps := r.content(); len(ps) > 0 {
			from = ps[0].from
		}
	}
	if from < 0 {
		return "", false
	}
	to := from
	for _, at := range wordRx.FindAllIndex(r.s, -1) {
		if at[0] < from {
			continue
		}
		filler := fillers[string(r.s[at[0]:at[1]])]
		name := r.original(at[0], at[1])
		if name == "" || filler && (to == from || !unicode.IsUpper([]rune(name)[0])) {
			break
		}
		if !unicode.IsUpper([]rune(name)[0]) && !unicode.IsDigit([]rune(name)[0]) && to == from {
			break
		}
		to = at[1]
	}
	name := r.original(from, to)
	if to == from || name == "" {
		return "", false
	}
	r.cut(from, to)
	return name, true
}
