package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The page of an application has the exchange with the company, what a mail changed with its undo, and the appointments.
func TestMailsOfAnApplication(t *testing.T) {
	s := newScenery("week", i18n.EN)
	invite := "/applications/" + s.apps.byKey("invite").String()
	page := s.get(invite, false).Body.String()
	for _, want := range []string{"Lena Beispiel", "I read this as an invitation.", `action="/mails/` + labID(801).String() + `/undo"`, "Unser_Team.pdf", "None of these suits me",
		`<a href="https://nordlicht.example/termin/k7qe" rel="noopener noreferrer nofollow external"`, "Withdraw the application"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	declined := s.get("/applications/"+s.apps.byKey("no").String(), false).Body.String()
	if !strings.Contains(declined, "I read this as a no.") || !strings.Contains(declined, "Nobody reads answers at this address.") || strings.Contains(declined, `id="reply"`) {
		t.Error("the page of a no lacks its undo or offers an answer nobody reads")
	}
}

func TestStepsOnMails(t *testing.T) {
	s := newScenery("week", i18n.EN)
	invite, sent := s.apps.byKey("invite"), s.apps.byKey("sent")
	thread, err := labMail{l: i18n.EN, now: time.Now(), apps: s.apps}.Thread(t.Context(), s.user, invite)
	if err != nil {
		t.Fatal(err)
	}
	slot := thread[1].Slots[0].UTC().Format(time.RFC3339)
	mail := "/mails/" + labID(801).String()
	for _, c := range []struct {
		path string
		form url.Values
		did  string
		said string
	}{
		{"/applications/" + invite.String() + "/slot", url.Values{"slot": {slot}}, "accept " + labID(801).String() + " " + slot, "flash.apps.agreed"},
		{"/applications/" + invite.String() + "/slot", url.Values{"slot": {"2031-01-01T10:00:00Z"}}, "", "flash.apps.moved_on_failed"}, // not offered
		{"/applications/" + invite.String() + "/reply", url.Values{"text": {" Thank you "}}, "reply Thank you", "flash.apps.replied"},
		{"/applications/" + invite.String() + "/reply", url.Values{"text": {" "}}, "", "flash.apps.moved_on_failed"},
		{"/applications/" + invite.String() + "/interview", url.Values{"interview": {"2031-01-15T10:00"}}, "agree " + labID(801).String(), "flash.saved"},
		{"/applications/" + sent.String() + "/follow-up", url.Values{"text": {"How is it going?"}}, "ask How is it going?", "flash.mail.asked"},
		{"/applications/" + sent.String() + "/withdraw", url.Values{"text": {"Sorry"}}, "withdraw Sorry", "flash.mail.withdrawn"},
		{mail + "/undo", url.Values{}, "undo " + labID(801).String(), "flash.mail.undone"},
		{mail + "/kind", url.Values{"kind": {"rejection"}}, "kind " + labID(801).String() + " rejection", "flash.saved"},
		{mail + "/assign", url.Values{"app": {sent.String()}}, "assign " + labID(801).String() + " " + sent.String(), "flash.saved"},
		{mail + "/assign", url.Values{"app": {"nonsense"}}, "", "flash.apps.moved_on_failed"},
	} {
		s.apps.did = nil
		rec := s.post(c.path, c.form, false)
		if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Set-Cookie"), c.said) {
			t.Errorf("%s %v: %d %s", c.path, c.form, rec.Code, rec.Header().Get("Set-Cookie"))
		}
		if got := strings.Join(s.apps.did, "; "); got != c.did {
			t.Errorf("%s %v did %q, want %q", c.path, c.form, got, c.did)
		}
	}
}

// Other times become a draft the user reads before it goes out.
func TestOtherTimes(t *testing.T) {
	s := newScenery("week", i18n.EN)
	path := "/applications/" + s.apps.byKey("invite").String() + "/counter"
	rec := s.post(path, url.Values{"time": {"2031-01-15T10:00", "", "2020-01-01T10:00"}}, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "(counter, 1)") || len(s.apps.did) > 0 {
		t.Errorf("draft: %d, sent %v", rec.Code, s.apps.did)
	}
	if rec = s.post(path, url.Values{"time": {""}}, false); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "at least one time in the future") {
		t.Errorf("without a time: %d", rec.Code)
	}
}

// Mails nobody is sure about ask for one word: on the agent page the first of them, above the applications all.
func TestMailsThatNeedAWord(t *testing.T) {
	s := newScenery("mails", i18n.EN)
	home, list := s.get("/", false).Body.String(), s.get("/applications", false).Body.String()
	if !strings.Contains(home, `data-card="mail"`) || !strings.Contains(home, "Which application is this mail for?") {
		t.Error("the agent does not ask")
	}
	for _, want := range []string{"Which application is this mail for?", "Is this a no from Birkenweg Labs?", "Yes, a no", "To none of them", "Another application"} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	for _, k := range tracking.Categories {
		if k == tracking.CategoryOther {
			continue
		}
		for _, key := range []string{"mail.is.", "mail.yes."} {
			if views.T(t.Context(), key+string(k)) == key+string(k) {
				t.Errorf("no text for %s%s", key, k)
			}
		}
	}
}

func TestSilentCompany(t *testing.T) {
	s := newScenery("silent", i18n.EN)
	if home := s.get("/", false).Body.String(); !strings.Contains(home, "Shall I ask Birkenweg Labs how things stand?") {
		t.Error("the agent does not offer to ask")
	}
	if page := s.get("/applications/"+s.apps.byKey("sent").String(), false).Body.String(); !strings.Contains(page, "data-follow-up") || !strings.Contains(page, "I am still very interested.") {
		t.Error("the application lacks the question")
	}
}

func TestLinksInMails(t *testing.T) {
	if got := views.MailLinks("See https://a.example/x?y=1. Or http://b.example, javascript:alert(1) and https://c.example/z)"); !slices.Equal(got, []string{"https://a.example/x?y=1", "https://c.example/z"}) {
		t.Errorf("links: %v", got)
	}
}
