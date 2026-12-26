package agent

import (
	"context"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/runner/engine"
)

func TestSlotsFreeWhileRunsWait(t *testing.T) {
	s := newSlots(2, 50*time.Millisecond)
	ctx := context.WithValue(t.Context(), waitKey{}, s)
	if !s.free() {
		t.Fatal("empty runner must lease")
	}
	s.start()
	s.start()
	if s.free() {
		t.Fatal("two working runs fill two slots")
	}
	var parked []string
	wait := func(name string) *wait { return startWaiting(ctx, func() { parked = append(parked, name) }) }
	a := wait("a")
	if !s.free() {
		t.Fatal("a run waiting for the user frees its slot")
	}
	s.start()
	b := wait("b")
	s.start()
	if s.free() {
		t.Fatal("two slots work, two browsers wait")
	}
	c := wait("c")
	if s.free() {
		t.Fatal("four browsers, and nobody has waited long")
	}
	time.Sleep(100 * time.Millisecond)
	a.touch() // its user is at it
	if !s.free() {
		t.Fatal("a runner full of waiting browsers must go on")
	}
	s.start()
	if len(parked) != 1 || parked[0] != "b" {
		t.Fatalf("parked %v, want the one that waited longest without its user", parked)
	}
	begin := time.Now()
	go func() { time.Sleep(200 * time.Millisecond); b.done(); s.end() }()
	if s.room(ctx, 5*time.Second); time.Since(begin) < 150*time.Millisecond || time.Since(begin) > 3*time.Second {
		t.Fatalf("the new run started after %v, the browser closed after 200ms", time.Since(begin))
	}
	a.done()
	c.done()
	if s.free() {
		t.Fatal("four working runs")
	}
	if newSlots(0, 0).parallel != 1 {
		t.Fatal("zero means one slot")
	}
}

func TestFormAnswerableQuestionsOnly(t *testing.T) {
	field := engine.Question{Kind: "field", Label: "Start date"}
	if !formAnswerable([]engine.Question{field}) || formAnswerable(nil) ||
		formAnswerable([]engine.Question{field, {Kind: "captcha"}}) ||
		formAnswerable([]engine.Question{{Kind: "security_code"}}) {
		t.Fatal("only plain field questions free the browser early")
	}
}

func TestNoFormReason(t *testing.T) {
	if r := noFormReason("https://www.arbeitsagentur.de/jobsuche/jobdetail/1", engine.ErrNoForm); r !=
		"external: www.arbeitsagentur.de shows the posting but no application form; apply there or mark it as applied" {
		t.Errorf("portal: %q", r)
	}
	if r := noFormReason("https://acme.example/careers/1", engine.ErrEmailApply); r != "external: apply by email on acme.example" {
		t.Errorf("email: %q", r)
	}
	if r := noFormReason("https://acme.example/careers/1", engine.ErrSignIn); r != "account: an account is needed on acme.example" {
		t.Errorf("sign-in: %q", r)
	}
	if r := noFormReason("https://acme.example/careers/1", engine.ErrNoForm); r != "no application form found on acme.example" {
		t.Errorf("other: %q", r)
	}
}

func TestWebAddress(t *testing.T) {
	for s, want := range map[string]bool{
		"https://boards.example/jobs/1": true, "http://jobs.example/1": true, "HTTPS://jobs.example/": true,
		"file:///etc/passwd": false, "chrome://settings": false, "data:text/html,x": false, "about:blank": false, "": false,
	} {
		if got := webAddress(s); got != want {
			t.Errorf("webAddress(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestCodeAnswersAreNoSavedAnswers(t *testing.T) {
	asked := []engine.Question{{Kind: "field", Label: "Notice period"}, {Kind: "security_code", Label: "Security code *"}}
	if !isCode(asked, "Security code") || isCode(asked, "Notice period") || isCode(asked[:1], "Security code") {
		t.Error("only the answer to the code question is a code")
	}
	if !isCode(asked[1:], "") {
		t.Error("the only question of the run is the code")
	}
}
