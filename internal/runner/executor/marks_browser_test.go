//go:build browser

package executor

import (
	"fmt"
	"strings"
	"testing"
)

// Required marks, questions and groups as the application systems draw them.
func TestExtractMarksAndGroups(t *testing.T) {
	f := open(t)
	f.goTo("form_marks.html")
	st, err := extract(f)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, fd := range st.Fields() {
		req := "opt"
		if fd.Required {
			req = "REQ"
		}
		label, _, _ := strings.Cut(fd.Label, " | (placeholder")
		var opts []string
		for _, o := range fd.Options {
			opts = append(opts, o.Label)
		}
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s %s %s [%s] %s", req, fd.Kind, label, fd.Section, strings.Join(opts, ", "))))
	}
	want := []string{
		"REQ text Vorname [About you]",
		"REQ text Nachname [About you]",
		"REQ text E-Mail [About you]",
		"opt text Telefon [About you]",
		"opt text Mitarbeiter*in, die dich empfohlen hat [About you]",
		"REQ file Lebenslauf [About you]",
		"REQ radio Do you have experience with Kubernetes? [Questions] Yes, No",
		"REQ checkbox_group Which clouds have you used? [Questions] AWS, Azure, None of these",
		"opt checkbox_group Which databases have you used? [Questions] PostgreSQL, None of these",
		"REQ checkbox_group How many years of Go? [Questions] 0 to 3 years, 4 to 6 years",
		"REQ select Where did you first hear about this job? [Questions] LinkedIn, Friend",
		"REQ select Rate your Docker skills [Questions] 1, 2, 3, 4, 5",
		"REQ radio Preferred shift [Questions] Early, Late",
		"REQ radio How well do you speak German? [Questions] B2, C1",
		"opt select Start date Month [Questions] April",
		"opt select Start date Year [Questions] 2027",
		"REQ checkbox You may have to prove your right to work. | Acknowledged [Questions]",
		"opt textarea Anything else? [Questions]",
		"REQ checkbox I have read the privacy notice of the company and agree to it [Legal agreements]",
		"opt checkbox I agree that you keep my data for other jobs [Legal agreements]",
	}
	for i := range max(len(got), len(want)) {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("field %d\n got %s\nwant %s", i, g, w)
		}
	}
	for _, fd := range st.Fields() {
		if strings.HasPrefix(fd.Label, "Do you have") && fd.Hint != "Any distribution counts." {
			t.Errorf("hint %q", fd.Hint)
		}
	}
}

func TestFillDrawnWidgets(t *testing.T) {
	f := open(t)
	f.goTo("form_marks.html")
	x := &Executor{Docs: f.docs}
	st, _ := extract(f)
	group := func(label string, choices ...string) Value {
		v := f.field("checkbox_group", label, "", "answer#1")
		v.Options = choices
		return v
	}
	_, done, err := x.Fill(st, Plan{Origins: []string{f.url}, Values: []Value{
		f.field("radio", "Do you have experience", "No", "answer#1"),
		group("Which clouds", "AWS", "None of these"),
		group("Which databases", "None of these"),
		group("How many years", "4 to 6 years"),
		f.field("select", "Where did you", "LinkedIn", "answer#1"),
		f.field("select", "Rate your", "4", "answer#1"),
		f.field("radio", "Preferred shift", "Late", "answer#1"),
		f.field("radio", "How well", "C1", "answer#1"),
		f.field("checkbox", "I have read", "true", "answer#1"),
	}})
	if err != nil {
		t.Fatalf("fill: %v (done %+v)", err, done)
	}
	got := f.page.MustEval(`() => [...document.querySelectorAll("input:checked")].map((e) => e.name || e.id).join("|") + "|" + document.getElementById("slide").value`).Str()
	if got := f.page.MustEval(`() => document.querySelector("[role=menuitemradio][aria-checked=true]").textContent`).Str(); got != "C1" {
		t.Fatalf("menu shows %q", got)
	}
	if want := "AWS|None of these|None of these|772|candidate.agreements.0.consent|4"; got != want {
		t.Fatalf("checked %q, want %q", got, want)
	}
}
