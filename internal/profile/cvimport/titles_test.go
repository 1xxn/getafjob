package cvimport

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

func TestProposeTitles(t *testing.T) {
	want := map[string][]string{
		"d01-simple-en":             {"Test Engineer", "QA Analyst", "QA Engineer"},
		"d02-klassisch-de":          {"IT-Architekt", "Leiter Softwareentwicklung", "Softwarearchitekt"},
		"d04-timeline-de":           {"iOS-Entwickler", "Softwareentwickler"},
		"d05-tabelle-mehrseitig-de": {"SAP-Berater", "SAP-Anwendungsbetreuer"},
		"d07-europass-alt-de":       {"QA-Ingenieur", "Softwaretester"},
		"d13-rollen-de":             {"Teamleiter Softwareentwicklung", "Softwareentwickler"},
		"d14-career-change-us-en":   {"Software Developer", "Software Engineer"},
		"d15-studentin-de":          {"Backend-Entwickler", "Backend Engineer"},
		"d16-freiberufler-de":       {"Java-Entwickler", "Softwareentwickler", "Projektleiter"},
		"d18-word-einfach-de":       {"IT-Leiter", "Systemadministrator"},
		"d22-zwei-spalten-de":       {"IT-Security-Spezialist", "Netzwerkadministrator", "IT-Security"},
	}
	files, _ := filepath.Glob("testdata/cvs/d*.json")
	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), ".json")
		got := proposeTitles(readCV(t, strings.TrimSuffix(f, ".json")), 2026)
		if len(got) == 0 || len(got) > maxTitles {
			t.Errorf("%s: %q", base, got)
		}
		if w, ok := want[base]; ok && !slices.Equal(got, w) {
			t.Errorf("%s: got %q, want %q", base, got, w)
		} else if os.Getenv("TITLES") != "" {
			t.Logf("%s: %q", base, got)
		}
	}
	for title, want := range map[string]string{"Staff Engineer": "Software Engineer", "Manuelle Testerin": "Manueller Tester", "Lead Developer": "Software Developer", "backend engineer": "Backend Engineer",
		"Senior Java-Entwicklerin (m/w/d)": "Java-Entwickler"} {
		if got := searchTitle(title); got != want {
			t.Errorf("%s: %q, want %q", title, got, want)
		}
	}
	if got := ProposeTitles(ParsedCV{}); got != nil {
		t.Errorf("no stations: %q", got)
	}
	for _, g := range vocab.RoleGroups {
		if len(roleNames[g[0]][0]) == 0 || len(roleNames[g[0]][1]) == 0 {
			t.Errorf("no usual titles for the group %q", g[0])
		}
	}
}
