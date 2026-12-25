package mail_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"net"
	"strings"
	"testing"

	"github.com/emersion/go-msgauth/dkim"

	"github.com/1xxn/getafjob/internal/platform/mail"
)

type zone map[string]string

func (z zone) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := z[strings.TrimSuffix(name, ".")]; ok {
		return []string{v}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (zone) LookupMX(context.Context, string) ([]*net.MX, error)        { return nil, nil }
func (zone) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) { return nil, nil }
func (zone) LookupAddr(context.Context, string) ([]string, error)       { return nil, nil }

func TestCheck(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dns := zone{
		"acme.example":                "v=spf1 ip4:192.0.2.10 -all",
		"_dmarc.acme.example":         "v=DMARC1; p=reject",
		"small.example":               "v=spf1 ip4:192.0.2.10 -all",
		"ats.example":                 "v=spf1 ip4:192.0.2.20 -all",
		"s1._domainkey.acme.example":  "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub),
		"s1._domainkey.other.example": "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub),
	}
	const text = "From: HR <hr@acme.example>\r\nSubject: Hello\r\n\r\nHello Max\r\n"
	sign := func(domain, raw string) string {
		var b bytes.Buffer
		if err := dkim.Sign(&b, strings.NewReader(raw), &dkim.SignOptions{Domain: domain, Selector: "s1", Signer: key}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	small := strings.ReplaceAll(text, "acme.example", "small.example")
	for _, c := range []struct {
		name, ip, sender, raw string
		want                  mail.Auth
		proven, spam          bool
	}{
		{"own server", "192.0.2.10", "hr@acme.example", text, mail.Auth{SPF: "pass", DKIM: "none", DMARC: "pass", Policy: "reject", Aligned: true}, true, false},
		{"signed, sent by a system", "192.0.2.20", "b@ats.example", sign("acme.example", text), mail.Auth{SPF: "pass", DKIM: "pass", DMARC: "pass", Policy: "reject", Aligned: true}, true, false},
		{"signed by somebody else", "192.0.2.20", "b@ats.example", sign("other.example", text), mail.Auth{SPF: "pass", DKIM: "pass", DMARC: "fail", Policy: "reject"}, false, true},
		{"changed after signing", "192.0.2.20", "b@ats.example", strings.Replace(sign("acme.example", text), "Hello Max", "Hello Eve", 1), mail.Auth{SPF: "pass", DKIM: "fail", DMARC: "fail", Policy: "reject"}, false, true},
		{"forged", "192.0.2.66", "hr@acme.example", text, mail.Auth{SPF: "fail", DKIM: "none", DMARC: "fail", Policy: "reject"}, false, true},
		{"no DMARC, own server", "192.0.2.10", "hr@small.example", small, mail.Auth{SPF: "pass", DKIM: "none", DMARC: "none", Aligned: true}, true, false},
		{"no DMARC, a system without a signature", "192.0.2.20", "b@ats.example", small, mail.Auth{SPF: "pass", DKIM: "none", DMARC: "none"}, false, false},
		{"address hidden by a proxy", "10.0.0.1", "hr@small.example", small, mail.Auth{SPF: "none", DKIM: "none", DMARC: "none"}, false, false},
		{"two senders", "192.0.2.10", "hr@small.example", "From: hr@small.example\r\n" + small, mail.Auth{SPF: "pass", DKIM: "none", DMARC: "fail", Policy: "reject"}, false, true},
	} {
		got := mail.Check(t.Context(), dns, net.ParseIP(c.ip), "mx.example", c.sender, []byte(c.raw))
		if got != c.want || got.Proven() != c.proven || got.Spam() != c.spam {
			t.Errorf("%s: %+v, proven %v, spam %v", c.name, got, got.Proven(), got.Spam())
		}
	}
}

func TestForwardAndRelay(t *testing.T) {
	raw := "Received: from a by b; now\r\nDKIM-Signature: v=1; a=x\r\nFrom: =?utf-8?q?J=C3=B6rg?= <joerg@acme.example>\r\nTo: max@post.example\r\n" +
		"Reply-To: jobs@acme.example\r\nSubject: Hello\r\nMessage-ID: <1@acme.example>\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n" +
		"--x\r\nContent-Type: text/plain\r\n\r\nHi\r\n--x\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=a.pdf\r\n\r\nPDF\r\n--x--\r\n"
	out, err := mail.Forward([]byte(raw), "r-abc@post.example", "via getafjob")
	if err != nil {
		t.Fatal(err)
	}
	p, err := mail.Parse(out)
	if err != nil || p.From != "r-abc@post.example" || p.FromName != "Jörg via getafjob" || p.ReplyTo != "r-abc@post.example" ||
		p.MessageID != "1@acme.example" || len(p.Files) != 1 || !p.Forwarded || strings.Contains(string(out), "DKIM-Signature") {
		t.Fatalf("forwarded %+v, %v\n%s", p, err, out)
	}
	if _, err := mail.Forward(out, "r-abc@post.example", "x"); err == nil {
		t.Error("forwarded twice")
	}
	l := mail.Letter{To: "jobs@acme.example", Subject: "Re: Hello", MessageID: "2@post.example", InReplyTo: "1@acme.example"}
	l.From.Name, l.From.Address = "Max", "max@post.example"
	out, err = mail.Relay([]byte(raw), l, "Tue, 05 Jan 2027 09:00:00 +0000")
	if err != nil {
		t.Fatal(err)
	}
	p, err = mail.Parse(out)
	if err != nil || p.From != "max@post.example" || p.Text != "Hi" || len(p.Files) != 1 || strings.Contains(string(out), "Received") ||
		strings.Contains(string(out), "joerg") || len(p.References) != 1 {
		t.Errorf("relayed %+v, %v\n%s", p, err, out)
	}
	l.To = "a@b.example\r\nBcc: c@d.example"
	if _, err := mail.Relay([]byte(raw), l, "x"); err == nil {
		t.Error("a line break in the header was taken")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("From: a@b.example\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\n\r\nHi\r\n--x--\r\n"))
	f.Fuzz(func(_ *testing.T, raw []byte) {
		_, _ = mail.Parse(raw)
		_, _ = mail.Forward(raw, "r-a@post.example", "via getafjob")
	})
}
