package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

// Page is the page the engine works on: one of a browser this process started, or one in the user's own browser, where the
// extension carries out the steps (Far). The rod page is nil for the second kind.
type Page struct {
	*rod.Page
	far Far
	ctx context.Context
}

// Of wraps a page of a browser of this process.
func Of(p *rod.Page) *Page {
	if p == nil {
		return nil
	}
	return &Page{Page: p}
}

// FarPage wraps a page in the user's browser.
func FarPage(ctx context.Context, far Far) *Page { return &Page{far: far, ctx: ctx} }

// Far carries out steps in a browser of somebody else and returns their result as JSON.
type Far interface {
	Do(ctx context.Context, s FarStep) (json.RawMessage, error)
	// Upload puts files of the run into a file field and returns the names the field shows.
	Upload(ctx context.Context, frame int, id string, paths []string) ([]string, error)
}

// Steps of a far page. There is no step that brings code along: a function has to be one of PageFunctions, which the
// extension ships with.
const (
	FarOpen   = "open"   // loads URL
	FarReload = "reload" // loads the page again
	FarWhere  = "where"  // returns the address
	FarRead   = "read"   // returns all frames as extract.js reads them
	FarRun    = "run"    // calls Fn with Arg in Frame
	FarUpload = "upload" // puts Files into the field Arg
	FarHold   = "hold"   // the page waits for a person: Arg says for what
	FarGo     = "go"     // it goes on without one
	FarClose  = "close"  // the run is over
)

// FarStep is one step.
type FarStep struct {
	Do    string   `json:"do"`
	URL   string   `json:"url,omitempty"`
	Frame int      `json:"frame,omitempty"` // as FarRead named it; 0 is the page itself
	Fn    string   `json:"fn,omitempty"`
	Arg   any      `json:"arg,omitempty"`
	Files []string `json:"files,omitempty"`
}

// ErrFarGone reports a browser that does not answer any more: closed, disconnected or without its page.
var ErrFarGone = errors.New("the browser of the user is gone")

// Far reports whether the page is in the user's own browser.
func (p *Page) Far() bool { return p != nil && p.far != nil }

func (p *Page) do(s FarStep, out any) error {
	raw, err := p.far.Do(p.ctx, s)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Tell carries out a step without a result; only for a far page.
func (p *Page) Tell(s FarStep) error { return p.do(s, nil) }

// Context returns the page bound to ctx.
func (p *Page) Context(ctx context.Context) *Page {
	if p.far != nil {
		return &Page{far: p.far, ctx: ctx}
	}
	return &Page{Page: p.Page.Context(ctx)}
}

// Load opens an address and waits up to limit for the page.
func (p *Page) Load(url string, limit time.Duration) error {
	if p.far != nil {
		return p.do(FarStep{Do: FarOpen, URL: url}, nil)
	}
	t := p.Timeout(limit)
	defer t.CancelTimeout()
	if err := t.Navigate(url); err != nil {
		return err
	}
	_ = t.Timeout(limit / 3).WaitLoad()
	return nil
}

// Navigate opens an address.
func (p *Page) Navigate(url string) error {
	if p.far != nil {
		return p.do(FarStep{Do: FarOpen, URL: url}, nil)
	}
	return p.Page.Navigate(url)
}

// Reload loads the page again.
func (p *Page) Reload() error {
	if p.far != nil {
		return p.do(FarStep{Do: FarReload}, nil)
	}
	return p.Page.Reload()
}

// Settle waits up to limit until the page is loaded. A far page is read as it is; the engine looks again anyway.
func (p *Page) Settle(limit time.Duration) {
	if p.far == nil {
		_ = p.Page.Timeout(limit).WaitLoad()
	}
}

// Limit returns the page with a time limit for its calls, and what ends it.
func (p *Page) Limit(d time.Duration) (*Page, func()) {
	if p.far != nil {
		ctx, cancel := context.WithTimeout(p.ctx, max(d, 30*time.Second)) // its answers take the way over the network
		return &Page{far: p.far, ctx: ctx}, cancel
	}
	t := p.Timeout(d)
	return Of(t), func() { t.CancelTimeout() }
}

// Info names the page.
func (p *Page) Info() (*proto.TargetTargetInfo, error) {
	if p.far == nil {
		return p.Page.Info()
	}
	var url string
	err := p.do(FarStep{Do: FarWhere}, &url)
	return &proto.TargetTargetInfo{URL: url}, err
}

// scrollJS scrolls to the end so that lazy iframes load.
const scrollJS = `() => { window.scrollTo(0, document.documentElement.scrollHeight); return true; }`

// Scroll goes to the end of the page.
func (p *Page) Scroll() error {
	if p.far != nil {
		return p.do(FarStep{Do: FarRun, Fn: "scroll"}, nil)
	}
	_, err := p.Eval(scrollJS)
	return err
}

// Adopt takes over a tab a click opened. A far page never gets there: the extension closes such tabs and the engine opens
// the address of the link itself.
func (p *Page) Adopt(target string, grace time.Duration) (*Page, *Dialogs, error) {
	if p.far != nil {
		return nil, nil, ErrPopupClosed
	}
	tab, d, err := Adopt(p.Browser(), target, grace)
	return Of(tab), d, err
}

// typeJS writes into a field without a keyboard, for pages whose browser belongs to somebody else.
var typeJS = `(arg) => {
  const el = (` + findJS + `)(arg.id);
  if (!el) return false;
  (` + focusJS + `)(arg.id);
  (` + wakeJS + `)(el);
  if (el.isContentEditable) {
    if (!document.execCommand("insertText", false, arg.value)) {
      el.textContent = arg.value;
      el.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText", data: arg.value }));
    }
    return true;
  }
  return (` + setJS + `)(arg);
}`

// wakeJS tells a widget that it has the focus. A tab in the background gives the focus without the event, and lists that
// open on it would stay shut.
const wakeJS = `(el) => {
  if (document.hasFocus()) return;
  el.dispatchEvent(new FocusEvent("focus"));
  el.dispatchEvent(new FocusEvent("focusin", { bubbles: true, composed: true }));
}`

// pressJS clicks what lies at the middle of an element, as pointJS found it. Where something else lies over it nothing
// happens, as with a mouse, and it returns false.
var pressJS = `(id) => {
  const el = (` + findJS + `)(id), at = (` + pointJS + `)(id);
  if (!el || !at) return false;
  let hit = document.elementFromPoint(at.x, at.y);
  while (hit && hit.shadowRoot && hit.shadowRoot.elementFromPoint(at.x, at.y) && hit.shadowRoot.elementFromPoint(at.x, at.y) !== hit) hit = hit.shadowRoot.elementFromPoint(at.x, at.y);
  if (!hit) hit = el;
  const opt = { bubbles: true, cancelable: true, composed: true, view: window, clientX: at.x, clientY: at.y, button: 0 };
  hit.dispatchEvent(new PointerEvent("pointerdown", { ...opt, buttons: 1, isPrimary: true, pointerType: "mouse" }));
  const go = hit.dispatchEvent(new MouseEvent("mousedown", { ...opt, buttons: 1 }));
  const taker = hit.closest("input, textarea, select, button, a[href], [tabindex], [contenteditable]");
  if (go && taker && document.activeElement !== taker) { taker.focus({ preventScroll: true }); (` + wakeJS + `)(taker); }
  else if (!go && document.activeElement && document.activeElement !== document.body) (` + wakeJS + `)(document.activeElement);
  hit.dispatchEvent(new PointerEvent("pointerup", { ...opt, isPrimary: true, pointerType: "mouse" }));
  hit.dispatchEvent(new MouseEvent("mouseup", opt));
  if (typeof hit.click === "function") hit.click();
  else hit.dispatchEvent(new MouseEvent("click", opt));
  return true;
}`

// giveJS puts files into a file field; their content comes as base64.
var giveJS = `(arg) => {
  const el = (` + findJS + `)(arg.id);
  if (!el || el.tagName !== "INPUT" || el.type !== "file") return null;
  if (arg.files.length > 1 && !el.multiple) return null;
  const all = new DataTransfer();
  for (const f of arg.files) {
    all.items.add(new File([Uint8Array.from(atob(f.data), (c) => c.charCodeAt(0))], f.name, { type: f.type }));
  }
  el.files = all.files;
  const names = Array.from(el.files, (f) => f.name);
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return names;
}`

const blurJS = `() => {
  const el = document.activeElement;
  if (!el || !el.blur || el === document.body) return;
  el.blur();
  if (!document.hasFocus()) {
    el.dispatchEvent(new FocusEvent("blur"));
    el.dispatchEvent(new FocusEvent("focusout", { bubbles: true, composed: true }));
  }
}`

var activateJS = `(id) => { const el = (` + findJS + `)(id); if (el) el.click(); return !!el; }`

// PageFunctions are the functions the engine calls in a page, by the name a far page knows them under. The extension ships
// them in content/page.js, written by go generate.
func PageFunctions() map[string]string {
	return map[string]string{"extract": extractJS, "probe": probeJS, "point": pointJS, "checked": checkedJS, "gone": goneJS,
		"focus": focusJS, "set": setJS, "leave": leaveJS, "options": optionsJS, "scroll": scrollJS, "type": typeJS, "press": pressJS,
		"give": giveJS, "blur": blurJS, "activate": activateJS}
}

//go:generate go run ./pagescript

// PageScript is content/page.js of the extension.
func PageScript() string {
	fns := PageFunctions()
	names := make([]string, 0, len(fns))
	for n := range fns {
		names = append(names, n)
	}
	slices.Sort(names)
	out := "// Written by go generate ./internal/runner/browser: the functions the server may call in the page of a form, and no others.\nglobalThis.gajPage = {\n"
	for _, n := range names {
		out += n + ": " + fns[n] + ",\n"
	}
	return out + "};\n"
}

// farRun calls a page function in a frame of a far page.
func (f *Frame) farRun(fn string, arg any) (gson.JSON, error) {
	for name, js := range PageFunctions() {
		if js != fn {
			continue
		}
		raw, err := f.far.far.Do(f.far.ctx, FarStep{Do: FarRun, Frame: f.farID, Fn: name, Arg: arg})
		if err != nil {
			return gson.JSON{}, err
		}
		return gson.New([]byte(raw)), nil
	}
	return gson.JSON{}, errors.New("no function of the page")
}

// extractFar reads all frames of a far page the extension may see. It names no parents: every frame counts as part of the
// page itself.
func extractFar(p *Page) (*State, error) {
	var frames []struct {
		Frame int             `json:"frame"`
		Data  json.RawMessage `json:"data"`
	}
	if err := p.do(FarStep{Do: FarRead}, &frames); err != nil {
		return nil, fmt.Errorf("extract top frame: %w", err)
	}
	s := &State{page: p}
	for i, x := range frames[:min(len(frames), maxFrames)] {
		f := &Frame{Index: i, far: p, farID: x.Frame}
		if err := json.Unmarshal(x.Data, f); err != nil {
			return nil, fmt.Errorf("decode frame %d: %w", i, err)
		}
		if i > 0 {
			f.parent = s.Frames[0]
		}
		s.Frames = append(s.Frames, f)
	}
	if len(s.Frames) == 0 {
		return nil, errors.New("extract top frame: nothing to read")
	}
	return s, nil
}

func (s *State) farUpload(f *Frame, id string, paths, names []string) error {
	got, err := f.far.far.Upload(f.far.ctx, f.farID, id, paths)
	if err != nil {
		return err
	}
	if !slices.Equal(got, names) {
		return fmt.Errorf("%w: has %q, want %q", ErrUploadMissed, got, names)
	}
	return nil
}
