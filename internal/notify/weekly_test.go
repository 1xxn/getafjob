package notify_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// The report goes out once on Mondays, and the link in it switches it off and nothing else.
func TestWeeklyReport(t *testing.T) {
	st, em, u := newFakeStore(), &fakeEmailClient{}, uuid.New()
	st.emails[u], st.locales[u], st.weekly = "max@example.org", i18n.DE, []uuid.UUID{u}
	box, err := crypto.NewBox(bytes.Repeat([]byte{5}, 32), "links")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC) // a Sunday
	svc := notify.NewService(st, nil, em, nil, "https://jobs.example.org", nil).WithOffLinks(box)
	svc.SetNow(func() time.Time { return now })
	send := func(want int) {
		t.Helper()
		if n, err := svc.SendWeeklyReports(t.Context()); err != nil || n != want {
			t.Fatalf("%v: %d reports, %v, want %d", now, n, err, want)
		}
	}
	st.week = notify.WeekStats{Found: 12, Sent: 31, Confirmed: 20, Invited: 1, Waiting: 2}
	send(0)
	now = now.Add(22 * time.Hour) // Monday, 7:00
	send(0)
	now = now.Add(2 * time.Hour)
	send(1)
	send(0)
	for _, w := range []string{"31 Bewerbungen", "1 Einladung", "5 Stunden", "2 Bewerbungen warten", "https://jobs.example.org/report"} {
		if !strings.Contains(em.sentSubj[0]+em.sentBody[0], w) {
			t.Errorf("the report misses %q:\n%s", w, em.sentBody[0])
		}
	}
	now = now.AddDate(0, 0, 7)
	st.week = notify.WeekStats{}
	send(0) // nothing to report

	token := strings.TrimPrefix(em.off[0], "https://jobs.example.org/mail/off/")
	if kind, ok := svc.OffKind(token); !ok || kind != notify.EmailKindWeekly {
		t.Fatalf("link for %q %t", kind, ok)
	}
	for _, bad := range []string{"", "x", token[:len(token)-2] + "zz"} {
		if ok, err := svc.SwitchOff(t.Context(), bad); ok || err != nil {
			t.Errorf("token %q: %t, %v", bad, ok, err)
		}
	}
	if ok, err := svc.SwitchOff(t.Context(), token); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if p := st.prefs[u]; p.EmailWeekly || !p.EmailNeedsInput || !p.EmailApprovals || !p.EmailEnabled {
		t.Fatalf("after switching off: %+v", p)
	}
}
