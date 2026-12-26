package mail

import (
	"bufio"
	"bytes"
	"regexp"
	"strings"

	"github.com/emersion/go-message/textproto"
)

// Bounce reads a mail that says that another could not be delivered (RFC 3464): the Message-ID of that mail and the
// status, such as 5.1.1. Reports of a delay, which are still on their way, do not count.
func Bounce(raw []byte) (messageID, status string, ok bool) {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil || !strings.HasPrefix(strings.ToLower(h.Get("Content-Type")), "multipart/report") {
		return "", "", false
	}
	_, body, found := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !found {
		return "", "", false
	}
	s := bounceStatus.FindSubmatch(body)
	ids := bounceID.FindAllSubmatch(body, -1) // the report's own is in the header, above
	if s == nil || len(ids) == 0 || !bounceFailed.Match(body) {
		return "", "", false
	}
	return string(ids[len(ids)-1][1]), string(s[1]), true
}

var (
	bounceFailed = regexp.MustCompile(`(?im)^Action:\s*failed`)
	bounceStatus = regexp.MustCompile(`(?im)^Status:\s*([45]\.\d{1,3}\.\d{1,3})`)
	bounceID     = regexp.MustCompile(`(?im)^Message-ID:\s*<([^<>\s]{3,250})>`)
)
