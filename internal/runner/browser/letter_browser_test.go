//go:build browser

package browser

import (
	"bytes"
	"testing"
)

func TestLetterPDF(t *testing.T) {
	b := launch(t, Options{})
	pdf, err := b.PagePDF(LetterPage("Anschreiben Max Mustermann", "de", "Sehr geehrte Damen und Herren,\n\nich möchte <b>gerne</b> bei Ihnen arbeiten.\nViele Grüße\n\nMax Mustermann"))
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

func TestPagePDF(t *testing.T) {
	b := launch(t, Options{})
	page := `<!doctype html><html><head><style>@page{size:A4;margin:17mm}</style></head><body><h1>Max Mustermann</h1><script>document.body.textContent=""</script></body></html>`
	if !IsPage([]byte(page)) || IsPage([]byte("%PDF-1.7")) {
		t.Error("pages are told from files by their first bytes")
	}
	pdf, err := b.PagePDF(page)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || !bytes.Contains(pdf, []byte("/MediaBox")) {
		t.Fatalf("%d bytes: %q", len(pdf), pdf[:min(len(pdf), 20)])
	}
}
