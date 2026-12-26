package views

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// workKinds are the kinds of work in the background by what they are for.
var workKinds = map[string]string{
	"application_plan": "plan", "application_plan_round": "plan", "application_plan_slot": "plan", "application_recover": "apply", "application_handoffs": "apply", "forms": "apply",
	"crawl": "search", "crawl_due": "search", "watch": "search", "board_backlog": "search", "board_discovery": "search", "career_sites": "search", "ats_tenants": "search", "match": "match",
	"mail_send": "mail", "mail_read": "mail", "mail_sweep": "mail", "inbox": "mail", "email_bundles": "notify", "daily_summary": "notify", "search_alerts": "notify", "announce": "notify",
	"billing_event": "money", "billing_mail": "money", "billing_declaration": "money", "billing_sweep": "money", "billing_contact": "money", "support_sweep": "support", "support_mail": "support",
}

// workPurposes in the order of the page.
var workPurposes = []string{"plan", "apply", "search", "match", "mail", "notify", "money", "support", "upkeep"}

// WorkPurpose is what a kind of work is for: plan, apply, search, match, mail, notify, money, support or upkeep.
func WorkPurpose(kind string) string { return or(workKinds[kind], "upkeep") }

// workName is a kind of work in plain words.
func workName(ctx context.Context, kind string) string {
	key := "admin.work." + kind
	if t := T(ctx, key); t != key {
		return t
	}
	return T(ctx, "admin.work.other")
}

// WorkRow is the work for one purpose.
type WorkRow struct {
	Purpose                        string
	Waiting, Running, Failed, Done int
	Oldest                         time.Time
}

// stuckAfter is how long work may wait before something is wrong, as the alert says it.
const stuckAfter = 15 * time.Minute

func (w WorkRow) stuck(now time.Time) bool {
	return !w.Oldest.IsZero() && now.Sub(w.Oldest) > stuckAfter
}

// WorkFailure is work that failed.
type WorkFailure struct {
	ID      int64
	Kind    string
	GivenUp bool
	Attempt int
	Error   string
	At      time.Time
}

// RunLoad is what the runners of the server did in the last seven days.
type RunLoad struct {
	Runs      int
	Average   time.Duration
	Customers int
}

// ServerFacts describe the running installation.
type ServerFacts struct {
	Postgres     string
	Migration    int64
	URL          string
	Proxy        bool
	ProxyAnswers *bool
	Mail, Inbox  bool
	Backups      []BackupKind
}

// BackupKind is one part of the backups.
type BackupKind struct {
	Kind  string
	Last  time.Time
	Bytes int64
	Error string
}

// backupLate is how old the last success of a kind may be; the others follow the dump. The alerts use the same times.
var backupLate = map[string]time.Duration{"wal": time.Hour, "check": 52 * time.Hour}

func (b BackupKind) late(now time.Time) bool {
	late, ok := backupLate[b.Kind]
	if !ok {
		late = 28 * time.Hour
	}
	return now.Sub(b.Last) > late
}

// OperationData is whether everything runs.
type OperationData struct {
	Name            string
	Now             time.Time
	Version, Commit string
	HasWork         bool
	Parts           map[string]int
	Work            []WorkRow
	Failures        []WorkFailure
	Load            RunLoad
	Runners         []operator.Runner
	Server          ServerFacts
	Maintenance     *maintenance.State
}

// part is a part of the service and whether it runs.
type part struct {
	Key  string
	Up   bool
	Text string // more about it
}

func (d OperationData) parts(ctx context.Context) []part {
	out := []part{{Key: "web", Up: true}}
	if d.HasWork {
		out = append(out, part{Key: "worker", Up: d.Parts["worker"] > 0})
		if d.Server.Inbox {
			out = append(out, part{Key: "mail", Up: d.Parts["mail"] > 0})
		}
	}
	places, up := 0, false
	for _, r := range d.Runners {
		if r.Kind == "server" && !r.Silent {
			places, up = places+r.Places, true
		}
	}
	p := part{Key: "runner", Up: up}
	if up {
		p.Text = T(ctx, "admin.part.places", "n", places)
	}
	out = append(out, p)
	if d.Server.Proxy && d.Server.ProxyAnswers != nil {
		out = append(out, part{Key: "proxy", Up: *d.Server.ProxyAnswers})
	}
	return out
}

func (d OperationData) down(ctx context.Context) (out []part) {
	for _, p := range d.parts(ctx) {
		if !p.Up {
			out = append(out, p)
		}
	}
	return out
}

func (d OperationData) headline(ctx context.Context) string {
	down := d.down(ctx)
	switch {
	case d.Maintenance != nil && d.Maintenance.On:
		return T(ctx, "admin.operation.maintenance")
	case len(down) == 1:
		return T(ctx, "admin.operation.down."+down[0].Key)
	case len(down) > 1:
		return T(ctx, "admin.operation.down_many", "n", len(down))
	case len(d.holds()) > 0:
		return T(ctx, "admin.operation.held")
	case slices.ContainsFunc(d.Work, func(w WorkRow) bool { return w.stuck(d.Now) }):
		return T(ctx, "admin.operation.stuck")
	}
	return T(ctx, "admin.operation.fine")
}

func (d OperationData) lead(ctx context.Context) string {
	n := 0
	for _, w := range d.Work {
		n += w.Done
	}
	if n == 0 {
		return ""
	}
	return T(ctx, "admin.operation.lead", "n", Number(ctx, n))
}

func (d OperationData) holds() []maintenance.Hold {
	if d.Maintenance == nil {
		return nil
	}
	return d.Maintenance.Holds
}

func (d OperationData) work() []WorkRow {
	out := slices.Clone(d.Work)
	slices.SortFunc(out, func(a, b WorkRow) int {
		return slices.Index(workPurposes, a.Purpose) - slices.Index(workPurposes, b.Purpose)
	})
	return out
}

// Hours of a day in which applications go out.
const workingHours = 13

// room is for how many customers the runners are enough, by what a customer of the last week needed; 0: not known yet.
func (d OperationData) room() int {
	places := 0
	for _, r := range d.Runners {
		if r.Kind == "server" && !r.Silent {
			places += r.Places
		}
	}
	l := d.Load
	if places == 0 || l.Runs < 50 || l.Customers == 0 || l.Average <= 0 {
		return 0
	}
	runsADay := float64(places) * float64(workingHours*time.Hour) / float64(l.Average)
	each := float64(l.Runs) / 7 / float64(l.Customers)
	n := int(runsADay / each)
	for step := 1; ; step *= 10 { // two digits are honest enough
		if n/step < 100 {
			return n / step * step
		}
	}
}

// some is a number, or nothing: a table of zeros hides the numbers that matter.
func some(ctx context.Context, n int) string {
	if n == 0 {
		return ""
	}
	return Number(ctx, n)
}

func workColumns(ctx context.Context) []ui.Column {
	return []ui.Column{{Label: T(ctx, "admin.operation.what")}, {Label: T(ctx, "admin.operation.waiting")}, {Label: T(ctx, "admin.operation.running"), Num: true}, {Label: T(ctx, "admin.operation.done"), Num: true}, {Label: T(ctx, "admin.operation.failed"), Num: true}}
}

// ErrorsData are the errors of the service.
type ErrorsData struct {
	Name string
	List List
	Rows []operator.Fault
}

func (d ErrorsData) headline(ctx context.Context) string {
	n := 0
	for _, x := range d.Rows {
		if x.Done == nil {
			n++
		}
	}
	switch {
	case d.List.Get("q") != "":
		return T(ctx, "admin.errors.found", "n", len(d.Rows), "q", d.List.Get("q"))
	case n == 0:
		return T(ctx, "admin.errors.none")
	case d.List.Next != "":
		return T(ctx, "admin.errors.many", "n", n)
	}
	return T(ctx, "admin.errors.open", "n", n)
}

func (d ErrorsData) choices(ctx context.Context) []ui.Choice {
	now := d.List.Get("state")
	return []ui.Choice{{Label: T(ctx, "admin.errors.view.open"), Href: d.List.With("state", ""), Active: now == ""}, {Label: T(ctx, "admin.errors.view.all"), Href: d.List.With("state", "all"), Active: now != ""}}
}

// where is the page or the work an error belongs to.
func where(ctx context.Context, f operator.Fault) string {
	if f.Kind == operator.FaultJob {
		return workName(ctx, f.Place)
	}
	method, path, _ := strings.Cut(f.Place, " ")
	if method == "POST" {
		return T(ctx, "admin.errors.action", "path", path)
	}
	return T(ctx, "admin.errors.page", "path", or(path, f.Place))
}

// spelled is the number of a request the way it is read aloud.
func spelled(n string) string {
	if len(n) == 8 && !strings.Contains(n, "-") {
		return fmt.Sprintf("%s-%s", n[:4], n[4:])
	}
	return n
}

// MailsData are the mails that went out.
type MailsData struct {
	Name    string
	List    List
	Rows    []operator.MailEntry
	LastBad []operator.MailEntry
}

func (d MailsData) headline(ctx context.Context) string {
	n := 0
	for _, m := range d.LastBad {
		if time.Since(m.At) < 24*time.Hour {
			n++
		}
	}
	switch {
	case n >= 25:
		return T(ctx, "admin.mails.many", "n", n)
	case n > 0:
		return T(ctx, "admin.mails.bad", "n", n)
	}
	return T(ctx, "admin.mails.fine")
}

func (d MailsData) choices(ctx context.Context) []ui.Choice {
	now := d.List.Get("bad")
	return []ui.Choice{{Label: T(ctx, "admin.mails.view.all"), Href: d.List.With("bad", ""), Active: now == ""}, {Label: T(ctx, "admin.mails.view.bad"), Href: d.List.With("bad", "1"), Active: now != ""}}
}

func mailTone(result string) ui.Tone {
	if result == operator.MailSent {
		return ui.Success
	}
	return ui.Warning
}
