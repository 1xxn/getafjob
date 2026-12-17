package sources

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// Oracle reads a careers site on Oracle Recruiting Cloud (Oracle Fusion HCM), the system of Oracle and other large
// employers, through its public candidate API, country by country (#768). The list carries no description; Details
// loads it.
type Oracle struct {
	c                *Client
	slug, host, site string
	company          string
	locations        []string
	max, pageSize    int
}

// oracleMax caps one country's list unless the board config sets "max".
const oracleMax = 500

// oraclePage is the size of one list page.
const oraclePage = 25

// Name implements discovery.Source.
func (s *Oracle) Name() string { return "oracle:" + s.slug }

func (s *Oracle) api(resource string) string {
	return "https://" + s.host + "/hcmRestApi/resources/latest/" + resource
}

type oracleJob struct {
	ID                 string `json:"Id"`
	Title              string `json:"Title"`
	PrimaryLocation    string `json:"PrimaryLocation"`
	PostedDate         string `json:"PostedDate"`
	WorkplaceType      string `json:"WorkplaceType"`
	SecondaryLocations []struct {
		Name string `json:"Name"`
	} `json:"secondaryLocations"`
}

// Fetch implements discovery.Source.
func (s *Oracle) Fetch(ctx context.Context) (discovery.Batch, error) {
	limit := s.max
	if limit <= 0 {
		limit = oracleMax
	}
	size := s.pageSize
	if size <= 0 {
		size = oraclePage
	}
	seen := map[string]bool{}
	var out []discovery.Posting
	complete := true
	for _, loc := range s.locations {
		for offset := 0; ; {
			var data struct {
				Items []struct {
					Total int         `json:"TotalJobsCount"`
					Jobs  []oracleJob `json:"requisitionList"`
				} `json:"items"`
			}
			q := url.Values{"onlyData": {"true"}, "expand": {"requisitionList.secondaryLocations"},
				"finder": {"findReqs;siteNumber=" + s.site + ",limit=" + strconv.Itoa(size) + ",offset=" + strconv.Itoa(offset) +
					",location=" + loc}}
			if err := s.c.GetJSON(ctx, s.Name(), s.api("recruitingCEJobRequisitions"), q, english, &data); err != nil {
				return partial(out, err)
			}
			if len(data.Items) == 0 {
				break
			}
			page := data.Items[0]
			for _, j := range page.Jobs {
				if j.ID == "" || seen[j.ID] {
					continue
				}
				seen[j.ID] = true
				locs := []string{j.PrimaryLocation}
				for _, l := range j.SecondaryLocations {
					locs = append(locs, l.Name)
				}
				out = append(out, discovery.Posting{
					Source: s.Name(), ExternalID: j.ID, Company: s.company, Title: strings.TrimSpace(j.Title),
					Location: join("; ", locs...), URL: s.jobURL(j.ID), Posted: day(j.PostedDate),
					Workplace: workplace(j.WorkplaceType),
				})
			}
			offset += len(page.Jobs)
			if len(page.Jobs) == 0 || offset >= page.Total {
				break
			}
			if offset >= limit {
				complete = false
				break
			}
		}
	}
	return discovery.Batch{Postings: out, Complete: complete}, nil
}

// jobURL is the job's page on the candidate experience site.
func (s *Oracle) jobURL(id string) string {
	return "https://" + s.host + "/hcmUI/CandidateExperience/en/sites/" + url.PathEscape(s.site) + "/job/" + url.PathEscape(id)
}

// Details implements discovery.Detailer.
func (s *Oracle) Details(ctx context.Context, p *discovery.Posting) error {
	var data struct {
		Items []struct {
			Description      string `json:"ExternalDescriptionStr"`
			Responsibilities string `json:"ExternalResponsibilitiesStr"`
			Qualifications   string `json:"ExternalQualificationsStr"`
		} `json:"items"`
	}
	q := url.Values{"onlyData": {"true"}, "expand": {"all"},
		"finder": {`ById;Id="` + p.ExternalID + `",siteNumber=` + s.site}}
	if err := s.c.GetJSON(ctx, s.Name(), s.api("recruitingCEJobRequisitionDetails"), q, english, &data); err != nil {
		return err
	}
	if len(data.Items) == 0 {
		return &discovery.SourceError{Source: s.Name(), Code: "http_404"}
	}
	it := data.Items[0]
	p.Description = join("\n\n", htmltext.Text(it.Description), htmltext.Text(it.Responsibilities),
		htmltext.Text(it.Qualifications))
	return nil
}
