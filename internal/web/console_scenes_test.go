package web

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
	"github.com/1xxn/getafjob/internal/support"
)

// The scenes of the console: "calm" (a good day with 10,000 customers), "still" (nobody has written
// either), "bad" (everything that can be wrong is), "empty" (a new instance) and "desk" (somebody of support on a good day).

var consoleScenes = []string{"calm", "still", "held", "bad", "empty", "desk"}

func (s *Server) console(scene string, l i18n.Locale, now time.Time) {
	s.Operator = labOperator(scene, l, nil)
	s.Ops, s.System = labOps{scene}, labOps{scene}
	s.Maintenance = labMaintenance{on: scene == "bad" || scene == "held", held: scene == "held", now: now}
	s.Billing = nil
	if scene != "empty" {
		s.Billing = &billing.Service{Store: labMoney{scene: scene, now: now, l: l}, Gateway: labGateway{}, Zone: time.UTC,
			Allowance: func(context.Context) (int, int, error) { return 3, 10, nil }}
	}
	s.Support = newLabDesk(scene, l, now)
	s.Operator.AddAlerts(func(ctx context.Context) ([]operator.Alert, error) {
		r, err := s.Support.Report(ctx)
		if err != nil || r.Open == 0 {
			return nil, err
		}
		return []operator.Alert{{Code: "messages_waiting", Severity: operator.Note, Count: r.Open, Since: r.WaitingSince, Href: "/admin/messages"}}, nil
	})
}

type labMaintenance struct {
	on, held bool
	now      time.Time
}

func (m labMaintenance) State(context.Context) (maintenance.State, error) {
	if !m.on {
		return maintenance.State{}, nil
	}
	if m.held {
		return maintenance.State{Holds: []maintenance.Hold{{Reason: maintenance.HoldRestore, Since: m.now.Add(-40 * time.Minute)}}}, nil
	}
	return maintenance.State{On: true, Since: m.now.Add(-3 * time.Hour), Message: "Back at 9 pm."}, nil
}
func (labMaintenance) Set(context.Context, bool, string) error { return nil }
func (labMaintenance) Hold(context.Context) error              { return nil }
func (labMaintenance) Release(context.Context) error           { return nil }

// labOperator is the console's service without a database.
func labOperator(scene string, l i18n.Locale, banners []operator.Banner) *operator.Service {
	d := operator.Settings{SignUp: operator.SignUpOpen, MaxAccounts: 20000, FreePerMonth: 3, FirstMonth: 10, Features: map[string]bool{operator.FeatureHomeRunner: true, operator.FeatureMailbox: true},
		Sources: map[string]bool{"xing": true}, Operator: operator.Texts{Name: "Max Mustermann", Address: "Musterstr. 1; 12345 Berlin", Email: "post@example.org"}}
	if scene == "empty" || scene == "gate" || scene == "banner" {
		d = operator.Settings{SignUp: operator.SignUpClosed, FreePerMonth: 3, FirstMonth: 10}
	}
	return operator.New(labOperatorStore{scene: scene, l: l, banners: banners, now: time.Now()}, operator.Options{Defaults: d, Mail: true, Billing: scene != "empty",
		Stop:  func(r string) string { return r },
		Use:   func(context.Context, uuid.UUID) (int, int, error) { return 41, 60, nil },
		Names: map[string]string{"sign_up": "GETAFJOB_SIGNUP", "free_per_month": "GETAFJOB_APPLICATIONS_PER_MONTH", "operator.name": "GETAFJOB_OPERATOR_NAME", "operator.address": "GETAFJOB_OPERATOR_ADDRESS", "operator.email": "GETAFJOB_OPERATOR_EMAIL"},
		Server: []operator.ServerSetting{{Name: "GETAFJOB_PUBLIC_URL", Set: true}, {Name: "GETAFJOB_SMTP_URL", Set: true}, {Name: "GETAFJOB_STRIPE_KEY", Set: scene != "empty"}, {Name: "GETAFJOB_GOOGLE_CLIENT_ID"},
			{Name: "GETAFJOB_RUNNER_SECRET", Set: true}, {Name: "GETAFJOB_EGRESS_PROXY", Set: true}, {Name: "GETAFJOB_VAPID_KEY", Set: true}}})
}

type labOperatorStore struct {
	operator.Store
	scene   string
	l       i18n.Locale
	banners []operator.Banner
	now     time.Time
}

func (s labOperatorStore) busy() bool { return s.scene != "empty" }
func (s labOperatorStore) bad() bool  { return s.scene == "bad" }

func (s labOperatorStore) Settings(context.Context) ([]operator.Stored, error) {
	if !s.busy() || s.scene == "gate" || s.scene == "banner" {
		return nil, nil
	}
	by := labID(1)
	return []operator.Stored{{Key: "free_per_month", Value: json.RawMessage("5"), At: s.now.Add(-9 * 24 * time.Hour), By: &by, ByName: "Max Mustermann"},
		{Key: "feature.mailbox", Value: json.RawMessage("false"), At: s.now.Add(-26 * time.Hour), By: &by, ByName: "Erika Mustermann"}}, nil
}

func (s labOperatorStore) ChangeSettings(_ context.Context, _ *uuid.UUID, _ time.Time, change func([]operator.Stored) ([]operator.Stored, operator.Entry, error)) error {
	_, _, err := change(nil)
	return err
}

func (s labOperatorStore) Banners(context.Context, uuid.UUID, string, time.Time) ([]operator.Banner, error) {
	return s.banners, nil
}

func (s labOperatorStore) AddEntry(context.Context, operator.Entry) error { return nil }

func (s labOperatorStore) Entries(_ context.Context, f operator.EntryFilter, _ int64, limit int) ([]operator.Entry, error) {
	if !s.busy() {
		return nil, nil
	}
	me, erika := labID(1), labID(900)
	e := func(id int64, ago time.Duration, who, code string, about bool, d map[string]any) operator.Entry {
		x := operator.Entry{ID: id, At: s.now.Add(-ago), Source: operator.FromConsole, Actor: &me, ActorName: who, Code: code, Details: d}
		if about {
			x.Subject, x.SubjectName = &erika, "erika.mustermann@example.org"
		}
		return x
	}
	list := []operator.Entry{e(90, 12*time.Minute, "Max Mustermann", "support.answer", true, map[string]any{"conversation": 1042}),
		e(89, 50*time.Minute, "Max Mustermann", operator.CodeGift, true, map[string]any{"per_month": 100, "reason": "Two applications went out twice"}),
		e(88, 3*time.Hour, "Lena Beispiel", "admin.source_disabled", false, map[string]any{"source": 7}),
		e(87, 26*time.Hour, "Max Mustermann", operator.CodeSettings, false, map[string]any{"feature.mailbox": map[string]any{"from": true, "to": false}}),
		{ID: 86, At: s.now.Add(-27 * time.Hour), Source: operator.FromCommand, ActorName: "command line", Code: "admin.boards_imported"},
		e(85, 28*time.Hour, "Max Mustermann", "admin.user_deleted", false, nil),
		e(84, 50*time.Hour, "Lena Beispiel", "admin.role_changed", true, map[string]any{"role": "support"}),
		e(83, 51*time.Hour, "Max Mustermann", "admin.maintenance_changed", false, map[string]any{"on": false}),
		e(82, 52*time.Hour, "Max Mustermann", "admin.maintenance_changed", false, map[string]any{"on": true}),
		e(81, 80*time.Hour, "Lena Beispiel", "support.close", true, map[string]any{"conversation": 1038})}
	list[5].Subject = &me
	if f.Subject != nil {
		list = slices.DeleteFunc(list, func(x operator.Entry) bool { return x.SubjectName == "" })
	}
	if f.Code != "" {
		list = slices.DeleteFunc(list, func(x operator.Entry) bool { return x.Code != f.Code })
	}
	return list[:min(limit, len(list))], nil
}

func (s labOperatorStore) Alerts(context.Context, time.Time) ([]operator.Alert, error) {
	if !s.bad() {
		return nil, nil
	}
	return []operator.Alert{{Code: operator.AlertRunner, Severity: operator.Urgent, Since: s.now.Add(-25 * time.Minute), Href: "/admin/operation"},
		{Code: operator.AlertQueue, Severity: operator.Urgent, Count: 412, Since: s.now.Add(-41 * time.Minute), Href: "/admin/operation"},
		{Code: operator.AlertMail, Severity: operator.Urgent, Count: 23, Since: s.now.Add(-50 * time.Minute), Href: "/admin/operation"},
		{Code: operator.AlertBackup, Severity: operator.Soon, Since: s.now.Add(-53 * time.Hour), Href: "/admin/operation"},
		{Code: operator.AlertPayment, Severity: operator.Soon, Count: 3, Since: s.now.Add(-30 * time.Hour), Href: "/admin/money"},
		{Code: operator.AlertDeclared, Severity: operator.Soon, Count: 1, Since: s.now.Add(-20 * time.Hour), Href: "/admin/money"},
		{Code: operator.AlertHelp, Severity: operator.Soon, Count: 14, Href: "/admin/customers?state=help"},
		{Code: operator.AlertSources, Severity: operator.Note, Count: 31, Href: "/admin/jobs/sources?state=failing"},
		{Code: operator.AlertErrors, Severity: operator.Note, Count: 2, Since: s.now.Add(-5 * time.Hour), Href: "/admin/operation"}}, nil
}

// wave is a value of a day that grows slowly and is lower at weekends.
func wave(d time.Time, base, growth float64, back int) int {
	v := base + growth*float64(-back) + base*0.12*math.Sin(float64(back)*1.7)
	if w := d.Weekday(); w == time.Saturday || w == time.Sunday {
		v *= 0.55
	}
	return max(int(v), 0)
}

func (s labOperatorStore) Figures(_ context.Context, from, to time.Time, prefix string) (out []operator.Figure, err error) {
	if !s.busy() {
		return nil, nil
	}
	add := func(d time.Time, metric, label string, v int) {
		if strings.HasPrefix(metric, prefix) {
			out = append(out, operator.Figure{Day: d, Metric: metric, Label: label, Value: v})
		}
	}
	today := time.Date(s.now.Year(), s.now.Month(), s.now.Day(), 0, 0, 0, 0, time.UTC)
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		back := int(today.Sub(d).Hours() / 24)
		share := 1.0
		if back == 0 {
			share = 0.6
		}
		sent := int(share * float64(wave(d, 1450, 9, back)))
		if s.bad() && back == 0 {
			sent = 210
		}
		add(d, operator.FigureSignUps, "", int(share*float64(wave(d, 52, 0.5, back))))
		add(d, operator.FigureSent, "", sent)
		add(d, operator.FigureConfirmed, "", sent*93/100)
		add(d, operator.FigureInvited, "", sent*7/100)
		add(d, operator.FigureRevenue, "", 1248000-back*7100)
		add(d, operator.FigurePaying, "", 962-back*5)
		add(d, operator.FigureAccounts, "", 10042-back*48)
		add(d, operator.FigureAgents, "", 6120-back*21)
		add(d, operator.FigureOrdered, "", wave(d, 11, 0.1, back))
		add(d, operator.FigureCanceled, "", wave(d, 3, 0, back+1))
		add(d, operator.FigureWithdrawn, "", back%9/8)
		add(d, operator.FigureRefunded, "", back%9/8*1299)
		add(d, operator.FigureJobsNew, "", int(share*float64(wave(d, 1310, 2, back))))
		add(d, operator.FigureJobsOpen, "", 86400-back*140)
		add(d, operator.FigureJobsDelay, "", 34+back%5*3)
		add(d, operator.FigureSourcesOK, "", 98-back%2)
		for i, x := range []struct {
			name           string
			part, bad, why int
		}{{"greenhouse", 24, 3, 0}, {"personio", 21, 4, 1}, {"workday", 13, 9, 2}, {"successfactors", 11, 5, 3}, {"lever", 9, 1, 0}, {"smartrecruiters", 8, 2, 1}, {"softgarden", 6, 2, 0}, {"other", 8, 6, 2}} {
			ok, no := sent*x.part/100, sent*x.part*x.bad/2000
			if s.bad() && x.name == "workday" && back < 2 {
				ok, no = 6, 171
			}
			add(d, "system_reached", x.name, ok+no+i)
			add(d, "system_filled", x.name, ok+no/3)
			add(d, "system_sent", x.name, ok)
			add(d, "system_confirmed", x.name, ok*(97-x.bad)/100)
			add(d, "system_unclear", x.name, no/9)
			causes := []string{"form", "technical", "refused", "external"}
			add(d, "system_stopped", x.name+"|"+causes[x.why], no-no/3)
			add(d, "system_stopped", x.name+"|"+causes[(x.why+1)%4], no/3)
		}
		for k, v := range map[string]int{"quality_forms": 4100, "quality_forms_clear": 3420, "quality_read": 9320, "quality_reachable": 9700, "quality_sent": 38000, "quality_confirmed": 35350, "quality_invited": 2700,
			"quality_found": 30100, "quality_fast": 27600, "quality_to_sent": 95, "quality_first": 1400, "quality_to_first": 14} {
			add(d, k, "", v)
		}
	}
	return out, nil
}

func (s labOperatorStore) Accounts(context.Context, time.Time, time.Time) (int, int, error) {
	return 10042, 51, nil
}

var labPeople = []struct{ name, plan, state, help string }{{"Erika Mustermann", "plus", "running", ""}, {"Jonas Beispiel", "free", "running", "failing"}, {"Nina Probe", "pro", "running", ""}, {"Ali Muster", "plus", "running", "payment"},
	{"Sofia Vorlage", "free", "off", ""}, {"Tom Exempel", "free", "paused", ""}, {"", "free", "waitlist", ""}, {"Mia Musterfrau", "gift", "running", ""}, {"Paul Platzhalter", "plus", "running", "stuck"}, {"Lea Beispielhaft", "free", "running", ""},
	{"Ben Muster", "free", "blocked", ""}, {"", "free", "invited", ""}, {"Clara Probst", "plus", "running", ""}, {"Finn Vorname", "free", "off", ""}, {"Ida Nachname", "pro", "running", "mail"}, {"Emil Test", "free", "running", ""}}

func (s labOperatorStore) row(i int) operator.CustomerRow {
	p := labPeople[i%len(labPeople)]
	mail := strings.ToLower(strings.ReplaceAll(p.name, " ", ".")) + "@example.org"
	if p.name == "" {
		mail = fmt.Sprintf("neu%d@example.org", i)
	}
	r := operator.CustomerRow{Email: mail, Name: p.name, Role: "user", Plan: p.plan, State: p.state, Help: p.help, Since: s.now.Add(-time.Duration(i*i*7+3) * time.Hour), SentMonth: (i * 37) % 71}
	if p.name != "" {
		id := labID(900 + i)
		seen := s.now.Add(-time.Duration(i*i*11+4) * time.Minute)
		r.ID, r.LastSeen = &id, &seen
	} else {
		r.SentMonth = 0
	}
	return r
}

func (s labOperatorStore) Customers(_ context.Context, f operator.CustomerFilter, _ *operator.Position, limit int, _ time.Time) (rows []operator.CustomerRow, total int, err error) {
	if !s.busy() {
		return nil, 0, nil
	}
	for i := range 40 {
		r := s.row(i)
		if f.State == operator.StateHelp && r.Help == "" || f.State != "" && f.State != operator.StateHelp && r.State != f.State || f.Plan != "" && r.Plan != f.Plan ||
			!strings.Contains(strings.ToLower(r.Email+r.Name), strings.ToLower(f.Query)) {
			continue
		}
		rows = append(rows, r)
	}
	total = len(rows)
	if f.Query == "" {
		total = map[string]int{"": 10042, "help": 14, "running": 6120, "off": 2211, "paused": 640, "blocked": 9, "waitlist": 980, "invited": 82}[f.State]
	}
	if s.scene != "bad" && f.State == operator.StateHelp {
		total = 3
	}
	return rows[:min(limit, len(rows))], total, nil
}

func (s labOperatorStore) Customer(_ context.Context, id uuid.UUID, _ time.Time) (operator.Customer, error) {
	i := -1
	for n := range 40 {
		if labID(900+n) == id {
			i = n
		}
	}
	if i < 0 || s.row(i).ID == nil {
		return operator.Customer{}, operator.ErrNotFound
	}
	at := func(d time.Duration) *time.Time { t := s.now.Add(d); return &t }
	c := operator.Customer{CustomerRow: s.row(i), Locale: "de", Passkeys: i % 2,
		Sessions: []operator.CustomerSession{{Method: "magic_link", Created: s.now.Add(-200 * time.Hour), LastSeen: s.now.Add(-4 * time.Minute)}, {Method: "passkey", Created: s.now.Add(-20 * time.Hour), LastSeen: s.now.Add(-19 * time.Hour)}},
		Agent:    operator.Agent{Level: "autonomous", DailyLimit: 10, LastSent: at(-22 * time.Minute), SentToday: 6, Approvals: 0, Profile: true, Waiting: map[string]int{"queued": 4, "running": 1, "needs_input": 2}}}
	apps := []struct{ company, title, system, state, reason, step string }{{"Eichenhof Versicherung", "Software Engineer Plattform", "workday", "failed", "form", "3"}, {"Birkenweg Labs", "Go Developer", "greenhouse", "confirmed", "", ""},
		{"Tannenhof AG", "Cloud Engineer", "personio", "submitted", "", ""}, {"Nordlicht Systems", "Senior Backend Engineer", "lever", "needs_input", "answers", "2"}, {"Seestern Industrie", "DevOps Engineer", "successfactors", "submit_unknown", "refused", "4"}}
	for n, a := range apps {
		c.Applications = append(c.Applications, operator.ApplicationRow{ID: labID(3000 + n), UserID: id, Company: a.company, Title: a.title, System: a.system, State: a.state, Reason: a.reason, Step: a.step, At: s.now.Add(-time.Duration(n*n*50+22) * time.Minute)})
	}
	if c.Plan == "plus" || c.Plan == "pro" {
		c.Contract = &operator.Contract{Plan: c.Plan, Version: 1, PriceCents: 1299, Status: "active", Started: s.now.Add(-1000 * time.Hour), PeriodEnd: s.now.Add(260 * time.Hour)}
		c.Orders = []operator.Order{{ID: labID(3100), Plan: c.Plan, PriceCents: 1299, At: s.now.Add(-1000 * time.Hour), Completed: at(-1000 * time.Hour)}}
		if c.Help == operator.HelpPayment {
			c.Contract.Status, c.Contract.GraceUntil = "past_due", at(200*time.Hour)
		}
	}
	if c.Plan == "gift" {
		c.Gift = &operator.Gift{PerMonth: 100, Reason: "Two applications went out twice", Until: at(900 * time.Hour), By: "Max Mustermann", At: s.now.Add(-50 * time.Minute)}
	}
	if c.State == operator.StateOff {
		c.Applications, c.Agent = nil, operator.Agent{Level: "suggest", DailyLimit: 10, Waiting: map[string]int{}}
	}
	return c, nil
}

func (s labOperatorStore) Applications(_ context.Context, f operator.ApplicationFilter, _ *operator.Position, limit int) (out []operator.ApplicationRow, err error) {
	if !s.busy() {
		return nil, nil
	}
	companies := []string{"Eichenhof Versicherung", "Seestern Industrie", "Donaudampf Logistik", "Kastanie Media", "Fichtenhain Services", "Musterwerk Software", "Beispielbank IT"}
	systems, reasons := []string{"workday", "successfactors", "workday", "personio", "other", "workday", "greenhouse"}, []string{"form", "refused", "technical", "form", "external", "form", "technical"}
	for i := range 34 {
		r := operator.ApplicationRow{ID: labID(3000 + i), UserID: labID(900), Company: companies[i%7], Title: "Platform Engineer", System: systems[i%7], State: "failed", Reason: reasons[i%7], Step: strconv.Itoa(1 + i%4), At: s.now.Add(-time.Duration(i*43+9) * time.Minute)}
		if f.System == "" || r.System == f.System {
			out = append(out, r)
		}
	}
	return out[:min(limit, len(out))], nil
}

func (s labOperatorStore) Application(_ context.Context, id uuid.UUID) (operator.Application, error) {
	sent := s.now.Add(-90 * time.Minute)
	done := s.now.Add(-22 * time.Minute)
	ev := func(ago time.Duration, from, to, actor, reason string) operator.ApplicationEvent {
		return operator.ApplicationEvent{At: s.now.Add(-ago), From: from, To: to, Actor: actor, Reason: reason}
	}
	return operator.Application{ApplicationRow: operator.ApplicationRow{ID: id, UserID: labID(900), Company: "Eichenhof Versicherung", Title: "Software Engineer Plattform", System: "workday", State: "failed", Reason: "form", Step: "3", At: done},
		JobID: 3, JobURL: "https://jobs.example.org/3", Created: s.now.Add(-30 * time.Hour), Sent: nil, Picked: true,
		Events: []operator.ApplicationEvent{ev(30*time.Hour, "matched", "queued", "user", ""), ev(26*time.Hour, "queued", "running", "runner", ""), ev(26*time.Hour, "running", "queued", "system", "technical"), ev(92*time.Minute, "queued", "running", "runner", ""), ev(22*time.Minute, "running", "failed", "runner", "form")},
		Runs: []operator.Run{{ID: labID(3201), Runner: "runner-a", System: "workday", Host: "eichenhof.example.org", Outcome: "failed", Started: sent, Finished: &done, Steps: 14, LastStep: "3"},
			{ID: labID(3200), Runner: "runner-a", System: "workday", Host: "eichenhof.example.org", Outcome: "expired", Started: s.now.Add(-26 * time.Hour), Finished: &sent, Steps: 4, LastStep: "1"}}}, nil
}

func (s labOperatorStore) Runners(context.Context, time.Time, time.Time) ([]operator.Runner, error) {
	last := s.now.Add(-6 * time.Second)
	if s.bad() {
		last = s.now.Add(-25 * time.Minute)
	}
	if !s.busy() {
		return nil, nil
	}
	return []operator.Runner{{ID: "runner-a", Kind: "server", Version: "2026.12.4", Places: 6, Working: 4, Waiting: 1, First: s.now.Add(-300 * time.Hour), Last: last, Sent24h: 811, Stopped24h: 63},
		{ID: "runner-b", Kind: "server", Version: "2026.12.4", Places: 6, Working: 5, First: s.now.Add(-300 * time.Hour), Last: last, Sent24h: 794, Stopped24h: 58},
		{ID: "home-51", Kind: "home", Version: "2026.12.3", Places: 1, First: s.now.Add(-90 * time.Hour), Last: s.now.Add(-20 * time.Second), Sent24h: 7}}, nil
}

func (s labOperatorStore) Faults(_ context.Context, f operator.FaultFilter, _ *operator.Position, _ int) ([]operator.Fault, error) {
	if !s.busy() || !s.bad() && f.Open {
		return nil, nil
	}
	done := s.now.Add(-20 * time.Hour)
	return []operator.Fault{{ID: 4, Kind: "page", Place: "GET /jobs/{id}", Cause: "load job: ERROR: canceling statement due to statement timeout (SQLSTATE N)", Count: 41, People: 17, First: s.now.Add(-5 * time.Hour), Last: s.now.Add(-12 * time.Minute), Version: "2026.12.4", Numbers: []string{"K7MWQ4AD", "PLX39TUR"}},
		{ID: 3, Kind: "job", Place: "match", Cause: "dial tcp [address]: connect: connection refused", Count: 3, First: s.now.Add(-9 * time.Hour), Last: s.now.Add(-8 * time.Hour), Version: "2026.12.4"},
		{ID: 2, Kind: "job", Place: "mail_send", Cause: "N N.N.N Service not available", Count: 23, People: 0, First: s.now.Add(-70 * time.Hour), Last: s.now.Add(-60 * time.Hour), Version: "2026.12.3", Done: &done}}, nil
}

func (s labOperatorStore) Mails(_ context.Context, f operator.MailFilter, _ int64, limit int) (out []operator.MailEntry, err error) {
	if !s.busy() {
		return nil, nil
	}
	kinds, results := []string{"magic_link", "daily_summary", "billing_order", "support_answer", "signup"}, []string{"sent", "sent", "sent", "bounced", "sent", "failed", "sent"}
	for i := range 30 {
		m := operator.MailEntry{ID: int64(500 - i), Address: "erika.mustermann@example.org", Kind: kinds[i%5], At: s.now.Add(-time.Duration(i*i*3+2) * time.Minute), Result: results[i%7]}
		if i%5 == 4 {
			m.Address = ""
		} else {
			id := labID(900)
			m.UserID = &id
		}
		if m.Result != "sent" {
			m.Detail = "550"
		}
		if f.Bad && m.Result == "sent" || f.UserID != nil && (m.UserID == nil || i > 14) {
			continue
		}
		out = append(out, m)
	}
	return out[:min(limit, len(out))], nil
}

func (s labOperatorStore) Announcements(context.Context, int) ([]operator.Announcement, error) {
	if !s.busy() {
		return nil, nil
	}
	stopped := s.now.Add(-300 * time.Hour)
	return []operator.Announcement{{ID: labID(3300), Kind: operator.KindNews, Title: map[string]string{"en": "Maintenance on Sunday evening", "de": "Wartung am Sonntagabend"}, Text: map[string]string{"en": "From 8 to 9 pm nobody can sign in.", "de": "Von 20 bis 21 Uhr kann sich niemand anmelden."},
		Audience: "all", Banner: true, Mail: true, From: s.now.Add(-2 * time.Hour), Until: s.now.Add(60 * time.Hour), By: "Max Mustermann", Created: s.now.Add(-2 * time.Hour), People: 9120, Mailed: 3600, Failed: 4},
		{ID: labID(3301), Kind: operator.KindNews, Title: map[string]string{"en": "More application systems", "de": "Mehr Bewerbungssysteme"}, Text: map[string]string{"en": "Your agent now fills in softgarden forms.", "de": "Dein Agent füllt jetzt auch Formulare von softgarden aus."}, Audience: "plus", Banner: true,
			From: s.now.Add(-600 * time.Hour), By: "Lena Beispiel", Created: s.now.Add(-600 * time.Hour), Stopped: &stopped}}, nil
}

// labMoney is what customers pay for.
type labMoney struct {
	billing.Store
	scene string
	now   time.Time
	l     i18n.Locale
}

func (m labMoney) Offers(context.Context) ([]billing.Offer, error) {
	from := m.now.Add(-5000 * time.Hour)
	return []billing.Offer{{Key: billing.Plus, Name: "Plus", Version: 1, PerMonth: 60, PriceCents: 1299, From: from}, {Key: billing.Pro, Name: "Pro", Version: 1, PerMonth: 200, PriceCents: 2499, From: from}}, nil
}

func (m labMoney) Numbers(context.Context, time.Time) (billing.Numbers, error) {
	n := billing.Numbers{Paying: map[string]int{"plus": 741, "pro": 221}, Ending: 18, Cents: 1514838}
	if m.scene == "bad" {
		n.PastDue, n.Stuck = 3, 2
		id := labID(900)
		n.Declared = []billing.Declaration{{ID: labID(3400), Kind: billing.KindWithdraw, UserID: &id, Statement: billing.Statement{Name: "Erika Mustermann", Email: "erika.mustermann@example.org", Contract: "Plus"}, ReceivedAt: m.now.Add(-20 * time.Hour)},
			{ID: labID(3401), Kind: billing.KindCancel, Statement: billing.Statement{Name: "Jonas Beispiel", Email: "jonas@example.org", Reason: pick(m.l, "I found a job.", "Ich habe eine Stelle gefunden.")}, ReceivedAt: m.now.Add(-3 * time.Hour)}}
	}
	return n, nil
}

func (m labMoney) OpenDeclarations(ctx context.Context) ([]billing.Declaration, error) {
	n, err := m.Numbers(ctx, m.now)
	return n.Declared, err
}

func (m labMoney) PlanVersions(context.Context) ([]billing.PlanVersion, error) {
	ago := func(h int) time.Time { return m.now.Add(-time.Duration(h) * time.Hour) }
	return []billing.PlanVersion{{Offer: billing.Offer{Key: "plus", Name: "Plus", Version: 3, PerMonth: 60, PriceCents: 1499, From: ago(-400)}}, {Offer: billing.Offer{Key: "plus", Name: "Plus", Version: 2, PerMonth: 60, PriceCents: 1299, From: ago(2000)}, Contracts: 702},
		{Offer: billing.Offer{Key: "plus", Name: "Plus", Version: 1, PerMonth: 40, PriceCents: 999, From: ago(5000)}, Contracts: 39}, {Offer: billing.Offer{Key: "plus90", Name: "Plus", Version: 1, PerMonth: 60, PriceCents: 4500, Days: 90, From: ago(900)}, Contracts: 44},
		{Offer: billing.Offer{Key: "pro", Name: "Pro", Version: 1, PerMonth: 200, PriceCents: 2499, From: ago(5000)}, Contracts: 221}}, nil
}

func (m labMoney) Coupons(context.Context) ([]billing.Coupon, error) {
	until, over := m.now.Add(900*time.Hour), m.now.Add(-90*time.Hour)
	return []billing.Coupon{{Code: "MESSE-2027", Percent: 20, Months: 3, MaxUses: 200, Used: 41, Until: &until, Note: pick(m.l, "Job fair in Berlin", "Jobmesse in Berlin")}, {Code: "K7QWM-3XPLT", Months: 2, Plan: "plus", Used: 1, MaxUses: 1}, {Code: "START", Percent: 50, Months: 1, Used: 310, Until: &over}}, nil
}
func (m labMoney) CustomerID(context.Context, uuid.UUID) (string, error) { return "cus_1", nil }
func (m labMoney) Refunds(context.Context, uuid.UUID) ([]billing.Refund, error) {
	return []billing.Refund{{ID: labID(3500), Payment: "pi_2", ProviderID: "re_1", Cents: 500, Reason: billing.RefundGoodwill, Note: "Two applications went out twice", CreatedAt: m.now.Add(-60 * time.Hour)}}, nil
}

type labGateway struct{ billing.Gateway }

func (labGateway) Invoices(context.Context, string, int) ([]billing.Invoice, error) {
	return []billing.Invoice{{ID: "in_1", Number: "2026-0412", PaymentIntent: "pi_1", Cents: 1299, Paid: true, CreatedAt: time.Now().Add(-200 * time.Hour), URL: "https://example.org/1.pdf"},
		{ID: "in_2", Number: "2026-0281", PaymentIntent: "pi_2", Cents: 1299, Paid: true, CreatedAt: time.Now().Add(-900 * time.Hour), URL: "https://example.org/2.pdf"}}, nil
}

// labOps is the search and the work in the background.
type labOps struct{ scene string }

func (o labOps) Facts(context.Context) (SystemFacts, error) {
	yes := o.scene != "bad"
	f := SystemFacts{Postgres: "19.0", Migration: 93, Mail: true, PublicURL: "https://jobs.example.org", EgressProxy: true, EgressReachable: &yes, Inbox: true, Backups: []BackupKind{{Kind: "dump", Last: time.Now().Add(-5 * time.Hour), Bytes: 480 << 20}, {Kind: "base", Last: time.Now().Add(-6 * time.Hour), Bytes: 2 << 30}, {Kind: "wal", Last: time.Now().Add(-4 * time.Minute)}, {Kind: "files", Last: time.Now().Add(-5 * time.Hour), Bytes: 9 << 30}, {Kind: "check", Last: time.Now().Add(-20 * time.Hour)}}}
	switch o.scene {
	case "bad":
		f.Backups[0].Last, f.Backups[0].Error = time.Now().Add(-53*time.Hour), "upload: connection reset by peer"
	case "empty":
		f.Backups = nil
	}
	return f, nil
}

func (o labOps) SourceCounts(context.Context) (map[string]int, error) {
	n := map[string]int{SourcesActive: 5120, SourcesFailing: 3, SourcesOwn: 230, SourcesQuiet: 9763, SourcesNew: 2100, SourcesGone: 945, SourcesOff: 12, SourcesAll: 18170}
	if o.scene == "bad" {
		n[SourcesFailing] = 31
	}
	return n, nil
}

func (o labOps) source(i int) SourceStat {
	read := time.Now().Add(-time.Duration(i*i*2+3) * time.Minute)
	names := []string{"Beispiel AG", "Muster GmbH", "Nordlicht Systems", "Tannenhof AG", "Eichenhof Versicherung", "Birkenweg Labs", "Seestern Industrie", "Fichtenhain Services"}
	x := SourceStat{ID: int64(7 + i), ATS: []string{"lever", "greenhouse", "personio", "workday", "workday", "ashby", "successfactors", "softgarden"}[i%8], Slug: strings.ToLower(strings.Fields(names[i%8])[0]), Company: names[i%8], Enabled: i%9 != 5, LastRead: &read, State: "it", Jobs: (i*13)%37 + 1}
	switch i % 8 {
	case 3:
		x.LastError, x.Failures = "http_429", 4
	case 4:
		x.LastError, x.Failures = "timeout", 1
	case 7:
		x.State, x.Jobs = "none", 0
	}
	return x
}

func (o labOps) Sources(_ context.Context, f SourceFilter) (p SourcePage, err error) {
	counts, _ := o.SourceCounts(context.Background())
	for i := range 40 {
		x := o.source(i)
		if (f.View != SourcesFailing || x.LastError != "") && (f.View != SourcesOff || !x.Enabled) && strings.Contains(strings.ToLower(x.Name()+x.ATS), strings.ToLower(f.Query)) && (f.System == "" || f.System == x.ATS) && len(p.Rows) < max(f.Limit, 1) {
			p.Rows = append(p.Rows, x)
		}
	}
	p.Total = counts[f.View]
	if f.Query != "" || f.System != "" {
		p.Total = len(p.Rows)
	}
	if p.Total > len(p.Rows) {
		p.Next = "25"
	}
	return p, nil
}

func (o labOps) Source(_ context.Context, id int64, now time.Time) (SourceDetail, bool, error) {
	if id < 7 || id > 60 {
		return SourceDetail{}, false, nil
	}
	fresh := now.Add(-7 * time.Hour)
	d := SourceDetail{SourceStat: o.source(int(id - 7)), Own: true, Added: now.Add(-2000 * time.Hour), LastNew: &fresh}
	for back := 29; back >= 0; back-- {
		x := SourceDay{Day: now.AddDate(0, 0, -back), Reads: 96, Jobs: 12 + (30-back)/3 + back%3}
		if d.LastError != "" && back < 3 {
			x.Failed, x.Error = 40+back*7, d.LastError
		} else if back == 17 {
			x.Failed, x.Error = 9, "timeout"
		}
		d.Days = append(d.Days, x)
	}
	for i, t := range []string{"Senior Backend Engineer (Go)", "Site Reliability Engineer", "Data Engineer", "Cloud Architect"} {
		d.Newest = append(d.Newest, SourceJob{ID: int64(i + 1), Title: t, Found: now.Add(-time.Duration(i*i*20+7) * time.Hour), Location: "Berlin"})
	}
	return d, true, nil
}

func (labOps) SetSourceEnabled(context.Context, int64, bool) (bool, error) { return true, nil }
func (labOps) ReadNext(context.Context, int64, time.Time) (bool, error)    { return true, nil }
func (labOps) Retry(context.Context, int64) error                          { return nil }
func (labOps) PlanNow(context.Context) error                               { return nil }

func (labOps) Systems(context.Context) ([]string, error) {
	return []string{"greenhouse", "lever", "personio", "successfactors", "workday"}, nil
}

func (labOps) Tenants(context.Context) (TenantCensus, error) {
	return TenantCensus{Crawl: "CC-MAIN-2026-47", At: time.Now().Add(-200 * time.Hour), Systems: []TenantStat{{"workday", true, 5210}, {"personio", true, 4120}, {"taleo", false, 2200}, {"greenhouse", true, 1903}, {"bamboohr", false, 1480}, {"softgarden", true, 912}}}, nil
}

func (o labOps) FixedSources(context.Context) ([]FixedSource, error) {
	seen := time.Now().Add(-40 * time.Minute)
	list := []FixedSource{{Name: "google", Open: 212, LastSeen: &seen}, {Name: "amazon", Open: 640, LastSeen: &seen}, {Name: "apple:de", Open: 38, LastSeen: &seen}}
	if o.scene == "bad" {
		list = append([]FixedSource{{Name: "eightfold", Error: "http_429"}}, list...)
	}
	return list, nil
}

func (o labOps) CrawlActivity(_ context.Context, now time.Time) (CrawlActivity, error) {
	if o.scene == "bad" {
		return CrawlActivity{}, nil
	}
	return CrawlActivity{Jobs: []CrawlJob{{Kind: "crawl", Queue: "crawl", Running: true, Since: now.Add(-14 * time.Minute)}, {Kind: "board_backlog", Queue: "discover", Since: now.Add(-3 * time.Minute)}},
		Runs:  []discovery.Progress{{Run: 812, Kind: "crawl", Phase: "read", Sources: 5120, Read: 3340, Failed: 3, Listed: 41200, Stored: 38100, New: 214, DetailsTodo: 900, Details: 640, Started: now.Add(-14 * time.Minute), At: now.Add(-4 * time.Second)}},
		Lanes: []CrawlLane{{LaneState: discovery.LaneState{Lane: "wd1", Requests: 240}, Boards: 310, Oldest: now.Add(-3 * time.Hour)}, {LaneState: discovery.LaneState{Lane: "wd3", Requests: 80, Checks: 2, RestUntil: now.Add(20 * time.Minute)}, Boards: 420, Oldest: now.Add(-9 * time.Hour)}}}, nil
}

func (labOps) Lag(context.Context, time.Time) (systems, slowest []SourceLag, err error) {
	return []SourceLag{{Source: "successfactors", Jobs: 402, Median: 5 * time.Hour, P90: 22 * time.Hour}, {Source: "workday", Jobs: 1804, Median: 3 * time.Hour, P90: 9 * time.Hour}, {Source: "personio", Jobs: 990, Median: 48 * time.Minute, P90: 3 * time.Hour}, {Source: "lever", Jobs: 310, Median: 25 * time.Minute, P90: time.Hour}},
		[]SourceLag{{Source: "workday:tannenhof", Jobs: 14, Median: 31 * time.Hour, P90: 60 * time.Hour}, {Source: "successfactors:seestern", Jobs: 6, Median: 22 * time.Hour, P90: 30 * time.Hour}}, nil
}

func (o labOps) Work(_ context.Context, now time.Time) ([]Work, error) {
	if o.scene == "empty" {
		return []Work{{Kind: "crawl_due", Done: 288}, {Kind: "identity_cleanup", Later: 1, Done: 24}}, nil
	}
	list := []Work{{Kind: "application_plan_slot", Waiting: 2, Running: 4, Later: 60, Done: 57600, Oldest: now.Add(-3 * time.Second)}, {Kind: "mail_send", Running: 1, Done: 3120}, {Kind: "email_bundles", Done: 288}, {Kind: "match", Waiting: 1, Running: 1, Done: 980, Oldest: now.Add(-8 * time.Second)},
		{Kind: "crawl", Running: 1, Done: 5}, {Kind: "watch", Done: 280}, {Kind: "billing_event", Done: 96}, {Kind: "support_sweep", Done: 1440}, {Kind: "figures", Done: 288}, {Kind: "forms", Done: 288}}
	if o.scene == "bad" {
		list[1].Waiting, list[1].Failed, list[1].Oldest = 23, 8, now.Add(-50*time.Minute)
		list[3].Waiting, list[3].Failed, list[3].Oldest = 389, 3, now.Add(-41*time.Minute)
	}
	return list, nil
}

func (o labOps) Failures(_ context.Context, _ int) ([]WorkFailure, error) {
	if o.scene != "bad" {
		return nil, nil
	}
	return []WorkFailure{{ID: 42, Kind: "mail_send", GivenUp: true, Attempt: 8, Error: "421 4.3.2 Service not available", At: time.Now().Add(-9 * time.Minute)}, {ID: 41, Kind: "match", GivenUp: true, Attempt: 3, Error: "dial tcp: connect: connection refused", At: time.Now().Add(-40 * time.Minute)},
		{ID: 40, Kind: "crawl", Attempt: 1, Error: "context deadline exceeded", At: time.Now().Add(-2 * time.Hour)}}, nil
}

func (o labOps) Parts(context.Context) (map[string]int, error) {
	switch o.scene {
	case "bad":
		return map[string]int{"serve": 4, "mail": 1}, nil
	case "empty":
		return map[string]int{"serve": 2, "worker": 3}, nil
	}
	return map[string]int{"serve": 6, "worker": 9, "mail": 1}, nil
}

func (o labOps) Load(context.Context, time.Time) (RunLoad, error) {
	if o.scene == "empty" {
		return RunLoad{}, nil
	}
	return RunLoad{Runs: 11420, Average: 74 * time.Second, Customers: 1310}, nil
}

func (d *labDiscovery) Coverage(context.Context, int) (discovery.Coverage, error) {
	return discovery.Coverage{Reports: 212, Known: 171, Hidden: 14, New: 21, Unreadable: 6, Channels: []discovery.ChannelCoverage{{Channel: "ats", Reports: 140, Missed: 8, MissedHosts: []string{"jobs.example.com"}}, {Channel: "careers", Reports: 51, Missed: 13, MissedHosts: []string{"karriere.example.net", "work.example.org"}}}}, nil
}

// labDesk are the conversations of the console.
type labDesk struct {
	*labSupport
	all []support.Stored
}

func newLabDesk(scene string, l i18n.Locale, now time.Time) *support.Service {
	s := newLabSupportStore("chat", l, labID(900), now, labID(3000))
	s.here = scene != "bad"
	d := labDesk{labSupport: s}
	if scene != "empty" && scene != "still" {
		people := []struct {
			name  string
			state support.State
			topic support.Topic
			text  string
			ago   time.Duration
		}{{"Erika Mustermann", support.WaitsForUs, support.TopicApplication, "", 10 * time.Minute}, {"Jonas Beispiel", support.New, support.TopicBilling, "", 35 * time.Minute}, {"", support.New, support.TopicOther, "", 3 * time.Hour},
			{"Ali Muster", support.WaitsForYou, support.TopicAccount, "", 26 * time.Hour}, {"Nina Probe", support.WaitsForYou, support.TopicAgent, "", 49 * time.Hour}, {"Tom Exempel", support.Done, support.TopicPrivacy, "", 90 * time.Hour}}
		for i, p := range people {
			c := s.chat
			c.ID, c.Number, c.State, c.Topic, c.User = labID(4000+i), int64(1042-i), p.state, p.topic, labID(900+i)
			c.OpenedAt, c.LastAt, c.Name, c.Email = now.Add(-p.ago-time.Hour), now.Add(-p.ago), p.name, strings.ToLower(strings.ReplaceAll(p.name, " ", "."))+"@example.org"
			c.Unread, c.WaitingSince, c.Application = 0, time.Time{}, uuid.Nil
			if p.state == support.New || p.state == support.WaitsForUs {
				c.Unread, c.WaitingSince = 1, now.Add(-p.ago)
				if scene == "bad" && i == 2 {
					c.WaitingSince = now.Add(-99 * time.Hour)
				}
			}
			if i == 0 {
				c.ID, c.Application, c.Assignee, c.Assigned = labChat, labID(3000), "Max Mustermann", labID(1)
			}
			if p.name == "" {
				c.User, c.Email, c.Sealed = uuid.Nil, "", []byte(`{"email":"nina@example.org","name":"Nina"}`)
			}
			d.all = append(d.all, c)
		}
		s.chat = d.all[0]
	}
	return supportOver(d, time.Now)
}

func (d labDesk) Inbox(_ context.Context, f support.Filter, _ []byte) (out []support.Stored, err error) {
	for _, c := range d.all {
		if (len(f.States) == 0 || slices.Contains(f.States, c.State)) && (f.User == uuid.Nil || c.User == f.User) && (f.Topic == "" || c.Topic == f.Topic) && (f.Assigned == uuid.Nil || c.Assigned == f.Assigned) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (d labDesk) InboxCounts(context.Context) (map[support.State]int, error) {
	out := map[support.State]int{}
	for _, c := range d.all {
		out[c.State]++
	}
	if len(d.all) > 0 {
		out[support.Done] = 318
	}
	return out, nil
}

func (d labDesk) Get(_ context.Context, id uuid.UUID) (support.Stored, error) {
	for _, c := range d.all {
		if c.ID == id {
			return c, nil
		}
	}
	return support.Stored{}, support.ErrNotFound
}

func (d labDesk) Thread(_ context.Context, id uuid.UUID) ([]support.Sealed, error) {
	list := slices.Clone(d.list)
	note, _ := json.Marshal(support.Content{Name: "Lena", Text: "Same form as in 1038. Workday asks for the certificate since this week."})
	return slices.Insert(list, 4, support.Sealed{Message: support.Message{ID: labID(799), Kind: support.Note, At: d.now.Add(-25 * time.Hour)}, Bytes: note}), nil
}

func (d labDesk) OperatorRead(context.Context, support.Conversation, time.Time) (bool, error) {
	return false, nil
}
func (d labDesk) Waiting(context.Context) (out []time.Time, err error) {
	for _, c := range d.all {
		if !c.WaitingSince.IsZero() {
			out = append(out, c.WaitingSince)
		}
	}
	return out, nil
}
func (d labDesk) Verdicts(context.Context, time.Time) (int, int, error) { return 88, 6, nil }
func (d labDesk) Switched(context.Context, uuid.UUID) (bool, error)     { return d.here, nil }
func (d labDesk) Operators(context.Context) ([]uuid.UUID, error) {
	return []uuid.UUID{labID(1), labID(2)}, nil
}
func (d labDesk) Person(_ context.Context, id uuid.UUID) (support.Person, error) {
	if id == labID(2) {
		return support.Person{Name: "Lena Beispiel", Email: "lena@example.org"}, nil
	}
	return support.Person{Name: "Max Mustermann", Email: "max.mustermann@example.org"}, nil
}
func (d labDesk) Snippets(context.Context) ([]support.Snippet, error) {
	if len(d.all) == 0 {
		return nil, nil
	}
	return []support.Snippet{{ID: labID(4100), Title: "Certificate missing", EN: "The form wants a certificate, and there is none in your documents. A PDF is enough.", DE: "Das Formular verlangt ein Zeugnis, und bei deinen Unterlagen ist keins. Ein PDF reicht."},
		{ID: labID(4101), Title: "Refund is on its way", EN: "Your money is on its way back. It takes up to five working days.", DE: "Dein Geld ist auf dem Rückweg. Das dauert bis zu fünf Werktage."}}, nil
}
func (d labDesk) Look(_ context.Context, app uuid.UUID, now time.Time) (uuid.UUID, time.Time, error) {
	return labID(900), now.Add(20 * time.Hour), nil
}
func (d labDesk) About(context.Context, uuid.UUID) ([]uuid.UUID, error) { return nil, nil }

// labReleased is an application a customer lets support look at.
type labReleased struct{}

func (labReleased) Look(_ context.Context, _, id uuid.UUID) (support.Application, error) {
	return support.Application{ID: id, Company: "Eichenhof Versicherung", Title: "Software Engineer Plattform", State: "failed", Fields: []support.Field{{Label: "First name", Value: "Erika"}, {Label: "Notice period", Value: "3 months"}, {Label: "Certificates", Value: ""}},
		Steps: []support.Step{{At: time.Now().Add(-2 * time.Hour), Text: "running"}, {At: time.Now().Add(-time.Hour), Text: "failed"}}}, nil
}

func (d labDesk) OperatorFile(_ context.Context, id uuid.UUID) (uuid.UUID, support.Sealed, error) {
	for _, m := range d.list {
		if strings.Contains(string(m.Bytes), id.String()) {
			return d.chat.ID, m, nil
		}
	}
	return uuid.Nil, support.Sealed{}, support.ErrNotFound
}

// AddFault says which page of a scene failed and why; a picture shows only that it did.
func (s labOperatorStore) AddFault(_ context.Context, f operator.Fault, _ string, _ *uuid.UUID) error {
	return fmt.Errorf("scene %s: %s: %s", s.scene, f.Place, f.Cause)
}
