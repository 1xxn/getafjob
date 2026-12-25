package documents

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Codes of changes to a CV, for the interface.
const (
	ChangeTitle    = "title"    // the title on top is another one of theirs: Values is the title
	ChangeSkills   = "skills"   // moved to the front: the names
	ChangeLines    = "lines"    // lines moved up within their station: what they are about, technologies by name and topics by key
	ChangeLeftOut  = "left_out" // lines of older stations left out: how many
	ChangeLanguage = "language" // the headings are in another language than the lines: the language of the lines
	oldAfter       = 6 * 12     // months after which a station that ended counts as old
	oldLines       = 3          // lines kept of an old station
	maxLines       = 8          // lines kept of any other
	maxAbout       = 4
	maxSkillsMoved = 6
)

// Change says how a CV differs from the profile.
type Change struct {
	Code   string   `json:"code"`
	Values []string `json:"values,omitempty"`
}

// CV is a CV arranged for a job. It holds nothing but what the person gave.
type CV struct {
	Person
	Language string
	Changes  []Change
}

// ArrangeCV puts what a posting asks for first: skills, lines within their station and the title of theirs that is closest.
// Stations stay in the order of their dates; of old ones only the lines closest to the posting are kept.
func ArrangeCV(posting Posting, person Person, now time.Time) CV {
	r := Read(posting)
	return arrange(r, know(person, now), posting, now)
}

func arrange(r Reading, k *known, posting Posting, now time.Time) CV {
	cv := CV{Person: k.Person, Language: k.language(r)}
	cv.Work = make([]Station, len(k.stations))
	add := func(code string, values ...string) {
		if len(values) > 0 {
			cv.Changes = append(cv.Changes, Change{Code: code, Values: values})
		}
	}

	if title := closestTitle(k.Person, r.Role); title != "" && title != cv.Title {
		cv.Title = title
		add(ChangeTitle, title)
	}
	cv.Skills = k.skillsFor(r, posting)
	var moved []string
	for i, s := range cv.Skills[:min(len(cv.Skills), maxSkillsMoved)] {
		if slices.Index(k.Skills, s) > i {
			moved = append(moved, s)
		}
	}
	add(ChangeSkills, moved...)

	about, left := []string{}, 0
	for i, s := range k.stations {
		var ls []scoredLine
		for _, w := range k.works {
			if w.station == i {
				ls = append(ls, scoreLine(w, r, len(ls) == 0))
			}
		}
		before := slices.Clone(ls)
		slices.SortStableFunc(ls, func(a, b scoredLine) int { return cmp.Compare(b.tier, a.tier) })
		for n := range ls {
			if at := slices.IndexFunc(before, func(o scoredLine) bool { return o.text == ls[n].text }); at > n && ls[n].tier > 0 {
				for _, a := range ls[n].about[:min(len(ls[n].about), 2)] {
					if !slices.Contains(about, a) {
						about = append(about, a)
					}
				}
			}
		}
		limit := maxLines
		if sp, ok := s.span(now); ok && !s.Current && now.Year()*12+int(now.Month())-sp.to > oldAfter && i > 0 {
			limit = oldLines
		}
		if len(ls) > limit {
			left += len(ls) - limit
			ls = ls[:limit]
		}
		s.Lines = make([]string, len(ls))
		for n, l := range ls {
			s.Lines[n] = l.text
		}
		cv.Work[i] = s
	}
	left += cv.fit()
	add(ChangeLines, about[:min(len(about), maxAbout)]...)
	if left > 0 {
		add(ChangeLeftOut, strconv.Itoa(left))
	}
	if l := k.linesLanguage(); l != "" && l != cv.Language {
		add(ChangeLanguage, l)
	}
	cv.Education = slices.Clone(cv.Education)
	slices.SortStableFunc(cv.Education, func(a, b School) int { return strings.Compare(b.Start, a.Start) })
	return cv
}

const (
	pageRows = 96 // rows of text on two pages
	rowRunes = 98
)

// fit leaves out lines, those of the oldest stations first, until the CV has room on two pages. It returns how many.
func (cv *CV) fit() int {
	rows := func(s string) int { return 1 + utf8.RuneCountInString(s)/rowRunes }
	total := 14 + rows(cv.Summary) + rows(strings.Join(cv.Skills, ", ")) + 3*len(cv.Education) + len(cv.Certificates)
	for _, s := range cv.Work {
		total += 3
		for _, l := range s.Lines {
			total += rows(l)
		}
	}
	left := 0
	for _, keep := range []int{2, 1, 0} {
		for i := len(cv.Work) - 1; i > 0 && total > pageRows; i-- {
			for s := &cv.Work[i]; len(s.Lines) > keep && total > pageRows; left++ {
				total -= rows(s.Lines[len(s.Lines)-1])
				s.Lines = s.Lines[:len(s.Lines)-1]
			}
		}
	}
	return left
}

type scoredLine struct {
	text  string
	tier  int
	about []string
}

// scoreLine says how close a line is to a posting. Few tiers: small differences are no reason to change the order people chose,
// and what they put first is worth something.
func scoreLine(w work, r Reading, first bool) scoredLine {
	out := scoredLine{text: w.text}
	score := 0.0
	if first {
		score = 1.5
	}
	for _, want := range r.Wants {
		switch {
		case want.weight < 1:
		case want.Kind == KindSkill && slices.Contains(w.skills, want.skill):
			score += want.weight
			out.about = append(out.about, want.Name)
		case want.Kind == KindTopic && w.topics[want.Key]:
			score += want.weight
			out.about = append(out.about, want.Key)
		}
	}
	switch {
	case score >= 6:
		out.tier = 3
	case score >= 3:
		out.tier = 2
	case score >= 1.5:
		out.tier = 1
	}
	return out
}

// skillsFor puts the skills the posting asks for first, the most important ones before the others; the rest keeps its order.
func (k *known) skillsFor(r Reading, posting Posting) []string {
	text := clean(posting.Title + "\n" + posting.Text)
	norm := vocab.Normalize(text)
	weight := func(name string) float64 {
		i := slices.IndexFunc(k.terms, func(t term) bool { return t.norm == strings.TrimSpace(vocab.Normalize(name)) })
		if i < 0 {
			return 0
		}
		best := 0.0
		for _, w := range r.Wants {
			if w.Kind == KindSkill && slices.Contains(k.terms[i].skills, w.skill) {
				best = max(best, w.weight)
			}
		}
		if best == 0 && k.says(text, norm, k.terms[i]) {
			best = 1
		}
		if best < 1 {
			return 0
		}
		return best
	}
	weights := map[string]float64{}
	for _, s := range k.Skills {
		weights[s] = weight(s)
	}
	out := slices.Clone(k.Skills)
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(weights[b], weights[a]) })
	return out
}

// closestTitle is the title of theirs that shares most with the role; empty when none is of the same trade.
func closestTitle(p Person, role Role) string {
	best, most := "", 0
	want := strings.Fields(vocab.ExpandTitle(vocab.Normalize(role.Name)))
	level := words(`junior|working student|werkstudent\w*|intern|praktikant\w*|trainee`)
	for _, t := range append([]string{p.Title}, titlesOf(p.byDate())...) {
		if t == "" || !akin(t, role.Name) || level.MatchString(vocab.Normalize(t)) && !level.MatchString(vocab.Normalize(role.Name)) {
			continue
		}
		n := 1
		for w := range strings.FieldsSeq(vocab.ExpandTitle(vocab.Normalize(t))) {
			if slices.Contains(want, w) && !seniorRx.MatchString(" "+w+" ") {
				n++
			}
		}
		if n > most {
			best, most = t, n
		}
	}
	return best
}

// linesLanguage is the language most lines of the stations are written in.
func (k *known) linesLanguage() string {
	n := map[string]int{}
	for _, w := range k.works {
		n[prose.Language(w.text)]++
	}
	switch {
	case n[prose.German] > n[prose.English]:
		return prose.German
	case n[prose.English] > n[prose.German]:
		return prose.English
	}
	return ""
}
