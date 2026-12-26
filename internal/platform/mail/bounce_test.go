package mail_test

import (
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/mail"
)

func TestBounce(t *testing.T) {
	report := strings.ReplaceAll(`From: MAILER-DAEMON@mx.example
To: getafjob@post.example
Message-ID: <report@mx.example>
Content-Type: multipart/report; report-type=delivery-status; boundary=x

--x
Content-Type: text/plain

Sorry.
--x
Content-Type: message/delivery-status

Final-Recipient: rfc822; max@example.org
Action: failed
Status: 5.1.1

--x
Content-Type: text/rfc822-headers

From: getafjob@post.example
Message-ID: <abc123@post.example>
Subject: Your link

--x--
`, "\n", "\r\n")
	if id, status, ok := mail.Bounce([]byte(report)); !ok || id != "abc123@post.example" || status != "5.1.1" {
		t.Errorf("bounce: %q %q %v", id, status, ok)
	}
	for name, raw := range map[string]string{"delayed": strings.Replace(report, "failed", "delayed", 1),
		"an answer": "From: max@example.org\r\nContent-Type: text/plain\r\n\r\nStatus: 5.1.1\r\nAction: failed\r\nMessage-ID: <abc123@post.example>\r\n", "nothing": ""} {
		if _, _, ok := mail.Bounce([]byte(raw)); ok {
			t.Errorf("%s counts as a bounce", name)
		}
	}
}
