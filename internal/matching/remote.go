package matching

import (
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/places"
)

// everywhere are remote locations that cover every region.
var everywhere = terms([]string{"anywhere", "worldwide", "weltweit", "global", "globally"})

// remoteWords mark a location as remote.
var remoteWords = terms([]string{"remote", "home office", "homeoffice", "work from home", "mobiles arbeiten",
	"telearbeit", "fully remote", "distributed"})

// centralTime are postings that name the time zone instead of a region.
var centralTime = terms([]string{"cet", "cest", "mez"})

// area is what a job location says about where one may work: countries, or everywhere. None of both is not said.
type area struct {
	codes []string
	all   bool
	maybe bool // outside codes it is certain that one may not, within them it is not
}

func areaOf(text string) area {
	var a area
	for _, x := range places.JobAreas(text) {
		a.codes = append(a.codes, x.Countries...)
	}
	n := normalize(text)
	if _, ok := anyIn(centralTime, n); ok && len(a.codes) == 0 {
		a.codes = places.FreeMovement
	}
	_, a.all = anyIn(everywhere, n)
	a.all = a.all && len(a.codes) == 0 // "Anywhere in the USA" is not everywhere
	return a
}

// remoteAreas are the places a job may be done from at home; none when it is not remote. The remote mark and the region
// must belong to the same place: in "Munich, Germany; Remote Sweden" Germany is the office, remote is Sweden.
func remoteAreas(location string, remoteJob bool) []area {
	var out []area
	bare := remoteJob
	for _, part := range strings.FieldsFunc(location, func(r rune) bool { return r == ';' || r == '|' || r == '\n' }) {
		chunks := strings.Split(part, ",")
		for i, chunk := range chunks {
			w, ok := anyIn(remoteWords, normalize(chunk))
			if !ok {
				continue
			}
			if strings.TrimSpace(strings.Replace(normalize(chunk), pad(w), " ", 1)) != "" {
				if a := areaOf(chunk); a.all || len(a.codes) > 0 {
					out = append(out, a) // "Remote - Germany", "Germany (Remote)"
					continue
				}
			}
			// only "Remote": the region stands next to it ("Remote, Germany") or is missing
			if a := areaOf(strings.Join(chunks[max(0, i-1):min(len(chunks), i+2)], ", ")); a.all || len(a.codes) > 0 {
				out = append(out, a)
				continue
			}
			bare = true
		}
	}
	if bare && len(out) == 0 {
		out = append(out, areaOf(location))
	}
	return out
}

// home is where a user may work from at home.
type home struct {
	codes  []string // countries; nil when not known
	permit []string // countries whose right to work the user has; nil when not known
}

// newHome reads the regions the user wants and those they may work in. What they may not work in is never part of it.
func newHome(regions, permit []string) home {
	h := home{codes: regionsOf(regions), permit: places.Permitted(permit)}
	switch {
	case h.permit == nil:
	case h.codes == nil:
		h.codes = h.permit
	default:
		h.codes = slices.DeleteFunc(slices.Clone(h.codes), func(c string) bool { return !slices.Contains(h.permit, c) })
	}
	return h
}

// regionsOf reads the regions a user names.
func regionsOf(names []string) []string {
	var out []string
	for _, n := range names {
		if c := places.CountryCode(n); c != "" {
			out = append(out, c)
		} else {
			out = append(out, areaOf(n).codes...)
		}
	}
	return out
}

// reach is how well a place suits a user.
type reach int

const (
	no reach = iota
	unsure
	yes
)

// remote reports whether a user may do a job from home. A job that does not say where is never sure.
func (h home) remote(areas []area) reach {
	best := no
	for _, a := range areas {
		switch {
		case a.all:
			return yes
		case len(a.codes) == 0 || h.codes == nil || a.maybe && overlap(a.codes, h.codes):
			best = max(best, unsure)
		case overlap(a.codes, h.codes):
			return yes
		}
	}
	return best
}

// barred reports that a job is only in countries the user may not work in.
func (h home) barred(codes []string) bool {
	return h.permit != nil && len(codes) > 0 && !overlap(codes, h.permit)
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(c string) bool { return slices.Contains(b, c) })
}
