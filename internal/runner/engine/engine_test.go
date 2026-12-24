package engine

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

func TestButtonTexts(t *testing.T) {
	for text, want := range map[string]string{
		"Submit application": "final", "Bewerbung absenden": "final", "Jetzt bewerben": "final", "Apply": "final",
		"Send": "final", "Bewerbung einreichen": "final", "Bewerben": "final", "Senden": "final",
		"Weiter": "next", "Next": "next", "Continue": "next", "Fortfahren": "next",
		"Review application": "next", "Bewerbung überprüfen": "next", "Vorschau": "next",
		"Save draft": "", "Sender settings": "", "Applying tips": "",
	} {
		got := ""
		switch {
		case finalRx.MatchString(text):
			got = "final"
		case nextRx.MatchString(text):
			got = "next"
		}
		if got != want {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
}

func TestFieldQuestion(t *testing.T) {
	for label, want := range map[string]string{
		"Phone | (placeholder: +49 30 123)": "Phone", "(placeholder: Your e-mail)": "Your e-mail", "Name": "Name", "": "field_7",
	} {
		q := FieldQuestion(browser.Field{Label: label, Name: "field_7", Hint: "h", Invalid: true, Error: "Please fill this in"})
		if q.Label != want || q.Hint != "Please fill this in h" {
			t.Errorf("%q: %+v, want %q", label, q, want)
		}
	}
}

// Only a clear send or next text is clicked; any other form button parks the run, so a click never sends an
// application past the register, and a submit-type helper button (add position) is never taken for "next".
func TestFormButton(t *testing.T) {
	st := func(texts ...string) *browser.State {
		f := &browser.Frame{Fields: []browser.Field{{ID: "0-1", Kind: "text", Form: "f"}}}
		for i, t := range texts {
			f.Buttons = append(f.Buttons, browser.Button{ID: "0-b" + string(rune('a'+i)), Text: t, Kind: "submit", Form: "f"})
		}
		return &browser.State{Frames: []*browser.Frame{f}}
	}
	for _, c := range []struct {
		texts []string
		want  string
		final bool
	}{
		{[]string{"+ Add position", "Weiter"}, "Weiter", false},
		{[]string{"Save draft", "Submit application"}, "Submit application", true},
		{[]string{"Bewerben"}, "Bewerben", true},
	} {
		b, final, err := formButton(st(c.texts...), executor.Plan{})
		if err != nil || b.Text != c.want || final != c.final {
			t.Errorf("%v = %q final=%v err=%v; want %q final=%v", c.texts, b.Text, final, err, c.want, c.final)
		}
	}
	if _, _, err := formButton(st("Los"), executor.Plan{}); err == nil {
		t.Error("an unclear button was accepted")
	}
}

// Only a message that clearly refuses the form may lead to another submit.
func TestNewErrors(t *testing.T) {
	state := func(msgs ...string) *browser.State { return &browser.State{Frames: []*browser.Frame{{Errors: msgs}}} }
	for msg, want := range map[string]bool{
		"Please upload your resume. Your application was not sent.":                true,
		"This field is required":                                                   true,
		"Bitte die Pflichtfelder ausfüllen":                                        true,
		"Deine Bewerbung wurde nicht gesendet":                                     true,
		"Please check your email":                                                  false,
		"Thank you! Please select a time for a call":                               false,
		"Your application has been received. Required documents can follow.":       false,
		"Ihre Bewerbung ist eingegangen. Bitte bestätigen Sie Ihre E-Mail-Adresse": false,
		"We use cookies": false,
	} {
		if got := len(newErrors(state(), state(msg))) == 1; got != want {
			t.Errorf("%q refuses = %v, want %v", msg, got, want)
		}
	}
	if got := newErrors(state("This field is required"), state("This field is required")); len(got) != 0 {
		t.Errorf("a message from before the click counts: %v", got)
	}
}

func TestConfirmation(t *testing.T) {
	yes := []browser.Frame{
		{Headings: []string{"Vielen Dank für Ihre Bewerbung!"}},
		{Text: "Thank you for applying. Your application has been received."},
		{URL: "https://jobs.example.org/apply/confirmation"},
		{Text: "Wir haben deine Bewerbung erhalten."},
		{Text: "Thanks for applying! We will be in touch."},
		{Headings: []string{"Application submitted"}},
		{Text: "Your application was successfully submitted."},
		{Text: "We've received your application"},
		{Text: "Danke für deine Bewerbung"},
		{Text: "Deine Bewerbung wurde erfolgreich übermittelt"},
	}
	no := []browser.Frame{
		{Headings: []string{"Apply: Backend Engineer"}, Text: "Please fill in the form."},
		{Text: "Thank you for your interest in our company."},
		{Text: "Your application was not submitted."},
		{Text: "Deine Bewerbung wurde nicht gesendet."},
		{Text: "Application form. Submitted documents are kept for six months."},
		{Text: "Applications are received until May."},
	}
	for _, f := range yes {
		if !confirmation(&browser.State{Frames: []*browser.Frame{&f}}) {
			t.Errorf("not recognized: %+v", f)
		}
	}
	for _, f := range no {
		if confirmation(&browser.State{Frames: []*browser.Frame{&f}}) {
			t.Errorf("false confirmation: %+v", f)
		}
	}
}

func TestCaptchaRequiresToken(t *testing.T) {
	unsolved := &browser.State{Frames: []*browser.Frame{{
		Captcha:      []browser.Captcha{{Cls: "cf-turnstile", Visible: true, Challenge: true}},
		CaptchaToken: false,
	}}}
	if qs := captcha(unsolved); len(qs) != 1 || qs[0].Kind != "captcha" || qs[0].Label != "cf-turnstile" {
		t.Fatalf("unsolved captcha = %+v", qs)
	}
	solved := &browser.State{Frames: []*browser.Frame{{
		Captcha:      []browser.Captcha{{Cls: "cf-turnstile", Visible: true, Challenge: true}},
		CaptchaToken: true,
	}}}
	if qs := captcha(solved); len(qs) != 0 {
		t.Fatalf("solved captcha still asked: %+v", qs)
	}
}

func TestSecurityCodeDetection(t *testing.T) {
	st := &browser.State{Frames: []*browser.Frame{{Fields: []browser.Field{
		{ID: "0-1", Kind: "text", Label: "First Name *", Value: "Max"},
		{ID: "0-2", Kind: "text", Label: "Security code sent to your email *", Name: "security_code"},
	}}}}
	qs := securityCode(st)
	if len(qs) != 1 || qs[0].Kind != "security_code" || qs[0].FieldID != "0-2" {
		t.Fatalf("securityCode = %+v", qs)
	}
	st.Frames[0].Fields[1].Value = "A1B2C3D4"
	if qs := securityCode(st); len(qs) != 0 {
		t.Fatalf("filled security code still asked: %+v", qs)
	}
}

func TestApplyAndRejectRegexes(t *testing.T) {
	for _, txt := range []string{
		"Externe Seite öffnen",
		"Zur Stellenanzeige",
		"Zum Original",
		"View original",
		"Apply on company site",
		"Jetzt bewerben",
		"I'm interested",
		"I’m interested",
		"Ich bin interessiert",
		"Start application",
	} {
		if !applyRx.MatchString(txt) || notApplyRx.MatchString(txt) {
			t.Errorf("applyRx should match %q", txt)
		}
	}
	for _, txt := range []string{"Apply filters", "How to apply", "Apply later"} {
		if !notApplyRx.MatchString(txt) {
			t.Errorf("%q does not lead to a form", txt)
		}
	}
	for _, txt := range []string{"Alle Cookies ablehnen", "Nur notwendige Cookies", "Reject all"} {
		if !rejectRx.MatchString(txt) {
			t.Errorf("rejectRx should match %q", txt)
		}
	}
}

type noopCoord struct{}

func (noopCoord) Checkpoint(context.Context, Checkpoint) error          { return nil }
func (noopCoord) Ask(context.Context, []Question) error                 { return nil }
func (noopCoord) BeginSubmit(context.Context) error                     { return nil }
func (noopCoord) Submitted(context.Context, bool, browser.Effect) error { return nil }
func (noopCoord) Bounced(context.Context, string) error                 { return nil }
func (noopCoord) Unclear(context.Context, browser.Effect) error         { return nil }
func (noopCoord) Park(context.Context, string, []byte) error            { return nil }

func TestRunLogsContainNoPII(t *testing.T) {
	var buf bytes.Buffer
	e := &Engine{
		Coord:  noopCoord{},
		Logger: slog.New(slog.NewTextHandler(&buf, nil)),
	}
	_ = e.ask(context.Background(), []Question{{Kind: "field", Label: "Secret Question Max-Mustermann"}})
	_ = e.park(context.Background(), nil, "fill: secret-value-Max-Mustermann")
	out := buf.String()
	if !strings.Contains(out, "step=ask") || !strings.Contains(out, "reason_code=fill") {
		t.Fatalf("expected structured step and reason_code in logs, got %q", out)
	}
	if strings.Contains(out, "Max-Mustermann") || strings.Contains(out, "secret-value") {
		t.Fatalf("sensitive field/value leaked into logs: %q", out)
	}
}
