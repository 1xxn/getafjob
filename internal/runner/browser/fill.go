package browser

import (
	"fmt"
	"net/url"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

// focusJS focuses an element and selects its content, so that inserted text replaces it.
var focusJS = `(id) => {
  const el = (` + findJS + `)(id);
  if (!el) return false;
  el.focus();
  if (typeof el.select === "function") el.select();
  else if (el.isContentEditable) {
    const r = document.createRange(); r.selectNodeContents(el);
    const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r);
  }
  return document.activeElement === el || el.contains(document.activeElement) ||
    (el.getRootNode().activeElement === el);
}`

// setJS sets the value of an input, textarea or select through the native setter (frameworks like React watch
// it) and fires input and change.
var setJS = `(arg) => {
  const el = (` + findJS + `)(arg.id);
  if (!el) return false;
  const proto = el.tagName === "SELECT" ? HTMLSelectElement.prototype
    : el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value").set.call(el, arg.value);
  el.setAttribute("data-gaj-set", "1");
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return true;
}`

// Type replaces the content of a text field in any frame with text, as a paste would: the field gets focus,
// its content is selected and the text is inserted in one step (no simulated keystrokes). Empty text clears it.
func (s *State) Type(id, text string) error {
	f, err := s.FrameOf(id)
	if err != nil {
		return err
	}
	if text == "" {
		return s.set(f, id, "")
	}
	if f.far != nil {
		v, err := f.run(typeJS, map[string]string{"id": id, "value": text})
		if err == nil && !v.Bool() {
			err = fmt.Errorf("%w: %q", ErrUnknownID, id)
		}
		return err
	}
	v, err := f.run(focusJS, id)
	if err != nil {
		return err
	}
	if !v.Bool() {
		return fmt.Errorf("%w: %q did not take the focus", ErrUnknownID, id)
	}
	return proto.InputInsertText{Text: text}.Call(s.Frames[0].page)
}

// SetValue sets a select (by option value) or a date or time input (ISO form), which cannot be typed into
// reliably across locales.
func (s *State) SetValue(id, value string) error {
	f, err := s.FrameOf(id)
	if err != nil {
		return err
	}
	return s.set(f, id, value)
}

func (s *State) set(f *Frame, id, value string) error {
	v, err := f.run(setJS, map[string]string{"id": id, "value": value})
	if err != nil {
		return err
	}
	if !v.Bool() {
		return fmt.Errorf("%w: %q", ErrUnknownID, id)
	}
	return nil
}

// Refresh extracts the page again; element IDs of unchanged elements stay the same.
func (s *State) Refresh() (*State, error) { return Extract(s.page) }

// Field returns the field with an ID.
func (s *State) Field(id string) (Field, bool) {
	f, err := s.FrameOf(id)
	if err != nil {
		return Field{}, false
	}
	for _, fd := range f.Fields {
		if fd.ID == id {
			return fd, true
		}
	}
	return Field{}, false
}

// Origin returns the origin (scheme://host[:port]) whose content the frame shows; about:blank, about:srcdoc
// and similar frames show their parent's.
func (f *Frame) Origin() string {
	u, err := url.Parse(f.URL)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	if f.parent != nil {
		return f.parent.Origin()
	}
	return ""
}

// Leave takes the focus from a field, closes its open list and empties what was typed into it without choosing.
func (s *State) Leave(id string) error {
	f, err := s.FrameOf(id)
	if err != nil {
		return err
	}
	v, err := f.run(leaveJS, id)
	if err != nil || !v.Bool() {
		return err
	}
	_, err = s.Click(id, 300*time.Millisecond) // a list that stays open closes with the button that opened it
	return err
}

// leaveJS reports whether the list of the element is still open.
var leaveJS = `(id) => {
  const el = (` + findJS + `)(id);
  if (!el) return false;
  if (el.tagName === "INPUT" && (el.getAttribute("role") === "combobox" || el.getAttribute("aria-autocomplete")) && el.value) {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(el, "");
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }
  (` + blurJS + `)();
  return el.getAttribute("aria-expanded") === "true" && el.tagName !== "INPUT";
}`

// optionsJS tags the visible options of open listboxes in a frame (portals included) and returns them.
const optionsJS = `(prefix) => {
  const shown = (e) => { const r = e.getBoundingClientRect(); const cs = getComputedStyle(e);
    return r.width >= 1 && r.height >= 1 && cs.visibility !== "hidden" && cs.display !== "none"; };
  const out = [];
  let n = 0;
  for (const el of document.querySelectorAll('[role="option"]')) {
    if (!shown(el) || el.getAttribute("aria-disabled") === "true") continue;
    const id = prefix + "o" + (++n);
    el.setAttribute("data-gaj", id);
    out.push({ id, label: (el.innerText || el.textContent || "").replace(/\s+/g, " ").trim().slice(0, 200) });
    if (out.length >= 300) break;
  }
  return out;
}`

// ListOptions returns the visible options of the open listboxes in the frame of an element, tagged so that
// Click can choose one.
func (s *State) ListOptions(id string) ([]Option, error) {
	f, err := s.FrameOf(id)
	if err != nil {
		return nil, err
	}
	v, err := f.run(optionsJS, fmt.Sprintf("%d-", f.Index))
	if err != nil {
		return nil, err
	}
	var opts []Option
	return opts, decode(v, &opts)
}

// Button returns the button with an ID.
func (s *State) Button(id string) (Button, bool) {
	f, err := s.FrameOf(id)
	if err != nil {
		return Button{}, false
	}
	for _, b := range f.Buttons {
		if b.ID == id {
			return b, true
		}
	}
	return Button{}, false
}
