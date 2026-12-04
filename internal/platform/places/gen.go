//go:build ignore

// gen writes places.tsv.gz from the GeoNames dumps of Germany, Austria and Switzerland (CC BY 4.0,
// https://www.geonames.org). Download DE.zip, AT.zip and CH.zip from https://download.geonames.org/export/dump/ and
// the files of the same names from .../dump/alternatenames/, unpack each into a folder of its own and run
//
//	go run gen.go -places DE/DE.txt,AT/AT.txt,CH/CH.txt -names alt-DE/DE.txt,alt-AT/AT.txt,alt-CH/CH.txt
//
// It keeps the populated places with 1,000 inhabitants or more and the seats of administration, with their names in
// German, English, French and Italian and the untagged ones, but no historic or colloquial names.
package main

import (
	"bufio"
	"compress/gzip"
	"flag"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
)

type place struct {
	id, name, ascii, country string
	lat, lon                 string
	population               int
	de, en                   string // preferred names
	names                    []string
}

func main() {
	placesFiles := flag.String("places", "", "comma-separated GeoNames country dumps")
	namesFiles := flag.String("names", "", "comma-separated alternate name dumps of the same countries")
	out := flag.String("out", "places.tsv.gz", "output file")
	flag.Parse()
	byID := map[string]*place{}
	var order []*place
	for _, f := range strings.Split(*placesFiles, ",") {
		each(f, func(c []string) {
			if len(c) < 15 || c[6] != "P" {
				return
			}
			pop, _ := strconv.Atoi(c[14])
			switch c[7] {
			case "PPLH", "PPLQ", "PPLW", "PPLCH":
				return
			case "PPLC", "PPLA", "PPLA2", "PPLA3":
			default:
				if pop < 1000 {
					return
				}
			}
			p := &place{id: c[0], name: c[1], ascii: c[2], lat: c[4], lon: c[5], country: c[8], population: pop}
			byID[p.id] = p
			order = append(order, p)
		})
	}
	for _, f := range strings.Split(*namesFiles, ",") {
		each(f, func(c []string) {
			if len(c) < 8 {
				return
			}
			p := byID[c[1]]
			lang, name, preferred := c[2], strings.TrimSpace(c[3]), c[4] == "1"
			if p == nil || name == "" || c[6] == "1" || c[7] == "1" { // colloquial, historic
				return
			}
			switch lang {
			case "de", "en":
				if (preferred || (lang == "de" && p.de == "") || (lang == "en" && p.en == "")) && !strings.ContainsAny(name, "\t|") {
					if lang == "de" && (preferred || p.de == "") {
						p.de = name
					}
					if lang == "en" && (preferred || p.en == "") {
						p.en = name
					}
				}
			case "fr", "it", "":
			default:
				return
			}
			p.names = append(p.names, name)
		})
	}
	w, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	z, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		log.Fatal(err)
	}
	b := bufio.NewWriter(z)
	fmt.Fprintln(b, "# Populated places of Germany, Austria and Switzerland from GeoNames (https://www.geonames.org), CC BY 4.0.")
	fmt.Fprintln(b, "# id\tGerman name\tEnglish name\tcountry\tlatitude\tlongitude\tpopulation\tother names")
	for _, p := range order {
		// "Stolberg, Rheinland" becomes "Stolberg (Rheinland)": the tag input splits entries at commas.
		de, en := bracket(or(p.de, p.name)), bracket(or(p.en, or(p.de, p.name)))
		var names []string
		for _, n := range append([]string{p.name, p.ascii}, p.names...) {
			if n != de && n != en && !strings.ContainsAny(n, "\t|") && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		fmt.Fprintf(b, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n", p.id, de, en, p.country, p.lat, p.lon, p.population,
			strings.Join(names, "|"))
	}
	if err := b.Flush(); err != nil {
		log.Fatal(err)
	}
	if err := z.Close(); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	log.Printf("%d places", len(order))
}

func bracket(s string) string {
	if head, tail, ok := strings.Cut(s, ", "); ok && !strings.Contains(tail, ",") {
		return head + " (" + tail + ")"
	}
	return strings.ReplaceAll(s, ",", "")
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func each(path string, fn func([]string)) {
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 1<<20), 1<<24)
	for s.Scan() {
		fn(strings.Split(s.Text(), "\t"))
	}
	if err := s.Err(); err != nil {
		log.Fatal(err)
	}
}
