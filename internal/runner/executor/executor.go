package executor

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

// Errors of the executor. A value without a source stops the plan before anything is filled; the others concern one
// field and come back as Failures.
var (
	ErrNoProvenance  = errors.New("value without provenance")
	ErrFieldChanged  = errors.New("field is gone or not the planned one")
	ErrForeignOrigin = errors.New("field is on a foreign origin")
	ErrRefused       = errors.New("field kind is never filled")
	ErrUnsupported   = errors.New("field kind not supported yet")
	ErrNoOption      = errors.New("no option matches the value")
	ErrTooLong       = errors.New("value is longer than the field allows")
	ErrNotVerified   = errors.New("field does not show the value after filling")
)

// Failure is a field that did not take its value.
type Failure struct {
	Value   Value
	Options []string // what the field offers, when the value is none of it
	Err     error
}

// Failures are the fields of a plan that did not take their values; the rest of the plan is filled.
type Failures []Failure

func (f Failures) Error() string {
	out := make([]string, len(f))
	for i, x := range f {
		out[i] = fmt.Sprintf("field %q: %v", x.Value.Label, x.Err)
	}
	return strings.Join(out, "; ")
}

// Unwrap gives errors.Is every cause.
func (f Failures) Unwrap() []error {
	out := make([]error, len(f))
	for i, x := range f {
		out[i] = x.Err
	}
	return out
}

// optionError says which options a list has when none of them means the value.
type optionError struct {
	value   string
	options []string
}

func (e *optionError) Error() string {
	return fmt.Sprintf("%v: %q among %d", ErrNoOption, e.value, len(e.options))
}
func (e *optionError) Unwrap() error { return ErrNoOption }

// Value is one planned field value.
type Value struct {
	FieldID string
	Label   string   // label at planning time; the field must still carry it
	Text    string   // text, ISO date, option label or "true"/"false" for a single checkbox
	Alt     []string // other forms of the same value for lists that do not have Text, best first
	Options []string // choices of a checkbox group
	Files   []string // documents for a file field
	Source  string   // provenance (ADR 0013)
}

// Plan is what to fill and where it may go.
type Plan struct {
	Origins []string // origins (scheme://host) of the employer's application forms
	Values  []Value
}

// Filled records one filled field for the evidence page.
type Filled struct {
	FieldID string `json:"field_id"`
	Label   string `json:"label"`
	Shown   string `json:"shown"` // what the field shows afterwards
	Source  string `json:"source"`
	Kind    string `json:"kind,omitempty"` // field kind, so a checkbox shows as yes or no
	Value   Value  `json:"-"`              // what was planned
}

// Executor fills plans into the page of one run.
type Executor struct {
	Docs *browser.Documents
	Wait time.Duration // per click and upload; 0: 3 s
	// Alive is called before every field (nil: not needed).
	Alive func()
}

// Fill checks the whole plan first (provenance, origins), then fills and verifies field by field. A field that does not
// take its value is left empty and does not stop the others: they come back as Failures. Any other error means that
// the page is gone or the plan is wrong. It returns what was filled together with the latest page state.
func (x *Executor) Fill(st *browser.State, p Plan) (*browser.State, []Filled, error) {
	for _, v := range p.Values {
		if !ValidSource(v.Source) {
			return st, nil, fmt.Errorf("%w: field %q (%q)", ErrNoProvenance, v.Label, v.Source)
		}
	}
	if len(p.Origins) == 0 {
		return st, nil, fmt.Errorf("%w: plan names no origin", ErrForeignOrigin)
	}
	var done []Filled
	var failed Failures
	for _, v := range p.Values {
		if x.Alive != nil {
			x.Alive()
		}
		next, err := x.fill(st, p, v)
		if err != nil {
			fail := Failure{Value: v, Err: err}
			var oe *optionError
			if errors.As(err, &oe) {
				fail.Options = oe.options
			}
			failed = append(failed, fail)
			if !untouched(err) {
				if f, ok := st.Field(v.FieldID); ok && errors.Is(err, ErrNotVerified) && (f.Kind == "text" || f.Kind == "textarea") {
					_ = st.Type(v.FieldID, "") // half a value is worse than none
				}
				_ = st.Leave(v.FieldID)
				if next, err = st.Refresh(); err != nil {
					return st, done, errors.Join(failed, err)
				}
				st = next
			}
			continue
		}
		st = next
		label, shown, kind := v.Label, v.Text, ""
		if len(v.Files) > 0 {
			shown = strings.Join(v.Files, ", ")
		}
		if f, ok := st.Field(v.FieldID); ok {
			label, kind = f.Label, f.Kind
			if f.Value != "" || len(v.Files) == 0 {
				shown = f.Value
			}
		}
		done = append(done, Filled{FieldID: v.FieldID, Label: label, Shown: shown, Source: v.Source, Kind: kind, Value: v})
	}
	if len(failed) > 0 {
		return st, done, failed
	}
	return st, done, nil
}

// untouched reports errors from before anything happened to the field.
func untouched(err error) bool {
	for _, e := range []error{ErrFieldChanged, ErrForeignOrigin, ErrRefused, ErrTooLong, ErrUnsupported} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// Options opens a list and reads what it offers, then closes it again; nil for lists that only fill as one types.
func (x *Executor) Options(st *browser.State, id string) []string {
	if _, err := st.Click(id, x.wait()); err != nil {
		return nil
	}
	var out []string
	for deadline := time.Now().Add(min(x.wait(), 1500*time.Millisecond)); len(out) == 0 && time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
		opts, err := st.ListOptions(id)
		if err != nil {
			break
		}
		out = realOptions(opts)
	}
	_ = st.Leave(id)
	return out
}

// realOptions are the labels of a list without its messages ("No options", "Loading...").
func realOptions(opts []browser.Option) []string {
	var out []string
	for _, o := range opts {
		if l := strings.TrimSpace(o.Label); l != "" && !emptyListRx.MatchString(l) {
			out = append(out, l)
		}
	}
	return out
}

var emptyListRx = regexp.MustCompile(`(?i)^(no (options|results|matches)( found)?|loading.*|keine (optionen|ergebnisse|treffer).*|type to search.*|start typing.*|select(\.\.\.|…)?|please select|bitte (aus)?wählen)$`)

// MatchValue finds the option for a value or one of its other forms and returns the form that matched. The city of a
// "city, country" does not match a place of the same name elsewhere.
func MatchValue(v Value, options []string) (at int, form string, ok bool) {
	city, country, isPlace := strings.Cut(v.Text, ",")
	g := synonymGroup(normalize(country))
	for _, t := range append([]string{v.Text}, v.Alt...) {
		i, ok := Match(t, options)
		if !ok {
			continue
		}
		if isPlace && g >= groupCountries && t == strings.TrimSpace(city) && strings.Contains(options[i], ",") && !names(normalize(options[i]), synonyms[g]) {
			continue
		}
		return i, t, true
	}
	return -1, "", false
}

func (x *Executor) wait() time.Duration {
	if x.Wait > 0 {
		return x.Wait
	}
	return 3 * time.Second
}

// fill fills one value and returns the page state after it, with the value verified.
func (x *Executor) fill(st *browser.State, p Plan, v Value) (*browser.State, error) {
	f, ok := st.Field(v.FieldID)
	if !ok {
		if b, isButton := st.Button(v.FieldID); isButton {
			return x.toggle(st, p, b, v)
		}
	}
	if !ok || normalize(f.Label) != normalize(v.Label) {
		return st, ErrFieldChanged
	}
	fr, err := st.FrameOf(v.FieldID)
	if err != nil {
		return st, err
	}
	if !slices.Contains(p.Origins, fr.Origin()) {
		return st, fmt.Errorf("%w: %s", ErrForeignOrigin, fr.Origin())
	}
	want := v.Text
	switch f.Kind {
	case "password":
		return st, ErrRefused
	case "text", "textarea":
		if f.MaxLength > 0 && utf8.RuneCountInString(v.Text) > f.MaxLength {
			return st, fmt.Errorf("%w: %d > %d", ErrTooLong, utf8.RuneCountInString(v.Text), f.MaxLength)
		}
		if sameValue(f.Value, v.Text) {
			return st, nil
		}
		if err = st.Type(v.FieldID, v.Text); err == nil {
			return x.verify(st, v.FieldID, v.Text, sameValue)
		}
	case "date":
		if sameText(f.Value, v.Text) {
			return st, nil
		}
		err = st.SetValue(v.FieldID, v.Text)
	case "select":
		i, _, ok := MatchValue(v, labels(f.Options))
		if !ok {
			return st, &optionError{v.Text, labels(f.Options)}
		}
		want = f.Options[i].Label
		if sameText(f.Value, want) {
			return st, nil
		}
		err = st.SetValue(v.FieldID, f.Options[i].Value)
	case "richtext":
		if !sameText(f.Value, v.Text) {
			err = st.Type(v.FieldID, v.Text)
		}
	case "combobox":
		if f.Value != "" && sameChoice(f.Value, v.Text) {
			return st, nil
		}
		if want, err = x.combobox(st, v); err != nil {
			return st, err
		}
		return x.verify(st, v.FieldID, want, sameChoice)
	case "checkbox", "aria_checkbox", "aria_radio":
		on := v.Text == "true"
		if v.Text != "true" && v.Text != "false" {
			return st, fmt.Errorf("%w: checkbox takes true or false", ErrNoOption)
		}
		if (f.Value == "checked") == on {
			return st, nil
		}
		err = st.Choose(v.FieldID, on, x.wait())
		want = map[bool]string{true: "checked", false: ""}[on]
	case "radio":
		i, _, ok := MatchValue(v, labels(f.Options))
		if !ok {
			return st, &optionError{v.Text, labels(f.Options)}
		}
		want = f.Options[i].Label
		if f.Options[i].Checked {
			return st, nil
		}
		err = st.Choose(f.Options[i].ID, true, x.wait())
	case "checkbox_group":
		want, err = x.group(st, f, v)
	case "file":
		want = strings.Join(v.Files, ", ")
		if want != "" && (sameText(f.Value, want) || hasAllFiles(fr.Text, v.Files)) {
			return st, nil // also after the widget took the file and emptied its input
		}
		err = st.Upload(x.Docs, v.FieldID, v.Files, x.wait())
	default:
		return st, fmt.Errorf("%w: %s", ErrUnsupported, f.Kind)
	}
	if err != nil {
		return st, err
	}
	if f.Kind == "file" {
		return x.verifyFile(st, v.FieldID, v.Files)
	}
	if f.Kind == "richtext" { // the field reports at most its first 500 characters
		return x.verify(st, v.FieldID, want, func(shown, want string) bool {
			return strings.HasPrefix(strings.TrimSpace(want), strings.TrimSpace(shown)) && shown != ""
		})
	}
	return x.verify(st, v.FieldID, want, func(shown, want string) bool {
		return strings.TrimSpace(shown) == strings.TrimSpace(want)
	})
}

// verifyFile checks that a file upload is reflected either on the file input or as a file chip in the frame text.
func (x *Executor) verifyFile(st *browser.State, id string, files []string) (*browser.State, error) {
	want := strings.Join(files, ", ")
	deadline := time.Now().Add(x.wait())
	for {
		next, err := st.Refresh()
		if err != nil {
			return st, err
		}
		got, ok := next.Field(id)
		if ok && strings.TrimSpace(got.Value) == strings.TrimSpace(want) {
			return next, nil
		}
		if fr, err := next.FrameOf(id); err == nil && hasAllFiles(fr.Text, files) {
			return next, nil
		}
		if time.Now().After(deadline) {
			return next, fmt.Errorf("%w: shows %q, want %q", ErrNotVerified, got.Value, want)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func hasAllFiles(text string, files []string) bool {
	for _, fn := range files {
		if !strings.Contains(text, fn) {
			return false
		}
	}
	return len(files) > 0
}

// verify extracts the page again and checks what the field shows; some widgets render their value late.
func (x *Executor) verify(st *browser.State, id, want string, same func(shown, want string) bool) (*browser.State, error) {
	deadline := time.Now().Add(x.wait())
	for {
		next, err := st.Refresh()
		if err != nil {
			return st, err
		}
		got, ok := next.Field(id)
		if ok && same(got.Value, want) {
			return next, nil
		}
		if time.Now().After(deadline) {
			return next, fmt.Errorf("%w: shows %q, want %q", ErrNotVerified, got.Value, want)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// combobox opens the widget, finds the option that means the value (typing it when the list does not show it
// yet) and picks it. It returns the chosen option's label.
func (x *Executor) combobox(st *browser.State, v Value) (string, error) {
	if _, err := st.Click(v.FieldID, x.wait()); err != nil {
		return "", err
	}
	typed, again := false, len(v.Alt) == 0
	start := time.Now()
	var offered []string // the whole list, before typing filters it
	deadline := time.Now().Add(2 * x.wait())
	for {
		opts, err := st.ListOptions(v.FieldID)
		if err != nil {
			return "", err
		}
		if i, _, ok := MatchValue(v, labels(opts)); ok {
			if _, err := st.Click(opts[i].ID, x.wait()); err == nil {
				return opts[i].Label, nil
			} else if !errors.Is(err, browser.ErrUnknownID) && !errors.Is(err, browser.ErrNotVisible) {
				return "", err
			} // the list was rendered again: read it once more
		}
		if list := realOptions(opts); !typed && len(list) > len(offered) {
			offered = list
		}
		if !typed {
			typed = true
			if f, ok := st.Field(v.FieldID); ok && isTypable(f) {
				if err := st.Type(v.FieldID, v.Text); err != nil {
					return "", err
				}
			}
		}
		if !again && time.Since(start) > x.wait() { // no suggestion for "Berlin, Germany": try "Berlin"
			again = true
			if f, ok := st.Field(v.FieldID); ok && isTypable(f) {
				if err := st.Type(v.FieldID, v.Alt[0]); err != nil {
					return "", err
				}
			}
		}
		if time.Now().After(deadline) {
			return "", &optionError{v.Text, offered}
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// isTypable reports a combobox that is a text input (react-select, autocompletes), not a listbox button.
func isTypable(f browser.Field) bool { return f.InputType != "" }

// sameText compares two plain text field values after trimming surrounding whitespace.
func sameText(shown, want string) bool {
	return strings.TrimSpace(shown) == strings.TrimSpace(want)
}

// sameValue also accepts what forms make of a value while it is typed: spaces and signs in numbers, the international
// prefix of a phone number shown in a field of its own.
func sameValue(shown, want string) bool {
	if sameText(shown, want) {
		return true
	}
	if shown == "" {
		return false
	}
	if a := plainRx.ReplaceAllString(strings.ToLower(shown), ""); a != "" && a == plainRx.ReplaceAllString(strings.ToLower(want), "") {
		return true
	}
	if !strings.HasPrefix(strings.TrimSpace(want), "+") {
		return false
	}
	a, b := strings.TrimLeft(notDigitRx.ReplaceAllString(shown, ""), "0"), notDigitRx.ReplaceAllString(want, "")
	return len(a) >= 6 && strings.HasSuffix(b, a)
}

var (
	plainRx    = regexp.MustCompile(`[\s.,()/\-]+`)
	notDigitRx = regexp.MustCompile(`\D+`)
)

// sameChoice compares what a combobox shows with the chosen option: widgets often show a short form ("+49" for
// "Germany +49").
func sameChoice(shown, chosen string) bool {
	s, c := normalize(shown), normalize(chosen)
	return s != "" && c != "" && (s == c || strings.Contains(" "+c+" ", " "+s+" ") || strings.Contains(" "+s+" ", " "+c+" "))
}

// toggle presses or releases a button with aria-pressed (yes/no answers as buttons).
func (x *Executor) toggle(st *browser.State, p Plan, b browser.Button, v Value) (*browser.State, error) {
	if normalize(b.Text) != normalize(v.Label) || (v.Text != "true" && v.Text != "false") {
		return st, ErrFieldChanged
	}
	if b.Kind == "submit" { // a toggle never sends a form: only the engine's submit path may click those
		return st, ErrRefused
	}
	fr, err := st.FrameOf(b.ID)
	if err != nil {
		return st, err
	}
	if !slices.Contains(p.Origins, fr.Origin()) {
		return st, fmt.Errorf("%w: %s", ErrForeignOrigin, fr.Origin())
	}
	on := v.Text == "true"
	if b.Pressed != on {
		if _, err := st.Click(b.ID, x.wait()); err != nil {
			return st, err
		}
	}
	deadline := time.Now().Add(x.wait())
	for {
		next, err := st.Refresh()
		if err != nil {
			return st, err
		}
		if got, ok := next.Button(b.ID); ok && got.Pressed == on {
			return next, nil
		}
		if time.Now().After(deadline) {
			return next, fmt.Errorf("%w: button %q not pressed=%v", ErrNotVerified, b.Text, on)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// group sets a checkbox group to exactly the wanted choices.
func (x *Executor) group(st *browser.State, f browser.Field, v Value) (string, error) {
	opts := labels(f.Options)
	wanted := map[int]bool{}
	for _, o := range v.Options {
		i, ok := Match(o, opts)
		if !ok {
			return "", &optionError{o, opts}
		}
		wanted[i] = true
	}
	var shown []string
	for i, o := range f.Options {
		if wanted[i] {
			shown = append(shown, o.Label)
		}
		if wanted[i] != o.Checked {
			if err := st.Choose(o.ID, wanted[i], x.wait()); err != nil {
				return "", err
			}
		}
	}
	return strings.Join(shown, "; "), nil
}

func labels(opts []browser.Option) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Label
	}
	return out
}
