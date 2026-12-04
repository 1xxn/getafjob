// Package places knows the populated places of Germany, Austria and Switzerland with their names in German,
// English, French and Italian and their coordinates (GeoNames, CC BY 4.0, refreshed with gen.go). Everything is
// embedded: no lookup leaves the process (#598).
package places

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

//go:embed places.tsv.gz
var data []byte

// Place is a populated place.
type Place struct {
	ID         int64
	Name       string // German name
	English    string
	Country    string // DE, AT or CH
	Lat, Lon   float64
	Population int
}

// Label is the place's name in the locale (de or en).
func (p Place) Label(locale string) string {
	if locale == "en" {
		return p.English
	}
	return p.Name
}

// minKey is the shortest name that counts: shorter ones are abbreviations and parts of words.
const minKey = 3

// maxWords is the longest name in words ("Neustadt an der Weinstraße").
const maxWords = 6

type index struct {
	places []Place
	byKey  map[string][]int // normalized name to places, most inhabitants first
	keys   []string         // sorted, for prefixes
}

var load = sync.OnceValue(func() *index {
	ix := &index{byKey: map[string][]int{}}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		panic("places: " + err.Error()) // embedded at build time: a broken file is a build error
	}
	s := bufio.NewScanner(z)
	s.Buffer(make([]byte, 64*1024), 1<<20)
	for s.Scan() {
		line := s.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) < 8 {
			continue
		}
		id, _ := strconv.ParseInt(c[0], 10, 64)
		lat, _ := strconv.ParseFloat(c[4], 64)
		lon, _ := strconv.ParseFloat(c[5], 64)
		pop, _ := strconv.Atoi(c[6])
		i := len(ix.places)
		ix.places = append(ix.places, Place{ID: id, Name: c[1], English: c[2], Country: c[3], Lat: lat, Lon: lon, Population: pop})
		names := []string{c[1], c[2]}
		if c[7] != "" {
			names = append(names, strings.Split(c[7], "|")...)
		}
		for _, n := range names {
			for _, k := range keys(n) {
				if !slices.Contains(ix.byKey[k], i) {
					ix.byKey[k] = append(ix.byKey[k], i)
				}
			}
		}
	}
	if err := s.Err(); err != nil {
		panic("places: " + err.Error())
	}
	for k, list := range ix.byKey {
		slices.SortStableFunc(list, func(a, b int) int { return ix.places[b].Population - ix.places[a].Population })
		ix.keys = append(ix.keys, k)
	}
	slices.Sort(ix.keys)
	return ix
})

// keys are the forms a name is found under: normalized ("München" as "muenchen") and with plain vowels for the
// umlauts ("munchen"), as English texts write them.
func keys(name string) []string {
	var out []string
	for _, s := range []string{name, plain.Replace(name)} {
		if k := key(s); len(k) >= minKey && !generic[k] && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// generic are words that district and village names consist of but that job locations use in their own sense
// ("Hamburg Mitte", "vor Ort", "Sachsen" the state).
var generic = map[string]bool{"nord": true, "sued": true, "sud": true, "ost": true, "west": true, "mitte": true,
	"zentrum": true, "innenstadt": true, "altstadt": true, "ort": true, "alle": true, "sachsen": true, "baden": true,
	"stadt": true, "dorf": true, "center": true, "city": true, "land": true, "hessen": true, "bayern": true,
	"tirol": true, "remote": true, "home": true, "office": true, "hybrid": true}

var plain = strings.NewReplacer("ä", "a", "ö", "o", "ü", "u", "Ä", "A", "Ö", "O", "Ü", "U")

func key(s string) string { return strings.TrimSpace(vocab.Normalize(s)) }

// Lookup returns the places called name, most inhabitants first.
func Lookup(name string) []Place {
	ix := load()
	return ix.list(ix.byKey[key(name)])
}

func (ix *index) list(is []int) []Place {
	out := make([]Place, len(is))
	for k, i := range is {
		out[k] = ix.places[i]
	}
	return out
}

// Resolve returns the place someone means by name: the one with most inhabitants of that name, else the first place
// named in it ("München, Bayern").
func Resolve(name string) (Place, bool) {
	if ps := Lookup(name); len(ps) > 0 {
		return ps[0], true
	}
	if found := In(name); len(found) > 0 {
		return found[0][0], true
	}
	return Place{}, false
}

// In returns the places a text such as a job location names, in order: each word belongs to the longest name it is
// part of ("Frankfurt (Oder)" is not Frankfurt am Main), and a name several places carry gives all of them.
func In(text string) [][]Place {
	ix := load()
	words := strings.Fields(vocab.Normalize(text))
	var out [][]Place
	for i := 0; i < len(words); {
		n := min(maxWords, len(words)-i)
		for ; n > 0; n-- {
			if is, ok := ix.byKey[strings.Join(words[i:i+n], " ")]; ok {
				out = append(out, ix.list(is))
				break
			}
		}
		i += max(n, 1)
	}
	return out
}

// Suggest returns up to n places with a name that starts with prefix, most inhabitants first.
func Suggest(prefix string, n int) []Place {
	ix := load()
	k := key(prefix)
	if len(k) < 2 || n <= 0 {
		return nil
	}
	var hits []int
	for i, _ := slices.BinarySearch(ix.keys, k); i < len(ix.keys) && strings.HasPrefix(ix.keys[i], k); i++ {
		for _, p := range ix.byKey[ix.keys[i]] {
			if !slices.Contains(hits, p) {
				hits = append(hits, p)
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b int) int { return ix.places[b].Population - ix.places[a].Population })
	return ix.list(hits[:min(n, len(hits))])
}

// Distance is the great-circle distance between two places in kilometers.
func Distance(a, b Place) float64 {
	const r = 6371.0
	rad := math.Pi / 180
	dLat, dLon := (b.Lat-a.Lat)*rad, (b.Lon-a.Lon)*rad
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(h)))
}

// DefaultRadius is how far from a wanted place a job may be, in kilometers, unless the entry names its own radius.
const DefaultRadius = 30

// MaxRadius bounds a radius an entry names.
const MaxRadius = 300

// Wanted splits a wanted place as a user writes it, "Berlin +50 km", into the place and its radius in kilometers
// (DefaultRadius without one).
func Wanted(entry string) (name string, km int) {
	name, km = strings.TrimSpace(entry), DefaultRadius
	i := strings.LastIndex(name, "+")
	if i < 0 {
		return name, km
	}
	rest := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name[i+1:]), ")"))
	rest = strings.TrimSpace(strings.TrimSuffix(strings.ToLower(rest), "km"))
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 {
		return name, km
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name[:i]), "(")), min(n, MaxRadius)
}
