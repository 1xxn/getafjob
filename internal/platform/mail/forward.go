package mail

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"slices"
	"strings"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/textproto"
)

// ForwardedHeader marks a mail getafjob passed on, so that it never goes round in a circle and the mailbox reader
// does not read it a second time.
const ForwardedHeader = "X-Getafjob-Forwarded"

// maxHops is how many servers a mail may have passed before it counts as going round in a circle.
const maxHops = 30

// ErrLoop reports a mail that was already passed on.
var ErrLoop = errors.New("mail: loop")

// dropped are the header fields a forwarded mail loses: signatures that no longer fit, results of checks only this
// server may vouch for, and fields that would send answers around the reply address.
var dropped = []string{"From", "Sender", "Reply-To", "Return-Path", "Return-Receipt-To", "Disposition-Notification-To",
	"DKIM-Signature", "DomainKey-Signature", "ARC-Seal", "ARC-Message-Signature", "ARC-Authentication-Results",
	"Authentication-Results", "Received-SPF", "Delivered-To", "X-Original-To", "Bcc", "X-Original-From"}

// Forward rewrites the header of a received mail so that it comes from the address via and answers go back there. The
// text and the attachments stay byte for byte. suffix ("via getafjob") follows the sender's name.
func Forward(raw []byte, via, suffix string) ([]byte, error) {
	br := bufio.NewReader(bytes.NewReader(raw))
	h, err := textproto.ReadHeader(br)
	if err != nil {
		return nil, fmt.Errorf("mail: header: %w", err)
	}
	if h.Has(ForwardedHeader) || len(h.Values("Received")) > maxHops {
		return nil, ErrLoop
	}
	name, addr := address(decode(message.Header{Header: h}, "From"))
	if name == "" || strings.Contains(name, "@") { // an address as a name looks like a forged sender to mail filters
		name = addr[strings.LastIndex(addr, "@")+1:]
	}
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	for _, k := range dropped {
		h.Del(k)
	}
	// Add puts a field on top, so the last one added comes first.
	if addr != "" {
		h.Add("X-Original-From", addr)
	}
	h.Add(ForwardedHeader, "1")
	h.Add("Reply-To", (&mail.Address{Name: name, Address: via}).String())
	h.Add("From", (&mail.Address{Name: strings.TrimSpace(name + " " + suffix), Address: via}).String())
	var out bytes.Buffer
	if err := textproto.WriteHeader(&out, h); err != nil {
		return nil, fmt.Errorf("mail: header: %w", err)
	}
	if _, err := io.Copy(&out, br); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// sender reads the address in the From line and how many From lines there are.
func sender(raw []byte) (addr string, lines int, err error) {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return "", 0, err
	}
	m := message.Header{Header: h}
	_, addr = address(decode(m, "From"))
	if addr == "" {
		return "", 0, nil
	}
	return addr, len(h.Values("From")), nil
}

// kept are the header fields of a mail from the user's own mail program that go on to the company; everything else could
// tell their private address or where they write from.
var kept = []string{"Mime-Version", "Content-Type", "Content-Transfer-Encoding", "Content-Language", "Content-Disposition"}

// Relay sends on what the user wrote in their own mail program: the text and the attachments stay, the header is l's.
func Relay(raw []byte, l Letter, date string) ([]byte, error) {
	br := bufio.NewReader(bytes.NewReader(raw))
	h, err := textproto.ReadHeader(br)
	if err != nil {
		return nil, fmt.Errorf("mail: header: %w", err)
	}
	if h.Has(ForwardedHeader) || len(h.Values("Received")) > maxHops {
		return nil, ErrLoop
	}
	head, err := l.header(date)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString(head)
	var rest textproto.Header
	for _, k := range slices.Backward(kept) { // Add puts a field first
		if v := h.Get(k); v != "" {
			rest.Add(k, v)
		}
	}
	if err := textproto.WriteHeader(&out, rest); err != nil {
		return nil, fmt.Errorf("mail: header: %w", err)
	}
	if _, err := io.Copy(&out, br); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Letter is a mail in a thread, written by a person.
type Letter struct {
	From       mail.Address
	To         string
	Subject    string
	Text       string
	MessageID  string
	InReplyTo  string
	References []string
}

// maxReferences bounds the thread header; the first and the newest ones matter.
const maxReferences = 20

// Render writes l as an RFC 5322 message.
func (l Letter) Render(date string) ([]byte, error) {
	head, err := l.header(date)
	if err != nil {
		return nil, err
	}
	return []byte(head + "MIME-Version: 1.0\r\n" + textPart(l.Text)), nil
}

func (l Letter) header(date string) (string, error) {
	for _, v := range append([]string{l.From.Name, l.From.Address, l.To, l.Subject, l.MessageID, l.InReplyTo}, l.References...) {
		if strings.ContainsAny(v, "\r\n") {
			return "", ErrHeaderInjection
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s>\r\n", l.From.String(), l.To,
		mime.QEncoding.Encode("utf-8", l.Subject), date, l.MessageID)
	if l.InReplyTo != "" {
		refs := l.References
		if !slices.Contains(refs, l.InReplyTo) {
			refs = append(slices.Clone(refs), l.InReplyTo)
		}
		if len(refs) > maxReferences {
			refs = append(refs[:1:1], refs[len(refs)-maxReferences+1:]...)
		}
		fmt.Fprintf(&b, "In-Reply-To: <%s>\r\nReferences: <%s>\r\n", l.InReplyTo, strings.Join(refs, ">\r\n <"))
	}
	return b.String(), nil
}
