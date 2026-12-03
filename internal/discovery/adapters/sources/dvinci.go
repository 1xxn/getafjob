package sources

import (
	"context"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// DVinci reads the job publications of a d.vinci career site (#678): one JSON list with texts, places and pay.
type DVinci struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *DVinci) Name() string { return "dvinci:" + s.slug }

type dvinciPublication struct {
	ID       int64  `json:"id"`
	Position string `json:"position"`
	URL      string `json:"jobPublicationURL"`
	Start    string `json:"startDate"`
	// The texts are HTML.
	Introduction string `json:"introduction"`
	Tasks        string `json:"tasks"`
	Profile      string `json:"profile"`
	WeOffer      string `json:"weOffer"`
	ClosingText  string `json:"closingText"`
	Rendered     map[string]struct {
		Body string `json:"body"`
	} `json:"renderedContent"`
	Opening struct {
		ID        int64  `json:"id"`
		Location  string `json:"location"`
		Locations []struct {
			Name    string `json:"name"`
			Country struct {
				ISO string `json:"isoA2"`
			} `json:"country"`
			Address *struct {
				City string `json:"city"`
			} `json:"address"`
		} `json:"locations"`
		Company *struct {
			Name string `json:"name"`
		} `json:"company"`
		Salary any `json:"salary"`
	} `json:"jobOpening"`
}

// Fetch implements discovery.Source.
func (s *DVinci) Fetch(ctx context.Context) (discovery.Batch, error) {
	base := "https://" + s.slug + ".dvinci-hr.com/"
	var pubs []dvinciPublication
	if err := s.c.GetJSON(ctx, s.Name(), base+"jobPublication/list.json", nil, nil, &pubs); err != nil {
		return discovery.Batch{}, err
	}
	out := make([]discovery.Posting, 0, len(pubs))
	seen := map[int64]bool{}
	for _, j := range pubs {
		// An opening can be published in several languages; the first publication stands for it.
		if j.ID <= 0 || seen[j.Opening.ID] || !strings.HasPrefix(j.URL, base) {
			continue
		}
		if j.Opening.ID > 0 {
			seen[j.Opening.ID] = true
		}
		var company string
		if j.Opening.Company != nil {
			company = j.Opening.Company.Name
		}
		var places []string
		for _, l := range j.Opening.Locations {
			city := l.Name
			if l.Address != nil {
				city = or(l.Address.City, city)
			}
			places = append(places, join(", ", city, l.Country.ISO))
		}
		p := discovery.Posting{Source: s.Name(), ExternalID: strconv.FormatInt(j.ID, 10),
			Company: boardCompany(s.company, strings.TrimSpace(company), s.slug, pretty(s.slug)),
			Title:   strings.TrimSpace(j.Position), Location: or(join("; ", places...), strings.TrimSpace(j.Opening.Location)),
			URL: j.URL, Description: j.description(), Posted: day(j.Start)}
		if pay, ok := BaseSalary(j.Opening.Salary); ok {
			pay.apply(&p)
		}
		out = append(out, p)
	}
	return discovery.Batch{Postings: out, Complete: true}, nil
}

// description joins the text blocks of a publication: the rendered ones, which also hold texts taken from the
// company, else the plain fields.
func (j dvinciPublication) description() string {
	var parts []string
	for _, k := range []string{"introduction", "tasks", "profile", "weOffer", "additionalInformation"} {
		parts = append(parts, j.Rendered[k].Body)
	}
	if strings.TrimSpace(strings.Join(parts, "")) == "" {
		parts = []string{j.Introduction, j.Tasks, j.Profile, j.WeOffer, j.ClosingText}
	}
	var text []string
	for _, h := range parts {
		if t := htmltext.Text(h); t != "" {
			text = append(text, t)
		}
	}
	return strings.Join(text, "\n\n")
}
