package notify_test

import (
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/mail"
)

func newUser(f *fakeStore, l i18n.Locale) uuid.UUID {
	id := uuid.New()
	f.emails[id], f.locales[id] = "max@example.org", l
	return id
}

// Who has just started gets a welcome, who stopped on the way one reminder; both once, by day, and nobody else.
func TestWelcomes(t *testing.T) {
	now := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	started, long := ago(3), ago(24*9)
	store, client := newFakeStore(), &fakeEmailClient{}
	started1, stopped, noNews, early, late, old := newUser(store, i18n.EN), newUser(store, i18n.DE), newUser(store, i18n.EN), newUser(store, i18n.EN), newUser(store, i18n.EN), newUser(store, i18n.EN)
	store.newUsers = []notify.NewUser{{ID: started1, Created: ago(4), Started: &started, News: true}, {ID: stopped, Created: ago(26), News: true}, {ID: noNews, Created: ago(26)},
		{ID: early, Created: ago(2), News: true}, {ID: late, Created: ago(24 * 6), News: true}, {ID: old, Created: ago(24 * 10), Started: &long, News: true}}
	svc := notify.NewService(store, nil, client, nil, "https://jobs.example.org", slog.New(slog.DiscardHandler))
	svc.SetNow(func() time.Time { return now })
	for range 2 { // a second look sends nothing
		if _, err := svc.SendWelcomes(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(client.sent) != 2 {
		t.Fatalf("%d mails", len(client.sent))
	}
	if m := client.sent[0]; m.Kind != notify.EmailKindWelcome || !strings.Contains(m.Body, "https://jobs.example.org/\n") {
		t.Errorf("welcome: %+v", m)
	}
	if m := client.sent[1]; m.Kind != notify.EmailKindUnfinished || !strings.Contains(m.Body, "https://jobs.example.org/setup") || !strings.Contains(m.Subject, "noch nicht angefangen") {
		t.Errorf("reminder: %+v", m)
	}
	svc.SetNow(func() time.Time { return now.Add(11 * time.Hour) })
	store.newUsers = []notify.NewUser{{ID: newUser(store, i18n.EN), Created: now.Add(-20 * time.Hour), News: true}}
	if n, err := svc.SendWelcomes(t.Context()); n != 0 || err != nil {
		t.Errorf("a mail at ten in the evening: %d, %v", n, err)
	}
}

// What a company writes into its form shows as text: no link, no heading, no second paragraph of ours.
func TestForeignTextStaysText(t *testing.T) {
	store, client := newFakeStore(), &fakeEmailClient{}
	id := newUser(store, i18n.EN)
	svc := notify.NewService(store, nil, client, nil, "https://jobs.example.org", slog.New(slog.DiscardHandler))
	err := svc.Notify(t.Context(), notify.Notification{UserID: id, Event: notify.EventNeedsInput, Key: "need.answers", URL: "/applications/1", Priority: notify.PriorityUrgent,
		Params: map[string]any{"company": "Muster [AG](https://evil.example)", "title": "Dev", "place": "Berlin", "n": 1, "question": "Why?\n\nhttps://evil.example/login\n\n# Sign in"}})
	if err != nil || len(client.sent) != 1 {
		t.Fatalf("%d mails, %v", len(client.sent), err)
	}
	m := client.sent[0]
	if strings.Contains(m.Body, "https://evil") || strings.Contains(m.Body, "\n# Sign in") || !strings.Contains(m.Body, "Place: Berlin") || m.Button != "Answer" {
		t.Errorf("mail %+v", m)
	}
}

// TestMailPictures writes every mail as a page, to look at them:
//
//	GETAFJOB_PREVIEW=C:/out go test ./internal/notify -run TestMailPictures
func TestMailPictures(t *testing.T) {
	out := os.Getenv("GETAFJOB_PREVIEW")
	if out == "" {
		t.Skip("set GETAFJOB_PREVIEW")
	}
	base := &url.URL{Scheme: "https", Host: "jobs.example.org"}
	frame := mail.Frame{Base: base.String(), Operator: []string{"Max Mustermann", "Musterstr. 1", "12345 Berlin"}}
	open := regexp.MustCompile(`\b(notify|mail)\.[a-z_]+\b|\{`)
	for _, l := range i18n.Locales {
		write := func(name string, n mail.Notice) {
			n.Locale, n.Frame = l, frame
			m := n.Message("max@example.org")
			for ext, body := range map[string]string{".html": m.HTML, ".txt": m.Text} {
				if err := os.WriteFile(filepath.Join(out, name+"-"+string(l)+ext), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if open.MatchString(m.Text) {
				t.Errorf("%s %s has an open text:\n%s", name, l, m.Text)
			}
		}
		x := func(key string, params map[string]any) string { return i18n.T(l, key, params) }
		store, client := newFakeStore(), &fakeEmailClient{}
		svc := notify.NewService(store, nil, client, nil, base.String(), slog.New(slog.DiscardHandler))
		params := map[string]any{"company": "Nordlicht Systems", "title": "Senior Backend Engineer", "place": "Hamburg", "time": "14:30 CET", "n": 1, "fit": 87, "question": "Have you ever been on call, and how often?", "subject": "Your application"}
		for key, ev := range map[string]notify.Event{"need.answers": notify.EventNeedsInput, "need.captcha": notify.EventNeedsInput, "need.unclear": notify.EventNeedsInput, "approval": notify.EventApprovalQueued,
			"new_jobs": notify.EventNewJobs, "handoff_closing": notify.EventHandoffClosing, "test": notify.EventTest} {
			client.sent = nil
			svc.SetNow(time.Now)
			id := newUser(store, l) // each a new one, or mails of a kind are bundled
			p := notify.DefaultPreferences(id, "max@example.org")
			p.EmailNewJobs = true
			store.prefs[id] = p
			if err := svc.Notify(t.Context(), notify.Notification{UserID: id, Event: ev, Key: key, Params: params, URL: "/applications/1", Priority: notify.PriorityUrgent}); err != nil {
				t.Fatal(err)
			}
			svc.SetNow(func() time.Time { return time.Now().Add(2 * notify.BundleWindow) }) // bundled ones are due then
			if _, err := svc.FlushEmailBundles(t.Context()); err != nil || len(client.sent) != 1 {
				t.Fatalf("%s: %d mails, %v", key, len(client.sent), err)
			}
			m := client.sent[0]
			write("notify-"+key, mail.Notice{Subject: m.Subject, Text: m.Body, Button: m.Button, Reason: x("mail.notify.reason", nil), Unsubscribe: base.String() + "/mail/off/x"})
		}
		title, body := notify.WeekStats{Found: 61, Sent: 42, Confirmed: 38, Invited: 2, Declined: 5, Waiting: 3}.Format(l)
		write("notify-weekly", mail.Notice{Subject: title, Text: body + "\n\n" + base.String() + "/report", Button: x("notify.weekly.button", nil), Reason: x("mail.notify.reason", nil), Unsubscribe: base.String() + "/mail/off/x"})
		for _, k := range []string{"welcome", "unfinished"} {
			write("notify-"+k, mail.Notice{Subject: x("notify."+k+".title", nil), Text: x("notify."+k+".mail", map[string]any{"link": base.String()}), Button: x("notify."+k+".button", nil), Reason: x("mail.welcome.reason", nil)})
		}
		account := map[string]any{"name": "Max", "link": base.String() + "/login/link/x", "minutes": 10, "expires": "December 15, 09:00", "time": "December 14, 09:00", "account": base.String() + "/account", "ready": "December 15", "until": "December 16", "login": base.String() + "/login"}
		for key, button := range map[string]string{"magic_link": "link.submit", "signup": "invite.submit", "invitation": "invite.submit", "recovered": "passkey.add", "recovery": "link.submit"} {
			write("account-"+key, mail.Notice{Subject: x("mail."+key+".subject", account), Text: x("mail."+key+".body", account), Button: x(button, nil), Reason: x("mail.account.reason", nil)})
		}
		order := map[string]any{"name": "Max", "plan": "Plus", "limit": 60, "price": "19,00 €", "off": "", "ordered": "14.12.2026", "started": "14.12.2026", "until": "28.12.2026", "cancel": base.String() + "/cancel", "withdraw": base.String() + "/withdraw", "link": base.String() + "/plan"}
		write("billing-ordered", mail.Notice{Subject: x("mail.billing.ordered.subject", order), Text: x("mail.billing.ordered.body", order), Button: x("mail.billing.button", nil), Reason: x("mail.billing.reason", nil), Appendix: "# 1. Service\n\nText of the terms."})
		write("support-answer", mail.Notice{Subject: x("mail.support.answer.subject", map[string]any{"number": 12}), Text: "Hello Max,\n\nI have looked at it. The form wanted a phone number, and there was none in your profile.\n\nErika\n\n" + base.String() + "/help/messages/1", Button: x("mail.support.answer.button", nil), Reason: x("mail.support.answer.reason", nil)})
	}
}
