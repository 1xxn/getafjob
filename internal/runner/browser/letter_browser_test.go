//go:build browser

package browser

import (
	"bytes"
	"testing"
)

func TestLetterPDF(t *testing.T) {
	b := launch(t, Options{})
	pdf, err := b.LetterPDF("Anschreiben Max Mustermann", "de", "Sehr geehrte Damen und Herren,\n\nich möchte <b>gerne</b> bei Ihnen arbeiten.\nViele Grüße\n\nMax Mustermann")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || len(pdf) < 2000 {
		t.Fatalf("%d bytes: %q", len(pdf), pdf[:min(len(pdf), 20)])
	}
	if pages, _ := b.Pages(); len(pages) > 1 {
		t.Fatalf("%d pages stay open", len(pages))
	}
}
