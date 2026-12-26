package views

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// SourceRow is a source of jobs in a list.
type SourceRow struct {
	ID           int64
	Name, System string
	On           bool
	Read         *time.Time
	Error, State string
	Jobs         int
	Failures     int
}

func (r SourceRow) href() string { return "/admin/jobs/sources/" + i64(r.ID) }

func (r SourceRow) status(ctx context.Context) ui.StatusProps {
	switch {
	case !r.On:
		return ui.StatusProps{Label: T(ctx, "admin.source.is.off")}
	case r.State == "gone":
		return ui.StatusProps{Label: T(ctx, "admin.source.is.gone")}
	case r.Error != "":
		return ui.StatusProps{Label: T(ctx, "admin.source.is.failing"), Tone: ui.Warning}
	case r.State == "unknown":
		return ui.StatusProps{Label: T(ctx, "admin.source.is.new")}
	case r.State == "none":
		return ui.StatusProps{Label: T(ctx, "admin.source.is.quiet")}
	}
	return ui.StatusProps{Label: T(ctx, "admin.source.is.fine"), Tone: ui.Success}
}

// sourceError says in plain words why a source could not be read.
func sourceError(ctx context.Context, code string) string {
	key := "other"
	if n, err := strconv.Atoi(strings.TrimPrefix(code, "http_")); err == nil {
		switch {
		case n == 401 || n == 403 || n == 429:
			key = "held"
		case n == 404 || n == 410:
			key = "missing"
		case n >= 500:
			key = "down"
		}
	} else if code == "timeout" {
		key = "slow"
	} else if code == "decode" || code == "no_jobposting" || code == "empty" || code == "redirect" {
		key = "changed"
	}
	return T(ctx, "admin.source_error."+key, "code", strings.TrimPrefix(code, "http_"))
}

// FixedRow is a source every search reads besides the career pages.
type FixedRow struct {
	Name     string
	Open     int
	LastSeen *time.Time
	Error    string
}

func (r FixedRow) name() string { return UpperFirst(strings.ReplaceAll(r.Name, ":", " ")) }

// LagRow is how long after publication jobs were found: half of them within Median, nine of ten within P90.
type LagRow struct {
	Source      string
	Jobs        int
	Median, P90 time.Duration
}

func (r LagRow) name(ctx context.Context) string {
	system, slug, ok := strings.Cut(r.Source, ":")
	if !ok {
		return SystemName(ctx, system)
	}
	return UpperFirst(slug) + " (" + SystemName(ctx, system) + ")"
}

func slowest(list []LagRow) (top int) {
	for _, x := range list {
		top = max(top, int(x.Median.Minutes()))
	}
	return max(top, 1)
}

// JobsConsoleData is the page about finding jobs.
type JobsConsoleData struct {
	Name     string
	Days     []operator.Day
	Failing  int
	Problems []SourceRow
	Fixed    []FixedRow
	Lag      []LagRow
	Search   urlimport.CrawlStatus
	Coverage discovery.Coverage
}

func (d JobsConsoleData) looks() int { return d.Failing + len(d.Fixed) }

func (d JobsConsoleData) headline(ctx context.Context) string {
	n, ok := 0, false
	if len(d.Days) > 0 {
		today := d.Days[len(d.Days)-1]
		n, ok = today.Figures[operator.FigureJobsNew], today.Known(operator.FigureJobsNew)
	}
	switch {
	case !ok:
		return T(ctx, "admin.jobs.none")
	case d.looks() > 0:
		return T(ctx, "admin.jobs.look", "n", Number(ctx, n), "bad", Number(ctx, d.looks()))
	}
	return T(ctx, "admin.jobs.fine", "n", Number(ctx, n))
}

func searchState(ctx context.Context, s urlimport.CrawlStatus) string {
	switch {
	case s.Running && s.Sources > 0:
		return T(ctx, "admin.search_run.running", "n", Number(ctx, s.Read), "of", Number(ctx, s.Sources))
	case s.Running:
		return T(ctx, "admin.search_run.started")
	case s.Queued:
		return T(ctx, "admin.search_run.queued")
	case s.LastRunAt != nil && !s.LastRunAt.IsZero():
		return T(ctx, "admin.search_run.last", "when", Since(ctx, *s.LastRunAt))
	}
	return T(ctx, "admin.search_run.never")
}

// SourcesData is the list of sources.
type SourcesData struct {
	Name    string
	List    List
	Views   []string
	Counts  map[string]int
	Systems []string
	Rows    []SourceRow
	Total   int
}

func (d SourcesData) view() string { return or(d.List.Get("state"), d.Views[0]) }

func (d SourcesData) headline(ctx context.Context) string {
	n, bad := d.Counts["active"], d.Counts["failing"]
	switch {
	case d.Counts["all"] == 0:
		return T(ctx, "admin.sources.none")
	case bad > 0:
		return T(ctx, "admin.sources.look", "n", Number(ctx, n), "bad", bad)
	}
	return T(ctx, "admin.sources.fine", "n", Number(ctx, n))
}

func (d SourcesData) choices(ctx context.Context) []ui.Choice {
	var out []ui.Choice
	for i, v := range d.Views {
		to := v
		if i == 0 {
			to = ""
		}
		out = append(out, ui.Choice{Label: T(ctx, "admin.sources.view."+v), Count: Number(ctx, d.Counts[v]), Href: d.List.With("state", to), Active: d.view() == v})
	}
	return out
}

func (d SourcesData) systemOptions(ctx context.Context) []ui.Option {
	out := []ui.Option{{Label: T(ctx, "admin.sources.any_system")}}
	for _, s := range d.Systems {
		out = append(out, ui.Option{Value: s, Label: SystemName(ctx, s), Selected: d.List.Get("system") == s})
	}
	return out
}

func sourceColumns(ctx context.Context) []ui.Column {
	return []ui.Column{{Label: T(ctx, "admin.sources.company")}, {Label: T(ctx, "admin.sources.state"), Corner: true}, {Label: T(ctx, "admin.sources.system")}, {Label: T(ctx, "admin.sources.read")}, {Label: T(ctx, "admin.sources.jobs"), Num: true}}
}

// SourceDay is a day of a source.
type SourceDay struct {
	Day                 time.Time
	Reads, Failed, Jobs int
	Error               string
}

// SourceJob is a job a source has.
type SourceJob struct {
	ID       int64
	Title    string
	Found    time.Time
	Location string
}

// SourceData is one source.
type SourceData struct {
	Name    string
	Row     SourceRow
	Slug    string
	Own     bool
	Added   time.Time
	LastNew *time.Time
	Days    []SourceDay
	Newest  []SourceJob
}

func (d SourceData) headline(ctx context.Context) string {
	r := d.Row
	switch {
	case !r.On:
		return T(ctx, "admin.source.head.off", "name", r.Name)
	case r.State == "gone":
		return T(ctx, "admin.source.head.gone", "name", r.Name)
	case r.Error != "":
		return T(ctx, "admin.source.head.failing", "name", r.Name)
	case r.State == "unknown" || r.Read == nil:
		return T(ctx, "admin.source.head.new", "name", r.Name)
	case r.Jobs == 0:
		return T(ctx, "admin.source.head.quiet", "name", r.Name)
	}
	return T(ctx, "admin.source.head.fine", "name", r.Name, "n", r.Jobs)
}

func (d SourceData) lead(ctx context.Context) string {
	parts := []string{SystemName(ctx, d.Row.System)}
	if d.Row.Read != nil {
		parts = append(parts, T(ctx, "admin.source.read", "when", Since(ctx, *d.Row.Read)))
	}
	if d.LastNew != nil {
		parts = append(parts, T(ctx, "admin.source.last_new", "when", Since(ctx, *d.LastNew)))
	}
	return strings.Join(parts, " · ")
}

func (d SourceData) reads(ctx context.Context) ui.BarsProps {
	p := ui.BarsProps{Good: T(ctx, "admin.source.reads_ok"), Bad: T(ctx, "admin.source.reads_failed")}
	ok, bad := 0, 0
	for _, x := range d.Days {
		good := x.Reads - x.Failed
		ok, bad = ok+good, bad+x.Failed
		text := T(ctx, "admin.source.day", "ok", good, "bad", x.Failed)
		if x.Error != "" {
			text += " (" + sourceError(ctx, x.Error) + ")"
		}
		p.Days = append(p.Days, ui.Bar{Label: calendarDay(ctx, x.Day), Text: text, Good: good, Bad: x.Failed})
	}
	p.Text = T(ctx, "admin.source.reads_text", "ok", Number(ctx, ok), "bad", Number(ctx, bad), "days", len(d.Days))
	return p
}

func (d SourceData) jobs(ctx context.Context) []ui.Point {
	var out []ui.Point
	for _, x := range d.Days {
		out = append(out, ui.Point{Label: calendarDay(ctx, x.Day), Text: Number(ctx, x.Jobs), Value: x.Jobs})
	}
	return out
}

// CrawlStep is a step of the search that runs or waits.
type CrawlStep struct {
	Kind, Queue string
	Running     bool
	Since       time.Time
}

func (s CrawlStep) name(ctx context.Context) string { return workName(ctx, s.Kind) }

// CrawlLane is a Workday data center.
type CrawlLane struct {
	Name                      string
	Sources, Requests, Checks int
	Oldest, RestUntil         time.Time
}

// CensusRow is a job system with how many companies use it.
type CensusRow struct {
	System    string
	Supported bool
	Companies int
}

// CrawlerData is the technical side of the search.
type CrawlerData struct {
	Name         string
	Now          time.Time
	Jobs         []CrawlStep
	Runs         []discovery.Progress
	Lanes        []CrawlLane
	Lag, Slowest []LagRow
	Census       []CensusRow
	CensusAt     time.Time
	Search       urlimport.CrawlStatus
	Coverage     discovery.Coverage
}

func (d CrawlerData) active() bool { return len(d.Runs) > 0 || len(d.Jobs) > 0 }

func (d CrawlerData) headline(ctx context.Context) string {
	if len(d.Runs) > 0 {
		r := d.Runs[0]
		return T(ctx, "admin.crawler.running", "n", Number(ctx, r.Read), "of", Number(ctx, r.Sources))
	}
	if d.active() {
		return T(ctx, "admin.crawler.waiting")
	}
	return T(ctx, "admin.crawler.idle")
}

// missing are the systems getafjob cannot read, and how many companies use them.
func (d CrawlerData) missing() (list []CensusRow, companies, all int) {
	for _, x := range d.Census {
		all += x.Companies
		if !x.Supported {
			list, companies = append(list, x), companies+x.Companies
		}
	}
	return list[:min(len(list), 8)], companies, all
}

func most(list []CensusRow) int {
	if len(list) == 0 {
		return 1
	}
	return max(list[0].Companies, 1)
}

func every(active bool) string {
	if active {
		return "every 3s"
	}
	return "every 20s"
}
