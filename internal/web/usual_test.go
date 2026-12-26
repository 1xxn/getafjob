package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

// Usual pay stands on the page of a job in Germany and at the question for the salary, always with its source; a job online
// for more than a year says why the agent keeps away from it.
func TestUsualPayAndWarning(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	_, ids := addJobs(t, a, goCriteria,
		discovery.Posting{ExternalID: "1", Company: "Acme GmbH", Title: "Go Developer", Location: "Berlin", Description: "We use Go.", Posted: time.Now().AddDate(-1, -4, 0).Format(time.DateOnly)},
		discovery.Posting{ExternalID: "2", Company: "Muster Ltd", Title: "Senior Go Developer", Location: "London, United Kingdom", Description: "We use Go."})
	old := a.do(http.MethodGet, jobPath(ids["Go Developer"]), nil, session, nil).Body.String()
	for _, want := range []string{"75,854", "Destatis", "genesis.destatis.de", "Online for 16 months"} {
		if !strings.Contains(old, want) {
			t.Errorf("job page lacks %q", want)
		}
	}
	abroad := a.do(http.MethodGet, jobPath(ids["Senior Go Developer"]), nil, session, nil).Body.String()
	if strings.Contains(abroad, "data-usual-pay") || strings.Contains(abroad, "Online for") {
		t.Error("a new job in London shows German pay or a warning")
	}
	if rec := a.do(http.MethodPost, "/setup/look", url.Values{"titles": {"Go Developer"}, "locations": {"Berlin"}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("look: %d", rec.Code)
	}
	if page := a.do(http.MethodGet, "/setup/pay", nil, session, nil).Body.String(); !strings.Contains(page, "75,854") || !strings.Contains(page, "dl-de/by-2-0") {
		t.Error("the salary step lacks the usual pay")
	}
}
