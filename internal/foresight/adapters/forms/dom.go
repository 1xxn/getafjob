package forms

import (
	"bytes"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/1xxn/getafjob/internal/foresight"
)

// maxPage bounds a page that is parsed; application forms are far smaller.
const maxPage = 8 << 20

// node is an element of a page.
type node struct{ *html.Node }

func (n node) lookup(key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func (n node) attr(key string) string { v, _ := n.lookup(key); return v }
func (n node) has(key string) bool    { _, ok := n.lookup(key); return ok }

// all returns the elements below n that ok accepts, in the order of the page.
func (n node) all(ok func(node) bool) []node {
	var out []node
	if n.Node != nil {
		for c := range n.Descendants() {
			if x := (node{c}); c.Type == html.ElementNode && ok(x) {
				out = append(out, x)
			}
		}
	}
	return out
}

// first returns the first of all; an empty node without one.
func (n node) first(ok func(node) bool) node {
	if n.Node != nil {
		for c := range n.Descendants() {
			if x := (node{c}); c.Type == html.ElementNode && ok(x) {
				return x
			}
		}
	}
	return node{}
}

// up returns the closest element around n that ok accepts; an empty node without one.
func (n node) up(ok func(node) bool) node {
	if n.Node != nil {
		for p := n.Parent; p != nil; p = p.Parent {
			if x := (node{p}); p.Type == html.ElementNode && ok(x) {
				return x
			}
		}
	}
	return node{}
}

// attrOf is attr for an element that may be missing.
func (n node) attrOf(key string) string {
	if n.Node == nil {
		return ""
	}
	return n.attr(key)
}

var hiddenRx = regexp.MustCompile(`(^|\s)(hidden|hide|d-none|ng-hide)(\s|$)`)

// hidden reports a field that the page does not show at first.
func (n node) hidden() bool {
	return n.up(func(p node) bool {
		return p.has("hidden") || hiddenRx.MatchString(p.attr("class")) || strings.Contains(strings.ReplaceAll(p.attr("style"), " ", ""), "display:none")
	}).Node != nil
}

func tag(name string) func(node) bool { return func(n node) bool { return n.Data == name } }
func byID(id string) func(node) bool  { return func(n node) bool { return n.attr("id") == id } }
func class(part string) func(node) bool {
	return func(n node) bool { return strings.Contains(n.attr("class"), part) }
}

// unread are elements whose text is not read as text.
var unread = map[string]bool{"script": true, "style": true, "svg": true, "template": true, "sup": true, "select": true, "noscript": true}

// text is the text of n as one line; an empty node has none.
func (n node) text() string {
	if n.Node == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				b.WriteString(c.Data)
			case c.Type == html.ElementNode && !unread[c.Data]:
				b.WriteByte(' ')
				walk(c)
				b.WriteByte(' ')
			}
		}
	}
	walk(n.Node)
	return strings.Join(strings.Fields(b.String()), " ")
}

// sheet is the form of a page.
type sheet struct {
	form   node
	labels map[string]node   // by the ID of their field
	names  []string          // of the fields, in the order of the page
	fields map[string][]node // the elements of a field by its name
}

// sheetOf reads the form of a page that ok accepts.
func sheetOf(page []byte, ok func(node) bool) (sheet, error) {
	if len(page) > maxPage {
		return sheet{}, errFormat
	}
	root, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return sheet{}, err
	}
	s := sheet{form: node{root}.first(func(n node) bool { return n.Data == "form" && ok(n) }), labels: map[string]node{}, fields: map[string][]node{}}
	if s.form.Node == nil {
		return sheet{}, errFormat
	}
	for _, l := range s.form.all(tag("label")) {
		if id := l.attr("for"); id != "" && s.labels[id].Node == nil {
			s.labels[id] = l
		}
	}
	for _, n := range s.form.all(func(n node) bool { return n.Data == "input" || n.Data == "textarea" || n.Data == "select" }) {
		name := n.attr("name")
		switch strings.ToLower(n.attr("type")) {
		case "hidden", "submit", "button", "reset", "image":
			continue
		}
		if name == "" {
			continue
		}
		if s.fields[name] == nil {
			s.names = append(s.names, name)
		}
		s.fields[name] = append(s.fields[name], n)
	}
	return s, nil
}

// labelOf is the label of a field: its own, the one around it or one it names.
func (s sheet) labelOf(n node) node {
	if l := s.labels[n.attr("id")]; n.attr("id") != "" && l.Node != nil {
		return l
	}
	if l := n.up(tag("label")); l.Node != nil {
		return l
	}
	for id := range strings.FieldsSeq(n.attr("aria-labelledby")) {
		if l := s.form.first(byID(id)); l.Node != nil {
			return l
		}
	}
	return node{}
}

// legendOf is the heading of the group a field stands in.
func legendOf(n node) node { return n.up(tag("fieldset")).first(tag("legend")) }

// describe fills in what the element itself says of a field.
func describe(ns []node) foresight.Field {
	n := ns[0]
	f := foresight.Field{Kind: "text", Name: n.attr("name"), HTMLID: n.attr("id"), Multiple: n.has("multiple"), Required: slices.ContainsFunc(ns, func(x node) bool {
		return x.has("required") || x.attr("aria-required") == "true"
	})}
	if v, err := strconv.Atoi(n.attr("maxlength")); err == nil && v > 0 && v < 100_000 {
		f.MaxLength = v
	}
	switch t := strings.ToLower(n.attr("type")); {
	case n.Data == "textarea":
		f.Kind, f.HTMLID = "textarea", ""
	case n.Data == "select":
		f.Kind = "select"
		for _, o := range n.all(tag("option")) {
			if t := o.text(); o.attr("value") != "" && !o.has("disabled") && t != "" {
				f.Options = append(f.Options, t)
			}
		}
	case t == "file", t == "date", t == "radio", t == "checkbox":
		f.Kind = t
	case t == "number", t == "email", t == "tel", t == "url":
		f.InputType = t
	}
	return f
}

var starRx = regexp.MustCompile(`\s*[*✱]\s*$`)

// starred takes the mark of a required field from its label.
func starred(label string) (string, bool) {
	t := starRx.ReplaceAllString(label, "")
	return t, t != label
}
