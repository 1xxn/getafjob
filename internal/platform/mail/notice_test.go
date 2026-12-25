package mail_test

import (
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/platform/i18n"
	platformmail "github.com/1xxn/getafjob/internal/platform/mail"
)

// A notice has a plain and an HTML version of the same text, a button for its link and the way to switch it off.
func TestNoticeHasBothVersions(t *testing.T) {
	n := platformmail.Notice{Locale: i18n.DE, Subject: "Grüße", Text: "Hallo <b>Max</b>,\n\nöffne das:\n\nhttps://jobs.example.org/x?a=1&b=2\n\nBis bald", Button: "Öffnen",
		Reason: "Darum.", Unsubscribe: "https://jobs.example.org/mail/off/t", ReplyTo: "kontakt@example.org", Appendix: "# Bedingungen\n\nEins."}
	raw := platformmail.Compose("getafjob@example.org", n.Message("max@example.org"), time.Now())
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"From": "getafjob <getafjob@example.org>", "Reply-To": "kontakt@example.org",
		"List-Unsubscribe": "<https://jobs.example.org/mail/off/t>", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click", "Auto-Submitted": "auto-generated"} {
		if got := m.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	kind, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("%s, %v", kind, err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	for i, want := range [][]string{
		{"Hallo <b>Max</b>,", "https://jobs.example.org/x?a=1&b=2", "Darum.", "mail/off/t", "Bedingungen\r\n"},
		{"Hallo &lt;b&gt;Max&lt;/b&gt;,", `href="https://jobs.example.org/x?a=1&amp;b=2"`, ">Öffnen</a>", "Darum.", `<html lang="de">`, "Bedingungen</h2>"},
	} {
		p, err := r.NextRawPart()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(quotedprintable.NewReader(p))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(string(b), w) {
				t.Errorf("part %d misses %q:\n%s", i, w, b)
			}
		}
	}
	if _, err := r.NextRawPart(); err != io.EOF {
		t.Errorf("a third part: %v", err)
	}
}
