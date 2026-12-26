// Command status checks from outside whether the site answers and writes a page about it. The workflow status.yml runs it
// every ten minutes on GitHub and puts the page on GitHub Pages, so it is there when the server is not. What it knows
// from before it reads from the page itself: nothing else keeps the history.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/1xxn/getafjob/internal/web/csstokens"
)

// kept is how many days the page shows.
const kept = 90

// State of the site.
const (
	up      = "up"
	planned = "maintenance"
	down    = "down"
)

// Day counts the checks of one day.
type Day struct {
	Date  string `json:"date"`
	Good  int    `json:"good"`
	Total int    `json:"total"`
}

// Status is what the page knows; status.json holds it for the next run.
type Status struct {
	State   string    `json:"state"`
	Since   time.Time `json:"since"`
	Checked time.Time `json:"checked"`
	Bad     int       `json:"bad"` // checks in a row that failed
	Days    []Day     `json:"days"`
}

// Incident is an issue with the label incident that a maintainer wrote.
type Incident struct {
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	CreatedAt time.Time  `json:"created_at"`
	ClosedAt  *time.Time `json:"closed_at"`
	Author    string     `json:"author_association"`
	Pull      any        `json:"pull_request"`
}

//go:embed page.html
var page string

func main() {
	url := flag.String("url", "", "address of the site, such as https://jobs.example.org")
	from := flag.String("page", "", "address of the status page, for its history")
	issues := flag.String("incidents", "", "file with the issues labelled incident (GitHub API)")
	css := flag.String("css", "internal/web/static/ui.css", "stylesheet with the colors of the app")
	out := flag.String("out", "", "directory for the page")
	flag.Parse()
	alarm, err := run(context.Background(), *url, *from, *issues, *css, *out, time.Now().UTC())
	if err != nil {
		fmt.Fprintln(os.Stderr, "status:", err)
		os.Exit(1)
	}
	if alarm {
		_, _ = fmt.Fprintln(os.Stdout, "alarm=true") // the workflow fails after the page is out, and GitHub mails its owner
	}
}

func run(ctx context.Context, url, from, issues, css, out string, now time.Time) (alarm bool, err error) {
	if url == "" || out == "" {
		return false, errors.New("-url and -out are needed")
	}
	last, err := history(ctx, from)
	if err != nil {
		return false, err // without its history the page would forget it
	}
	st := last.next(check(ctx, url, 10*time.Second), now)
	incidents, err := readIncidents(issues, now)
	if err != nil {
		return false, err
	}
	sheet, err := os.ReadFile(css) //nolint:gosec // named on the command line
	if err != nil {
		return false, err
	}
	light, dark, err := csstokens.Declarations(string(sheet), "bg", "surface", "border", "text", "text-2", "accent", "font")
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(out, 0o755); err != nil { //nolint:gosec // a public page
		return false, err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(out, "status.json"), b, 0o644); err != nil { //nolint:gosec // a public page
		return false, err
	}
	f, err := os.OpenFile(filepath.Join(out, "index.html"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644) //nolint:gosec // a public page
	if err != nil {
		return false, err
	}
	t := template.Must(template.New("page").Funcs(template.FuncMap{
		"time": func(t time.Time) string { return t.Format("2006-01-02 15:04 UTC") },
		"iso":  func(t time.Time) string { return t.Format(time.RFC3339) },
	}).Parse(page))
	err = errors.Join(t.Execute(f, map[string]any{"S": st, "Incidents": incidents, "Site": url, "Share": st.share(), "Bars": st.bars(now),
		"Light": template.CSS(light), "Dark": template.CSS(dark)}), f.Close()) //nolint:gosec // our own stylesheet
	return st.State == down && st.Bad == 2, err
}

// history reads what the page knew at the last run; a page that does not exist yet knows nothing.
func history(ctx context.Context, from string) (Status, error) {
	var s Status
	if from == "" {
		return s, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from+"/status.json", nil)
	if err != nil {
		return s, err
	}
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return s, err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusNotFound:
		return s, nil
	case http.StatusOK:
		return s, json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&s)
	}
	return s, fmt.Errorf("the status page answers %d", res.StatusCode)
}

// check asks the site up to three times, so that a lost packet is no outage.
func check(ctx context.Context, url string, pause time.Duration) string {
	client := &http.Client{Timeout: 30 * time.Second}
	state := down
	for i := range 3 {
		if i > 0 {
			time.Sleep(pause)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/login", nil)
		if err != nil {
			return down
		}
		res, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = res.Body.Close()
		switch {
		case res.StatusCode == http.StatusOK:
			return up
		case res.StatusCode == http.StatusServiceUnavailable && res.Header.Get("Retry-After") != "":
			state = planned // an update, or the operator closed it for a while
		}
	}
	return state
}

func (s Status) next(state string, now time.Time) Status {
	if s.State != state {
		s.State, s.Since = state, now
	}
	s.Checked = now
	s.Bad++
	if state != down {
		s.Bad = 0
	}
	date := now.Format(time.DateOnly)
	if n := len(s.Days); n == 0 || s.Days[n-1].Date != date {
		s.Days = append(slices.Clone(s.Days), Day{Date: date})
	}
	d := &s.Days[len(s.Days)-1]
	d.Total++
	if state != down {
		d.Good++
	}
	if n := len(s.Days); n > kept {
		s.Days = s.Days[n-kept:]
	}
	return s
}

// share is the share of good checks in percent.
func (s Status) share() string {
	good, total := 0, 0
	for _, d := range s.Days {
		good, total = good+d.Good, total+d.Total
	}
	if total == 0 {
		return ""
	}
	if good == total {
		return "100"
	}
	return fmt.Sprintf("%.2f", min(100*float64(good)/float64(total), 99.99))
}

// Bar is one day on the page.
type Bar struct {
	Date  string
	Class string // ok, some, bad or none (not checked)
	Text  string
}

func (s Status) bars(now time.Time) []Bar {
	days := map[string]Day{}
	for _, d := range s.Days {
		days[d.Date] = d
	}
	out := make([]Bar, 0, kept)
	for i := kept - 1; i >= 0; i-- {
		date := now.AddDate(0, 0, -i).Format(time.DateOnly)
		d, ok := days[date]
		b := Bar{Date: date, Class: "none", Text: "-"}
		if ok && d.Total > 0 {
			p := 100 * float64(d.Good) / float64(d.Total)
			b.Text = fmt.Sprintf("%.1f %%", p)
			switch {
			case d.Good == d.Total:
				b.Class = "ok"
			case p >= 95:
				b.Class = "some"
			default:
				b.Class = "bad"
			}
		}
		out = append(out, b)
	}
	return out
}

// readIncidents keeps what maintainers wrote: open ones, and closed ones for two weeks.
func readIncidents(file string, now time.Time) ([]Incident, error) {
	if file == "" {
		return nil, nil
	}
	b, err := os.ReadFile(file) //nolint:gosec // named on the command line
	if err != nil {
		return nil, err
	}
	var all, out []Incident
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	for _, i := range all {
		theirs := i.Author == "OWNER" || i.Author == "MEMBER" || i.Author == "COLLABORATOR"
		if theirs && i.Pull == nil && (i.ClosedAt == nil || now.Sub(*i.ClosedAt) < 14*24*time.Hour) {
			out = append(out, i)
		}
	}
	slices.SortFunc(out, func(a, b Incident) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}
