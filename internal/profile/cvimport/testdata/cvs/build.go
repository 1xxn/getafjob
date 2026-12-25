//go:build ignore

// Command build makes the CVs of this folder from their sources: *.html is printed to PDF with Chrome, *.tex goes
// through pdflatex and *.word is turned into a DOCX. Every person, company and school in them is invented.
//
//	go run build.go [name ...]
package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func main() {
	files, err := filepath.Glob("*.*")
	check(err)
	for _, f := range files {
		base := strings.TrimSuffix(f, filepath.Ext(f))
		if len(os.Args) > 1 && !slices.Contains(os.Args[1:], base) {
			continue
		}
		switch filepath.Ext(f) {
		case ".html":
			chrome(f, base+".pdf")
		case ".tex":
			latex(f, base)
		case ".word":
			check(os.WriteFile(base+".docx", word(f), 0o600))
		default:
			continue
		}
		fmt.Println(base)
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func chrome(src, out string) {
	exe := os.Getenv("CHROME")
	if exe == "" {
		exe = "C:/Program Files/Google/Chrome/Application/chrome.exe"
	}
	abs, err := filepath.Abs(src)
	check(err)
	dir, err := os.MkdirTemp("", "cvs")
	check(err)
	defer func() { _ = os.RemoveAll(dir) }()
	target, err := filepath.Abs(out)
	check(err)
	b, err := exec.Command(exe, "--headless", "--disable-gpu", "--no-pdf-header-footer", "--user-data-dir="+dir,
		"--print-to-pdf="+target, "file:///"+filepath.ToSlash(abs)).CombinedOutput()
	if err != nil {
		panic(string(b))
	}
}

func latex(src, base string) {
	dir, err := os.MkdirTemp("", "cvs")
	check(err)
	defer func() { _ = os.RemoveAll(dir) }()
	args := []string{"-interaction=nonstopmode", "-output-directory=" + dir, src}
	if os.PathSeparator == '\\' { // MiKTeX would fetch missing packages
		args = append([]string{"-disable-installer"}, args...)
	}
	out, err := exec.Command("pdflatex", args...).CombinedOutput()
	b, readErr := os.ReadFile(filepath.Join(dir, base+".pdf"))
	if readErr != nil {
		panic(fmt.Sprint(err, string(out)))
	}
	check(os.WriteFile(base+".pdf", b, 0o600))
}

// A .word file has one paragraph per line:
//
//	@header, @footer, @box, @end   the following lines go to the page header, the footer or a text box
//	# Text                         style Heading 1; ## Heading 2; ! Title
//	- Text                         list item (numbering, no character in the text)
//	|a|b|                          table row; a cell holds paragraphs separated by \\
//	**bold**, \t, \n               bold run, tab, line break
//	[text](url)                    hyperlink
func word(src string) []byte {
	raw, err := os.ReadFile(src)
	check(err)
	var body, header, footer, box strings.Builder
	cur, inTable := &body, false
	d := &docx{}
	for _, l := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if row := strings.HasPrefix(l, "|"); row != inTable {
			cur.WriteString(map[bool]string{true: "<w:tbl><w:tblPr/>", false: "</w:tbl>"}[row])
			inTable = row
		}
		switch {
		case l == "@header":
			cur = &header
		case l == "@footer":
			cur = &footer
		case l == "@box":
			cur = &box
		case l == "@end":
			if cur == &box {
				body.WriteString(`<w:p><w:r><mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><wps:txbx><w:txbxContent>` + box.String() +
					`</w:txbxContent></wps:txbx></w:drawing></mc:Choice><mc:Fallback><w:pict><w:txbxContent>` + box.String() +
					`</w:txbxContent></w:pict></mc:Fallback></mc:AlternateContent></w:r></w:p>`)
				box.Reset()
			}
			cur = &body
		case strings.HasPrefix(l, "|"):
			cur.WriteString("<w:tr>")
			for _, c := range strings.Split(strings.Trim(l, "|"), "|") {
				cur.WriteString("<w:tc><w:tcPr/>")
				for _, p := range strings.Split(c, `\\`) {
					cur.WriteString(d.par(p))
				}
				cur.WriteString("</w:tc>")
			}
			cur.WriteString("</w:tr>")
		default:
			cur.WriteString(d.par(l))
		}
	}
	if inTable {
		cur.WriteString("</w:tbl>")
	}
	const ns = ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"`
	const xml = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`
	const rel = `http://schemas.openxmlformats.org/officeDocument/2006/relationships/`
	ref := ""
	var rels strings.Builder
	for i, u := range d.links {
		fmt.Fprintf(&rels, `<Relationship Id="rLink%d" Type="%shyperlink" Target="%s" TargetMode="External"/>`, i, rel, esc(u))
	}
	parts := []struct{ name, data string }{}
	for name, sb := range map[string]*strings.Builder{"header": &header, "footer": &footer} {
		if sb.Len() == 0 {
			continue
		}
		tag := map[string]string{"header": "hdr", "footer": "ftr"}[name]
		ref += fmt.Sprintf(`<w:%sReference w:type="default" r:id="r%s"/>`, name, name)
		fmt.Fprintf(&rels, `<Relationship Id="r%s" Type="%s%s" Target="%s1.xml"/>`, name, rel, name, name)
		parts = append(parts, struct{ name, data string }{"word/" + name + "1.xml", xml + "<w:" + tag + ns + ">" + sb.String() + "</w:" + tag + ">"})
	}
	parts = append(parts,
		struct{ name, data string }{"[Content_Types].xml", xml + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		struct{ name, data string }{"_rels/.rels", xml + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="` + rel + `officeDocument" Target="word/document.xml"/></Relationships>`},
		struct{ name, data string }{"word/_rels/document.xml.rels", xml + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`},
		struct{ name, data string }{"word/document.xml", xml + "<w:document" + ns + "><w:body>" + body.String() + "<w:sectPr>" + ref + "</w:sectPr></w:body></w:document>"},
	)
	slices.SortFunc(parts, func(a, b struct{ name, data string }) int { return strings.Compare(a.name, b.name) })
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range parts {
		w, err := zw.Create(p.name)
		check(err)
		_, err = w.Write([]byte(p.data))
		check(err)
	}
	check(zw.Close())
	return buf.Bytes()
}

type docx struct{ links []string }

var inlineRx = regexp.MustCompile(`\*\*(.+?)\*\*|\[([^\]]+)\]\(([^)]+)\)`)

func (d *docx) par(l string) string {
	props := ""
	for prefix, p := range map[string]string{
		"# ": `<w:pStyle w:val="Heading1"/>`, "## ": `<w:pStyle w:val="Heading2"/>`, "! ": `<w:pStyle w:val="Title"/>`,
		"- ": `<w:pStyle w:val="ListParagraph"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr>`,
	} {
		if strings.HasPrefix(l, prefix) {
			props, l = "<w:pPr>"+p+"</w:pPr>", strings.TrimPrefix(l, prefix)
			break
		}
	}
	var b strings.Builder
	at := 0
	for _, m := range inlineRx.FindAllStringSubmatchIndex(l, -1) {
		b.WriteString(run(l[at:m[0]], ""))
		if m[2] >= 0 {
			b.WriteString(run(l[m[2]:m[3]], "<w:rPr><w:b/></w:rPr>"))
		} else {
			fmt.Fprintf(&b, `<w:hyperlink r:id="rLink%d">%s</w:hyperlink>`, len(d.links), run(l[m[4]:m[5]], ""))
			d.links = append(d.links, l[m[6]:m[7]])
		}
		at = m[1]
	}
	return "<w:p>" + props + b.String() + run(l[at:], "") + "</w:p>"
}

func run(s, props string) string {
	if s == "" {
		return ""
	}
	s = esc(s)
	s = strings.ReplaceAll(s, `\t`, `</w:t><w:tab/><w:t xml:space="preserve">`)
	s = strings.ReplaceAll(s, `\n`, `</w:t><w:br/><w:t xml:space="preserve">`)
	return "<w:r>" + props + `<w:t xml:space="preserve">` + s + "</w:t></w:r>"
}

func esc(s string) string {
	s = strings.NewReplacer("&ndash;", "\u2013", "&mdash;", "\u2014", "&bull;", "\u2022").Replace(s)
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
