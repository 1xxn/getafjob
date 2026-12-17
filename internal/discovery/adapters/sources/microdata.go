package sources

import (
	"bytes"
	"strings"

	xhtml "golang.org/x/net/html"
)

// HTML microdata (itemscope, itemtype, itemprop): many careers pages mark their jobs up this way instead of JSON-LD
// (#680). The items are read into the shape JSON-LD decodes to, so one reader serves both.

const (
	maxMDItems   = 200
	maxMDDepth   = 8
	maxMDValue   = 256 << 10 // bytes of one rendered description
	maxMDPerItem = 200       // properties of one item
)

// microdataItems returns the top-level items of page as JSON-LD style objects.
func microdataItems(page []byte) []any {
	if !bytes.Contains(page, []byte("itemscope")) {
		return nil
	}
	if len(page) > MaxBody {
		page = page[:MaxBody]
	}
	doc, err := xhtml.Parse(bytes.NewReader(page))
	if err != nil {
		return nil
	}
	var out []any
	var walk func(n *xhtml.Node)
	walk = func(n *xhtml.Node) {
		if len(out) >= maxMDItems {
			return
		}
		if n.Type == xhtml.ElementNode && hasAttr(n, "itemscope") && !hasAttr(n, "itemprop") {
			out = append(out, mdItem(n, 0))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

// mdItem reads the properties of the item n.
func mdItem(n *xhtml.Node, depth int) map[string]any {
	item := map[string]any{}
	if t := strings.Fields(nodeAttr(n, "itemtype")); len(t) > 0 {
		item["@type"] = t[0]
	}
	count := 0
	var props func(p *xhtml.Node)
	props = func(p *xhtml.Node) {
		for c := p.FirstChild; c != nil && count < maxMDPerItem; c = c.NextSibling {
			if c.Type != xhtml.ElementNode {
				continue
			}
			names := strings.Fields(nodeAttr(c, "itemprop"))
			scope := hasAttr(c, "itemscope")
			if len(names) > 0 {
				var v any
				switch {
				case scope && depth < maxMDDepth:
					v = mdItem(c, depth+1)
				case scope:
				default:
					v = mdValue(c, names)
				}
				for _, name := range names {
					if v != nil {
						count++
						addProp(item, name, v)
					}
				}
			}
			if !scope { // a nested item keeps its own properties
				props(c)
			}
		}
	}
	props(n)
	return item
}

// addProp sets name, collecting repeated properties in a list.
func addProp(item map[string]any, name string, v any) {
	switch old := item[name].(type) {
	case nil:
		item[name] = v
	case []any:
		item[name] = append(old, v)
	default:
		item[name] = []any{old, v}
	}
}

// mdValue is the value of a property element: its content attribute, an attribute for links, media and
// machine-readable values, the rendered HTML for a description, the text otherwise.
func mdValue(n *xhtml.Node, names []string) any {
	// Many sites put the machine-readable value in content on any element, not only on meta (Shopify, #768).
	if v := nodeAttr(n, "content"); v != "" {
		return v
	}
	switch n.Data {
	case "meta":
		return nodeAttr(n, "content")
	case "a", "area", "link":
		return nodeAttr(n, "href")
	case "img", "audio", "video", "source", "embed", "iframe", "track":
		return nodeAttr(n, "src")
	case "object":
		return nodeAttr(n, "data")
	case "data", "meter":
		return nodeAttr(n, "value")
	case "time":
		if v := nodeAttr(n, "datetime"); v != "" {
			return v
		}
	}
	for _, name := range names {
		if name == "description" {
			var b bytes.Buffer
			for c := n.FirstChild; c != nil && b.Len() < maxMDValue; c = c.NextSibling {
				_ = xhtml.Render(&b, c)
			}
			return b.String()
		}
	}
	var b strings.Builder
	var text func(c *xhtml.Node)
	text = func(c *xhtml.Node) {
		if c.Type == xhtml.ElementNode && (c.Data == "script" || c.Data == "style") {
			return
		}
		if c.Type == xhtml.TextNode && b.Len() < maxMDValue {
			b.WriteString(c.Data)
			b.WriteByte(' ')
		}
		for k := c.FirstChild; k != nil; k = k.NextSibling {
			text(k)
		}
	}
	text(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

func hasAttr(n *xhtml.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func nodeAttr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}
