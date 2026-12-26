package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

// Effect is what a click changed. A click without any effect did nothing a person could see.
type Effect struct {
	Navigated  bool     `json:"navigated,omitempty"`   // a frame changed its URL or loaded another document
	NewTargets []string `json:"new_targets,omitempty"` // target IDs of new tabs or popups
	DOM        bool     `json:"dom,omitempty"`         // elements or attributes changed
	Input      bool     `json:"input,omitempty"`       // an input or change event fired (checkboxes, radios)
	Request    bool     `json:"request,omitempty"`     // the page loaded a resource or sent a request
	Scrolled   bool     `json:"scrolled,omitempty"`
	Invalid    []string `json:"invalid,omitempty"` // fields the browser's own validation rejected
}

// Any reports whether the click had a visible effect.
func (e Effect) Any() bool {
	return e.Navigated || len(e.NewTargets) > 0 || e.DOM || e.Input || e.Request || e.Scrolled || len(e.Invalid) > 0
}

// ErrNotVisible reports an element without a visible area (hidden, collapsed or detached).
var ErrNotVisible = errors.New("element is not visible")

// NoEffectError reports a submit that changed nothing, also on the retry; the screenshot shows the page.
type NoEffectError struct {
	Screenshot []byte
}

func (e *NoEffectError) Error() string { return "submit had no effect, also on the retry" }

// probeJS counts what happens in a frame from the first call on: DOM mutations, input and change events,
// scrolling, invalid events (native validation) and loaded resources. It changes nothing on the page.
const probeJS = `() => {
  if (!window.__gajProbe) {
    const s = { dom: 0, input: 0, scroll: 0, pointer: 0, invalid: [] };
    new MutationObserver((rs) => { s.dom += rs.length; })
      .observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    addEventListener("pointerdown", () => { s.pointer++; }, true);
    addEventListener("input", () => { s.input++; }, true);
    addEventListener("change", () => { s.input++; }, true);
    addEventListener("scroll", () => { s.scroll++; }, true);
    addEventListener("invalid", (e) => {
      s.invalid.push(e.target.getAttribute("data-gaj") || e.target.name || "");
    }, true);
    window.__gajProbe = s;
  }
  const s = window.__gajProbe;
  return { dom: s.dom, input: s.input, scroll: s.scroll, pointer: s.pointer, invalid: s.invalid.slice(),
    href: location.href, origin: performance.timeOrigin,
    res: performance.getEntriesByType("resource").length };
}`

type probe struct {
	DOM     int      `json:"dom"`
	Input   int      `json:"input"`
	Scroll  int      `json:"scroll"`
	Pointer int      `json:"pointer"`
	Invalid []string `json:"invalid"`
	Href    string   `json:"href"`
	Origin  float64  `json:"origin"`
	Res     int      `json:"res"`
}

// pointJS scrolls an element into the middle of its frame and returns where to click it, in frame coordinates. A hidden
// radio or checkbox is clicked where a person would: on the drawn box or its label, but never on a link in the text.
var pointJS = `(id) => {
  const el = (` + findJS + `)(id);
  if (!el) return null;
  const drawn = (e) => { if (!e) return false; const r = e.getBoundingClientRect(); return r.width >= 1 && r.height >= 1 && getComputedStyle(e).visibility !== "hidden"; };
  let t = el;
  if (!drawn(el)) {
    const root = el.getRootNode();
    const named = (el.getAttribute("aria-labelledby") || "").split(/\s+/).filter(Boolean).map((i) => root.getElementById ? root.getElementById(i) : null);
    t = [el.closest('[role="checkbox"], [role="radio"]'), ...(el.labels || []), ...named, el.closest("label")].find(drawn) || el;
  }
  t.scrollIntoView({ block: "center", inline: "center" });
  const r = t.getBoundingClientRect();
  let x = r.left + r.width / 2, y = r.top + r.height / 2;
  if (!t.closest("a, button") && t.querySelector("a[href]")) {
    const free = [[8, 8], [8, r.height / 2], [r.width / 2, r.height / 2], [r.width - 8, r.height / 2], [r.width / 4, r.height / 2]]
      .find(([dx, dy]) => { const at = document.elementFromPoint(r.left + dx, r.top + dy); return at && t.contains(at) && !at.closest("a"); });
    if (free) { x = r.left + free[0]; y = r.top + free[1]; }
  }
  return { x, y, w: r.width, h: r.height };
}`

// checkedJS reads whether a radio, checkbox or toggle is chosen; null when it has no such state.
var checkedJS = `(id) => {
  const el = (` + findJS + `)(id);
  if (!el) return null;
  if (typeof el.checked === "boolean" && el.type !== "submit") return el.checked;
  const s = el.getAttribute("aria-checked") || el.getAttribute("aria-pressed");
  return s === null ? null : s === "true";
}`

// offsetJS scrolls the parent frame so that the target point pt inside the iframe sits near the middle of the
// parent viewport, then returns where the iframe's content starts in its own frame.
const offsetJS = `function (pt) {
  const cs = getComputedStyle(this);
  const padX = this.clientLeft + (parseFloat(cs.paddingLeft) || 0);
  const padY = this.clientTop + (parseFloat(cs.paddingTop) || 0);
  let r = this.getBoundingClientRect();
  if (pt) {
    window.scrollBy(r.left + padX + pt.x - window.innerWidth / 2, r.top + padY + pt.y - window.innerHeight / 2);
  } else {
    this.scrollIntoView({ block: "center", inline: "center" });
  }
  r = this.getBoundingClientRect();
  return { x: r.left + padX, y: r.top + padY };
}`

type point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// run evaluates a JS function with one argument in the frame and returns the value.
func (f *Frame) run(fn string, arg any) (_ gson.JSON, err error) {
	defer caught(&err)
	if f.far != nil {
		return f.farRun(fn, arg)
	}
	if f.sess != nil {
		res, err := f.sess.eval(call(fn, arg), true)
		if err != nil {
			return gson.JSON{}, err
		}
		return res.Value, nil
	}
	res, err := f.page.Eval(fn, arg)
	if err != nil {
		return gson.JSON{}, err
	}
	return res.Value, nil
}

func (f *Frame) probe() (probe, error) {
	var p probe
	v, err := f.run(probeJS, nil)
	if err != nil {
		return p, err
	}
	return p, decode(v, &p)
}

// decode copies a JS value into a Go value.
func decode(v gson.JSON, out any) error { return json.Unmarshal([]byte(v.JSON("", "")), out) }

// point returns where an element is on the top page. Scrolling inside an out-of-process iframe moves its
// parents asynchronously, so it measures until two results agree.
func (s *State) point(id string) (point, error) {
	prev, err := s.measure(id)
	for range 10 {
		if err != nil {
			return point{}, err
		}
		time.Sleep(50 * time.Millisecond)
		var next point
		if next, err = s.measure(id); err == nil && next == prev {
			return next, nil
		}
		prev = next
	}
	return prev, err
}

// measure scrolls an element and every iframe around it into view and returns its center on the top page.
func (s *State) measure(id string) (point, error) {
	f, err := s.FrameOf(id)
	if err != nil {
		return point{}, err
	}
	var chain []*Frame
	for fr := f; fr.parent != nil; fr = fr.parent {
		chain = append(chain, fr)
	}
	v, err := f.run(pointJS, id)
	if err != nil {
		return point{}, err
	}
	if v.Nil() {
		return point{}, fmt.Errorf("%w: %q", ErrUnknownID, id)
	}
	var pt point
	if err := decode(v, &pt); err != nil {
		return point{}, err
	}
	if pt.W < 1 || pt.H < 1 {
		return point{}, fmt.Errorf("%w: %q", ErrNotVisible, id)
	}
	if f.far != nil {
		return pt, nil // its press happens in the frame itself
	}
	for _, fr := range chain {
		x, y, err := fr.iframe.offset(pt)
		if err != nil {
			return point{}, err
		}
		pt.X += x
		pt.Y += y
	}
	return pt, nil
}

// Choose sets a radio, checkbox or toggle with a click. Some drawn widgets lay another element over the box that takes no
// clicks, others keep the choices in a closed menu: then the element itself is activated, as the keyboard would.
func (s *State) Choose(id string, on bool, wait time.Duration) error {
	f, err := s.FrameOf(id)
	if err != nil {
		return err
	}
	_, err = s.Click(id, wait)
	hidden := errors.Is(err, ErrNotVisible)
	if err != nil && !hidden {
		return err
	}
	for deadline := time.Now().Add(min(wait, 1500*time.Millisecond)); ; time.Sleep(pollEvery) {
		v, err := f.run(checkedJS, id)
		if err != nil || v.Nil() || v.Bool() == on {
			return nil //nolint:nilerr // the page changed; the caller verifies the field
		}
		if hidden || time.Now().After(deadline) {
			break
		}
	}
	if err := s.Press(id); !errors.Is(err, ErrUnknownID) {
		return err
	}
	return nil // the page changed; the caller verifies the field
}

// Press activates an element as the keyboard would, wherever it is and whatever lies over it.
func (s *State) Press(id string) error {
	f, err := s.FrameOf(id)
	if err != nil {
		return err
	}
	v, err := f.run(activateJS, id)
	if err != nil {
		return err
	}
	if !v.Bool() {
		return fmt.Errorf("%w: %q", ErrUnknownID, id)
	}
	return nil
}

// goneJS reports whether an element has left the page or fades out of it.
var goneJS = `(id) => {
  const el = (` + findJS + `)(id);
  if (!el || !el.isConnected) return true;
  const r = el.getBoundingClientRect();
  if (r.width < 1 || r.height < 1 || getComputedStyle(el).visibility === "hidden") return true;
  for (let e = el; e && e.nodeType === 1; e = e.parentElement) if (parseFloat(getComputedStyle(e).opacity) < 0.05) return true;
  return false;
}`

// WaitGone waits until an element is no longer shown and reports whether that happened.
func (s *State) WaitGone(id string, wait time.Duration) bool {
	f, err := s.FrameOf(id)
	if err != nil {
		return true
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(pollEvery) {
		v, err := f.run(goneJS, id)
		if err != nil || v.Bool() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// pollEvery is how often a click's effect is checked.
const pollEvery = 100 * time.Millisecond

// arrivalWait is how long a click may take to reach its frame before it counts as lost.
const arrivalWait = 400 * time.Millisecond

// Click moves the mouse to an element in any frame (also out-of-process iframes and shadow roots) and clicks
// where a person would. It then watches the element's frame and the top frame for up to wait and reports the
// first effects it sees. A click that provably never reached the frame (no pointer event, no effect), as
// happens with a freshly loaded out-of-process iframe, is measured and sent once more; a click that arrived
// is never repeated here.
func (s *State) Click(id string, wait time.Duration) (Effect, error) {
	f, err := s.FrameOf(id)
	if err != nil {
		return Effect{}, err
	}
	top := s.Frames[0]
	watched := []*Frame{top}
	if f != top {
		watched = append(watched, f)
	}
	newTargets, stop := func() []string { return nil }, func() {}
	if f.far == nil {
		newTargets, stop = watchTargets(top.page)
	}
	defer stop()
	for attempt := 0; ; attempt++ {
		e, arrived, err := s.clickOnce(id, watched, newTargets, wait, attempt == 0)
		if err != nil || arrived || e.Any() || attempt == 1 {
			return e, err
		}
	}
}

// clickOnce clicks once and polls for effects. With lossCheck it returns early, arrived false, when the click
// reached no frame within arrivalWait.
func (s *State) clickOnce(id string, watched []*Frame, newTargets func() []string, wait time.Duration, lossCheck bool) (
	e Effect, arrived bool, err error,
) {
	pt, err := s.point(id)
	if err != nil {
		return Effect{}, false, err
	}
	before := make([]probe, len(watched))
	for i, w := range watched {
		if before[i], err = w.probe(); err != nil {
			return Effect{}, false, fmt.Errorf("probe frame %d: %w", w.Index, err)
		}
	}
	if err := s.press(id, pt); err != nil {
		return Effect{}, false, err
	}
	start := time.Now()
	for {
		time.Sleep(pollEvery)
		e = Effect{NewTargets: newTargets()}
		for i, w := range watched {
			after, err := w.probe()
			if err != nil || after.Origin != before[i].Origin || after.Href != before[i].Href {
				e.Navigated = true // the old document is gone or was replaced
				arrived = true
				continue
			}
			if i == len(watched)-1 { // only the element's own frame proves that the click reached it
				arrived = arrived || after.Pointer > before[i].Pointer
			}
			e.DOM = e.DOM || after.DOM > before[i].DOM
			e.Input = e.Input || after.Input > before[i].Input
			e.Scrolled = e.Scrolled || after.Scroll > before[i].Scroll
			e.Request = e.Request || after.Res > before[i].Res
			for _, inv := range after.Invalid[len(before[i].Invalid):] {
				if !slices.Contains(e.Invalid, inv) {
					e.Invalid = append(e.Invalid, inv)
				}
			}
		}
		elapsed := time.Since(start)
		switch {
		case e.Any():
			return e, true, nil
		case lossCheck && !arrived && elapsed >= arrivalWait:
			return e, false, nil
		case elapsed >= wait:
			return e, arrived, nil
		}
	}
}

// press clicks once at a point of an element.
func (s *State) press(id string, pt point) error {
	f, err := s.FrameOf(id)
	if err != nil {
		return err
	}
	if f.far != nil {
		_, err := f.run(pressJS, id)
		return err
	}
	page := s.Frames[0].page
	if err := page.Mouse.MoveTo(proto.Point{X: pt.X, Y: pt.Y}); err != nil {
		return err
	}
	return page.Mouse.Click(proto.InputMouseButtonLeft, 1)
}

// Submit clicks a submit button. Without any effect it tries once more; if that changes nothing either it
// returns a NoEffectError with a screenshot, and the caller parks the application.
func (s *State) Submit(id string, wait time.Duration) (Effect, error) {
	if f, err := s.FrameOf(id); err == nil {
		_, _ = f.run(blurJS, nil)
	}
	for range 2 {
		e, err := s.Click(id, wait)
		if err != nil || e.Any() {
			return e, err
		}
	}
	return Effect{}, &NoEffectError{Screenshot: Shot(s.page)}
}

// watchTargets collects the target IDs of pages (tabs, popups) opened from now on until stop is called; their
// URL is often still empty at that moment.
func watchTargets(p *rod.Page) (list func() []string, stop func()) {
	b := p.Browser()
	_ = proto.TargetSetDiscoverTargets{Discover: true}.Call(b)
	ctx, cancel := context.WithCancel(p.GetContext())
	var mu sync.Mutex
	var urls []string
	wait := b.Context(ctx).EachEvent(func(e *proto.TargetTargetCreated) {
		if e.TargetInfo.Type == proto.TargetTargetInfoTypePage {
			mu.Lock()
			urls = append(urls, string(e.TargetInfo.TargetID))
			mu.Unlock()
		}
	})
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	return func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(urls)
		}, func() {
			cancel()
			<-done
		}
}
