package mail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"blitiri.com.ar/go/spf"
	"github.com/emersion/go-message/textproto"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-msgauth/dmarc"
	"golang.org/x/net/publicsuffix"
)

// Auth is what the checks of the sender said: pass, fail, softfail, neutral, none, temperror or permerror.
type Auth struct {
	SPF    string `json:"spf,omitempty"`
	DKIM   string `json:"dkim,omitempty"`
	DMARC  string `json:"dmarc,omitempty"`
	Policy string `json:"policy,omitempty"` // of the sender's domain: none, quarantine or reject
	// Aligned: the server or a signature belongs to the domain in the From line. Without DMARC that is as good as it gets.
	Aligned bool `json:"aligned,omitempty"`
}

// Proven reports that the mail really comes from the domain it names.
func (a Auth) Proven() bool { return a.Aligned && a.DMARC != "fail" }

// Spam reports a mail that fails the checks badly: the domain's owner asks to refuse it, or neither the server nor a
// signature belongs to the sender although the domain says which servers may send.
func (a Auth) Spam() bool {
	if a.DMARC == "fail" && (a.Policy == "reject" || a.Policy == "quarantine") {
		return true
	}
	return a.SPF == "fail" && a.DKIM != "pass" && !a.Aligned
}

// Resolver are the DNS lookups the checks need; *net.Resolver has them.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
}

// checkTime bounds the lookups for one mail: the sending server waits for the answer.
const checkTime = 15 * time.Second

// Check proves the sender of a mail by SPF, DKIM and DMARC. ip is the server that sent it, helo its name, sender the
// envelope's sender. It never fails: what cannot be proven is not proven.
func Check(ctx context.Context, dns Resolver, ip net.IP, helo, sender string, raw []byte) Auth {
	ctx, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	a := Auth{SPF: "none", DKIM: "none", DMARC: "none"}
	envelope := helo
	if _, d, ok := strings.Cut(sender, "@"); ok {
		envelope = d
	}
	envelope = strings.ToLower(strings.TrimSuffix(envelope, "."))
	// Behind address translation the server is not known: that says nothing about the sender.
	if ip != nil && !ip.IsPrivate() && !ip.IsLoopback() {
		res, _ := spf.CheckHostWithSender(ip, helo, sender, spf.WithContext(ctx), spf.WithResolver(dns))
		a.SPF = string(res)
	}
	txt := func(name string) ([]string, error) { return dns.LookupTXT(ctx, name) }
	var signed []string
	sigs, err := dkim.VerifyWithOptions(bytes.NewReader(raw), &dkim.VerifyOptions{LookupTXT: txt, MaxVerifications: 5})
	if len(sigs) > 0 || err != nil && !errors.Is(err, dkim.ErrTooManySignatures) {
		a.DKIM = "fail"
	}
	for _, s := range sigs {
		if s.Err == nil {
			a.DKIM = "pass"
			signed = append(signed, strings.ToLower(s.Domain))
		}
	}
	from := fromDomain(raw)
	if from == "" {
		a.DMARC = "fail" // no sender, or several: nobody writes that by accident
		a.Policy = "reject"
		return a
	}
	rec, policy := record(from, txt)
	strictSPF, strictDKIM := rec != nil && rec.SPFAlignment == dmarc.AlignmentStrict, rec != nil && rec.DKIMAlignment == dmarc.AlignmentStrict
	a.Aligned = a.SPF == "pass" && aligned(envelope, from, strictSPF)
	for _, d := range signed {
		a.Aligned = a.Aligned || aligned(d, from, strictDKIM)
	}
	if rec != nil {
		a.Policy, a.DMARC = policy, "fail"
		if a.Aligned {
			a.DMARC = "pass"
		}
	}
	return a
}

// record finds the DMARC record of a domain or of its organization.
func record(domain string, txt func(string) ([]string, error)) (*dmarc.Record, string) {
	o := &dmarc.LookupOptions{LookupTXT: txt}
	if r, err := dmarc.LookupWithOptions(domain, o); err == nil {
		return r, string(r.Policy)
	}
	org := organization(domain)
	if org == domain {
		return nil, ""
	}
	r, err := dmarc.LookupWithOptions(org, o)
	if err != nil {
		return nil, ""
	}
	if r.SubdomainPolicy != "" {
		return r, string(r.SubdomainPolicy)
	}
	return r, string(r.Policy)
}

func aligned(a, b string, strict bool) bool {
	return a != "" && (a == b || !strict && organization(a) == organization(b))
}

func organization(domain string) string {
	if d, err := publicsuffix.EffectiveTLDPlusOne(domain); err == nil {
		return d
	}
	return domain
}

// fromDomain is the domain of the one sender in the From line, or "" when there is not exactly one.
func fromDomain(raw []byte) string {
	p, n, err := sender(raw)
	if err != nil || n != 1 {
		return ""
	}
	return p[strings.LastIndex(p, "@")+1:]
}

// Looped reports a mail getafjob passed on before or one that has been through too many servers.
func Looped(raw []byte) bool {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	return err == nil && (h.Has(ForwardedHeader) || len(h.Values("Received")) > maxHops)
}

// Trace is the header a receiving server adds: where the mail came from and what the checks said.
func Trace(a Auth, host, helo string, ip net.IP, at time.Time) []byte {
	helo = strings.Map(func(r rune) rune {
		if r > ' ' && r < 0x7f && !strings.ContainsRune("()<>@,;:\\\"[]", r) {
			return r
		}
		return -1
	}, helo)
	return fmt.Appendf(nil, "Authentication-Results: %s; spf=%s; dkim=%s; dmarc=%s\r\nReceived: from %s ([%s]) by %s with ESMTP; %s\r\n",
		host, a.SPF, a.DKIM, a.DMARC, helo, ip, host, at.Format(time.RFC1123Z))
}
