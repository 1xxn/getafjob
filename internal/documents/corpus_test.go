package documents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// corpus reads public postings from outside the repository (DOCUMENTS_POSTINGS), where employers' texts stay.
func corpus(t *testing.T) (names []string, postings []Posting) {
	t.Helper()
	dir := os.Getenv("DOCUMENTS_POSTINGS")
	if dir == "" {
		return nil, nil
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var x struct{ Company, Title, Location, Description string }
		if err := json.Unmarshal(b, &x); err != nil {
			t.Fatal(err)
		}
		names = append(names, filepath.Base(f))
		postings = append(postings, Posting{Company: x.Company, Title: x.Title, Location: x.Location, Text: x.Description})
	}
	return names, postings
}

func corpusOf(t *testing.T) []Posting {
	t.Helper()
	_, ps := corpus(t)
	return ps
}

// TestReadings prints what the reader makes of the postings, with -v.
func TestReadings(t *testing.T) {
	if !testing.Verbose() {
		t.Skip("for reading, with -v")
	}
	names, ps := corpus(t)
	for i, p := range ps {
		r := Read(p)
		fmt.Printf("%s | %s | %s\n  %s ch=%v du=%v unnamed=%v | %q | %+v | ref=%q %+v start=%v pay=%v open=%v\n  ", names[i], p.Company, p.Title, r.Language, r.Swiss, r.Informal, r.Unnamed, r.Company, r.Role, r.Reference, r.Contact, r.AsksStart, r.AsksPay, r.Open)
		for j, w := range r.Wants {
			if j == 22 {
				break
			}
			fmt.Printf("%s:%s%s%s/%.1f%s; ", w.Kind[:2], w.Key, w.Name, w.Level, w.weight, map[bool]string{true: "!"}[w.Must])
		}
		fmt.Println()
	}
}

// TestLetters prints letters for reading: DOCUMENTS_OUT names the file, DOCUMENTS_PERSON one of the people.
func TestLetters(t *testing.T) {
	names, ps := corpus(t)
	out := os.Getenv("DOCUMENTS_OUT")
	if out == "" {
		t.Skip("no DOCUMENTS_OUT")
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for i, p := range ps {
		for _, who := range strings.Split(os.Getenv("DOCUMENTS_PERSON"), ",") {
			if !suits(p, everybody[who]) {
				continue
			}
			l := WriteLetter(p, everybody[who], who+names[i]+os.Getenv("DOCUMENTS_SEED"), testNow)
			fmt.Fprintf(f, "=== %s %s | %s | %s\n%s\n\n%s\n\n", who, names[i], p.Company, p.Title, l.Subject, l.Body)
		}
	}
}

// suits keeps the pairs a letter would be written for: the job names a trade of theirs or half of its technologies.
func suits(p Posting, who Person) bool {
	have, all := 0, 0
	r := Read(p)
	for _, x := range know(who, testNow).match(r) {
		if x.Requirement.Kind == KindSkill && x.Requirement.Must && !soft[x.Requirement.Name] {
			if all++; x.Have {
				have++
			}
		}
	}
	return akin(who.Title, r.Role.Name) || all >= 3 && have*2 >= all
}

// TestPages writes CVs and letters as pages into DOCUMENTS_PAGES, to be printed and looked at.
func TestPages(t *testing.T) {
	dir := os.Getenv("DOCUMENTS_PAGES")
	if dir == "" {
		t.Skip("no DOCUMENTS_PAGES")
	}
	names, ps := corpus(t)
	names, ps = append(names, "invented-0", "invented-1", "invented-2", "invented-3", "invented-4", "invented-5"), append(ps, invented...)
	for i, p := range ps {
		for who, person := range everybody {
			if who == "nobody" || !suits(p, person) {
				continue
			}
			name := filepath.Join(dir, who+"-"+strings.TrimSuffix(names[i], ".json"))
			cv := ArrangeCV(p, person, testNow)
			fmt.Printf("%s %s %q | %+v\n", who, names[i], p.Title, cv.Changes)
			l := WriteLetter(p, person, who+names[i], testNow)
			for file, page := range map[string]string{name + "-cv.html": cv.HTML(), name + "-letter.html": l.HTML(person, p, testNow)} {
				if err := os.WriteFile(file, []byte(page), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
