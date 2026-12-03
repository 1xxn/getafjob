package sources

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// maxOnlyfyPages bounds the list pages of one career page (100 jobs each).
const maxOnlyfyPages = 20

// onlyfyJob is the link of a job in an onlyfy list ("/job/wp2c4pyxo01wqxtv2y3acnnuuvj9iuk").
var onlyfyJob = regexp.MustCompile(`^/job/([a-z0-9]{16,64})$`)

// Onlyfy reads the job list of an onlyfy (formerly Prescreen) career page (#678): rows with title and place, page
// by page. The job page loads its text into a frame; Details reads that frame's page.
type Onlyfy struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Onlyfy) Name() string { return "onlyfy:" + s.slug }

// Fetch implements discovery.Source.
func (s *Onlyfy) Fetch(ctx context.Context) (discovery.Batch, error) {
	base := "https://" + s.slug + ".onlyfy.jobs"
	company := or(s.company, pretty(s.slug))
	var out []discovery.Posting
	seen := map[string]bool{}
	for page := 1; page <= maxOnlyfyPages; page++ {
		b, err := s.c.GetBytes(ctx, s.Name(), base+"/candidate/job/ajax_list?display_length=100&page="+strconv.Itoa(page)+
			"&sort=date&sort_dir=DESC", nil, "text/html")
		if err != nil {
			return discovery.Batch{}, err
		}
		added := 0
		for _, r := range onlyfyRows(b) {
			if seen[r.id] || r.title == "" || len(r.title) > 300 {
				continue
			}
			seen[r.id] = true
			added++
			out = append(out, discovery.Posting{Source: s.Name(), ExternalID: r.id, Company: company, Title: r.title,
				Location: r.place, URL: base + "/job/" + r.id})
		}
		if added == 0 {
			return discovery.Batch{Postings: out, Complete: true}, nil
		}
	}
	return discovery.Batch{Postings: out}, nil
}

// Details implements discovery.Detailer: the text of the job ad as the frame of the job page shows it.
func (s *Onlyfy) Details(ctx context.Context, p *discovery.Posting) error {
	u := "https://" + s.slug + ".onlyfy.jobs/job/show/" + p.ExternalID + "/full?lang=de&mode=candidate"
	b, err := s.c.GetBytes(ctx, s.Name(), u, nil, "text/html")
	if err != nil {
		return err
	}
	if i := bytes.Index(bytes.ToLower(b), []byte("<body")); i >= 0 {
		b = b[i:]
	}
	if p.Description = htmltext.Text(string(b)); p.Description == "" {
		return &discovery.SourceError{Source: s.Name(), Code: "no_description"}
	}
	return nil
}

// onlyfyRow is one job of a list page.
type onlyfyRow struct{ id, title, place string }

// onlyfyRows reads the rows of a list page: the job link with its title, then a cell whose map marker icon
// precedes the place.
func onlyfyRows(b []byte) []onlyfyRow {
	var out []onlyfyRow
	z := xhtml.NewTokenizer(bytes.NewReader(b))
	var title strings.Builder
	inLink, wantPlace := false, false
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return out
		case xhtml.StartTagToken:
			name, attrs := z.TagName()
			if !attrs {
				continue
			}
			switch string(name) {
			case "a":
				if m := onlyfyJob.FindStringSubmatch(tagAttr(z, "href")); m != nil {
					out = append(out, onlyfyRow{id: m[1]})
					inLink, wantPlace = true, false
					title.Reset()
				}
			case "i":
				wantPlace = len(out) > 0 && strings.Contains(tagAttr(z, "class"), "icon-map-marker")
			}
		case xhtml.TextToken:
			switch t := strings.Join(strings.Fields(string(z.Text())), " "); {
			case inLink:
				title.WriteString(" " + t)
			case wantPlace && t != "":
				out[len(out)-1].place, wantPlace = t, false
			}
		case xhtml.EndTagToken:
			if name, _ := z.TagName(); string(name) == "a" && inLink {
				out[len(out)-1].title = strings.Join(strings.Fields(title.String()), " ")
				inLink = false
			}
		case xhtml.SelfClosingTagToken, xhtml.CommentToken, xhtml.DoctypeToken:
		}
	}
}
