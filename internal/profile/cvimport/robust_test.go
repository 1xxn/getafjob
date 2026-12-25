package cvimport

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/profile"
)

// onePage wraps a content stream into a PDF. trailer may add an encryption dictionary.
func onePage(content, trailer string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 595 842] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> /XObject << /X1 7 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Font /Subtype /Type0 /BaseFont /Mystery /Encoding /Identity-H /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Mystery >>] >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 595 842] /Length 11 >>\nstream\nq /X1 Do Q\nendstream",
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R %s >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailer, xref)
	return []byte(b.String())
}

func TestUnreadableFiles(t *testing.T) {
	text := "BT /F1 10 Tf 50 780 Td (" + strings.Repeat("Max Mustermann ", 20) + ") Tj ET"
	locked := `/ID [(0123456789012345) (0123456789012345)] /Encrypt << /Filter /Standard /V 1 /R 2 /P -4 /O (` + strings.Repeat("a", 32) + `) /U (` + strings.Repeat("b", 32) + `) >>`
	for name, c := range map[string]struct {
		file []byte
		want error
	}{
		"scan":                   {onePage("q 595 0 0 842 0 0 cm /Im1 Do Q", ""), ErrNoText},
		"font without meaning":   {onePage("BT /F2 10 Tf 50 780 Td <"+strings.Repeat("0011", 400)+"> Tj ET", ""), ErrNoText},
		"form that shows itself": {onePage("/X1 Do", ""), ErrNoText},
		"locked":                 {onePage(text, locked), ErrLocked},
		"locked is a file type":  {onePage(text, locked), profile.ErrFileType},
		"cut off":                {onePage(text, "")[:300], profile.ErrFileType},
		"readable":               {onePage(text, ""), nil},
	} {
		if _, err := Read(profile.MimePDF, c.file); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewExtractorFor(exe, 20*time.Second).Read(t.Context(), profile.MimePDF, onePage(text, locked)); !errors.Is(err, ErrLocked) {
		t.Errorf("locked in the child: %v", err)
	}
}

// Text made to keep the parser busy must not take long: it runs in the server.
func TestParseIsBounded(t *testing.T) {
	n, most := 1, 5*time.Second
	if raceEnabled {
		n, most = 20, time.Minute // the race detector slows it down many times; the full size runs in task test:budget
	}
	for name, s := range map[string]string{
		"dates":    "Experience\n" + strings.Repeat("01/2019 - 02/2020 Developer, Muster GmbH, Berlin | A - B, C\n", 15000/n),
		"commas":   "Skills\n" + strings.Repeat("Go, Rust, ", 100000/n),
		"one line": strings.Repeat("Max ", 250000/n),
		"digits":   strings.Repeat("0123456789 ", 90000/n),
	} {
		start := time.Now()
		ParseAll(s)
		if d := time.Since(start); d > most {
			t.Errorf("%s: %v", name, d)
		} else {
			t.Logf("%s: %v", name, d)
		}
	}
}

// What the reader does not know for sure it says, and what is missing, too.
func TestStates(t *testing.T) {
	cv := ParseAll(`Maria Garcia Lopez
maria@example.org

Experience
2019 - today: Zauberei, Rundbogen
2015 - 2018: Backend Developer, Muster GmbH

Languages
Spanish, English (good), German (C1)
`)
	for key, want := range map[string]Field{
		"last_name":            {State: Unsure, Reason: ReasonNameSplit},
		"email":                {State: Sure},
		"phone":                {State: Missing, Reason: ReasonNotFound},
		"experience.0.title":   {State: Unsure, Reason: ReasonGuessed},
		"experience.1.title":   {State: Sure},
		"experience.1.company": {State: Sure},
		"experience.1.dates":   {State: Sure},
		"education":            {State: Missing, Reason: ReasonNotFound},
		"languages.0.level":    {State: Missing, Reason: ReasonNoLevel},
		"languages.1.level":    {State: Unsure, Reason: ReasonWording},
		"languages.2.level":    {State: Sure},
		"nothing.like.it":      {State: Missing, Reason: ReasonNotFound},
	} {
		if got := cv.Field(key); got.State != want.State || got.Reason != want.Reason {
			t.Errorf("%s = %+v, want %+v", key, got, want)
		}
	}
	if slices.ContainsFunc(cv.Open(), func(f Field) bool { return f.State == Sure }) || len(cv.Open()) == 0 {
		t.Errorf("open = %+v", cv.Open())
	}
}
