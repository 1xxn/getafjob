package web

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/jobkind"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/preview"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/wishes"
)

// A scene is a user in one situation, served from memory: the pages are tested and looked at with it, without a
// database. All people, companies and jobs are invented.
type scenery struct {
	srv   *Server
	token string
	user  uuid.UUID
	apps  *labApps
}

var scenes = []string{"week", "first", "nothing", "paused", "limit", "used", "waits", "off", "new", "bare", "many", "ask", "round", "calm", "still", "held", "bad", "empty", "desk", "none", "mails", "silent", "account", "chat", "solved", "gate", "banner", "pass", "due", "sending", "offer", "away"}

var labOwner = legal.Operator{Name: "Max Mustermann", Email: "post@example.org", Address: []string{"Musterstr. 1", "12345 Berlin"}}

func newScenery(name string, l i18n.Locale) scenery {
	now := time.Now()
	uid := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	tok, hash := identity.NewToken()
	role := identity.RoleUser
	method := identity.MethodMagicLink
	switch name {
	case "calm", "still", "held", "bad", "empty": // the console
		role, method = identity.RoleOwner, identity.MethodPasskey
	case "desk": // the console as support sees it
		role, method = identity.RoleSupport, identity.MethodPasskey
	case "gate": // an operator who has no passkey yet
		role = identity.RoleOwner
	}
	ids := identity.NewService(labIdentity{user: identity.User{ID: uid, Email: "max.mustermann@example.org", DisplayName: "Max Mustermann", Role: role, Locale: l, SignIn: method, SignedIn: now}, old: name == "due",
		sess: identity.Session{UserID: uid, Method: method, CreatedAt: now, LastSeen: now, ExpiresAt: now.Add(24 * time.Hour)}, hash: hash}, nil, nil)
	_ = ids.EnablePasskeys(&url.URL{Scheme: "https", Host: "jobs.example.org"})
	var seal plainSealer
	prof := labProfile(l)
	prefs := profile.Preferences{Titles: []string{"Backend Engineer", "Platform Engineer", "Site Reliability Engineer"}, Locations: []string{"Berlin"}, Remote: true,
		RemoteRegions: []string{pick(l, "Germany", "Deutschland")}, MinSalary: 75000}
	if name == "new" {
		prof, prefs = profile.Profile{}, profile.Preferences{}
	}
	if name == "ask" { // the setup asks what the user has worked with
		prof.Settled = false
	}
	sealed, _ := json.Marshal(prof)
	pref, _ := json.Marshal(prefs)
	pstore := &fakeProfileStore{pref: pref, sealed: sealed, version: 3}
	if name == "new" {
		pstore = &fakeProfileStore{}
	}
	items := &fakeItemStore{items: map[string][]profile.StoredItem{}}
	itemSvc := profile.NewItems(items, seal)
	labName := name
	if name == "away" || name == "offer" {
		labName = "week"
	}
	apps := newLabApps(uid, now, labName)
	srv := &Server{Identity: ids, Profile: profile.NewService(pstore, seal), Items: itemSvc, Stations: profile.NewStations(newLabStations(l, name != "new"), seal),
		Documents: profile.NewDocuments(newLabDocs(name != "new"), labFiles{}, seal), Jobs: matching.NewListings(labJobs{now: now, empty: name == "nothing" || name == "first" || name == "new", early: name == "first" || name == "new", apps: apps}),
		Discovery: &labDiscovery{first: name == "first"}, Apps: application.NewService(apps), Notify: labNotify{apps: apps, now: now}, Tracking: &fakeTrackingSvc{},
		Events: events.NewHub(), Found: labResolutions(), Shots: labShots{}, Handoffs: labHandoffs{}, TimeZone: time.Local, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})), VAPIDPublicKey: "key", Privacy: labPrivacy{},
		Features: views.Features{Mailbox: true, Billing: true}, Public: Public{Legal: legal.Facts{Operator: labOwner}}}
	srv.Support = newLabSupport(name, l, uid, now, apps)
	srv.Billing = newLabBilling(name, now)
	srv.Public.Legal = legal.Facts{Operator: legal.Operator{Name: "Max Mustermann", Email: "post@example.org", Address: []string{"Musterstr. 1", "12345 Berlin"}}, Billing: true, Inbox: true, Years: 8}
	if name != "bare" {
		srv.Foresight = labForesight{l: l, quiet: labName != "week" && name != "many" && name != "ask"}
		srv.Papers = labPapers{l: l, apps: apps}
		srv.Mail, srv.SiteAccounts = labMail{l: l, now: now, apps: apps}, &labSites{now: now}
		srv.Looks = labLook{prefs: prefs}
		srv.Wishes = wishes.NewService(&labWishes{}, srv.Looks, seal)
	}
	if name == "away" || name == "offer" { // applications that go out from the user's own computer
		srv.computers(name, apps, uid, now)
	}
	switch name {
	case "none": // a visitor
		srv.Public = Public{SignUp: "open", Base: &url.URL{Scheme: "https", Host: "jobs.example.org"}, Preview: preview.NewService(labPreviews{}, nil, nil),
			Legal: legal.Facts{Operator: labOwner, Billing: true, Inbox: true}}
	case "calm", "still", "held", "bad", "empty", "desk":
		srv.console(name, l, now)
	case "gate":
		srv.Operator = labOperator(name, l, nil)
	case "banner":
		srv.Operator = labOperator(name, l, []operator.Banner{{Title: pick(l, "Maintenance on Sunday evening", "Wartung am Sonntagabend"),
			Text: pick(l, "From 8 to 9 pm nobody can sign in. Your agent goes on by itself afterwards.", "Von 20 bis 21 Uhr kann sich niemand anmelden. Dein Agent macht danach von selbst weiter.")}})
	}
	if name != "new" {
		ctx := context.Background()
		for q, a := range map[string]string{"How did you hear about us?": "Company website", pick(l, "Do you have a driving licence?", "Hast du einen Führerschein?"): pick(l, "Yes, class B", "Ja, Klasse B"),
			"Which cloud providers have you worked with, and in which projects?": "AWS and Hetzner Cloud, mostly for the payment service at Beispiel Cloud and for a data platform with about forty services.",
			"T-shirt size": "L", "Preferred first name": "Max", "GitHub handle": "maxmuster", "Do you agree to be contacted by phone?": "Yes"} {
			_, _ = itemSvc.SaveAnswer(ctx, uid, profile.Answer{Question: q, Answer: a})
		}
	}
	return scenery{srv: srv, token: string(tok), user: uid, apps: apps}
}

func pick(l i18n.Locale, en, de string) string {
	if l == i18n.DE {
		return de
	}
	return en
}

func (s scenery) handler() http.Handler {
	mux := http.NewServeMux()
	s.srv.Register(mux)
	return mux
}

func labProfile(l i18n.Locale) profile.Profile {
	return profile.Profile{Personal: profile.Personal{FirstName: "Max", LastName: "Mustermann", Email: "max.mustermann@example.org", Phone: "+49 30 1234567", Street: "Musterstraße 1",
		PostalCode: "10115", City: "Berlin", Country: pick(l, "Germany", "Deutschland"), GitHub: "https://github.com/maxmuster"},
		Work: profile.Work{CurrentTitle: "Backend Engineer", CurrentEmployer: "Beispiel Cloud", YearsTotal: "7", NoticePeriod: pick(l, "3 months", "3 Monate"), SalaryExpectation: "82000",
			WorkAuthorizedEU: profile.Yes, NeedsSponsorship: profile.No, WorkCountries: []string{"EU"}, OfficeDays: "2", Travel: "25"},
		Skills:     []string{"Go", "Kubernetes", "PostgreSQL", "Terraform", "AWS", "Kafka", "Prometheus", "Linux", "Docker", "gRPC"},
		Languages:  []profile.Language{{Name: pick(l, "German", "Deutsch"), Level: "native"}, {Name: pick(l, "English", "Englisch"), Level: "C1"}},
		Statements: profile.Statements{WorkingTime: "full_time", Contract: "permanent", Military: "not_applicable"},
		Settled:    true, SkillYears: map[string]int{"Go": 6, "Kubernetes": 5, "PostgreSQL": 7, "Terraform": 3},
		Stories: []profile.Story{{Topic: "next", Language: string(l), Text: pick(l, "I look for a team that runs its own platform and writes the services on it.", "Ich suche ein Team, das seine Plattform selbst betreibt und die Dienste darauf selbst schreibt.")}}}
}

// labIdentity knows one user with one session; anything else is not part of the scenes.
type labIdentity struct {
	identity.Store
	identity.AdminStore
	user identity.User
	sess identity.Session
	hash identity.Hash
	old  bool // agreed to earlier terms, and changes the address
}

func (s labIdentity) SessionByHash(_ context.Context, h identity.Hash) (identity.User, identity.Session, error) {
	if string(h[:]) != string(s.hash[:]) {
		return identity.User{}, identity.Session{}, identity.ErrNotFound
	}
	return s.user, s.sess, nil
}

func (s labIdentity) UserByEmail(context.Context, string) (identity.User, error) {
	return identity.User{}, identity.ErrNotFound
}

func (s labIdentity) Sessions(context.Context, uuid.UUID, time.Time, time.Time) ([]identity.StoredSession, error) {
	info := func(n int, device string, m identity.Method, ago time.Duration) identity.SessionInfo {
		return identity.SessionInfo{ID: labID(n), Device: device, Method: m, CreatedAt: s.sess.CreatedAt, LastSeen: s.sess.LastSeen.Add(-ago)}
	}
	return []identity.StoredSession{{Hash: s.hash, SessionInfo: info(1, "Firefox, Windows", identity.MethodMagicLink, 0)},
		{SessionInfo: info(2, "Safari, iPhone", identity.MethodPasskey, 26*time.Hour)}, {SessionInfo: info(3, "", identity.MethodMagicLink, 9*24*time.Hour)}}, nil
}

func (s labIdentity) RecoveryState(context.Context, uuid.UUID) (bool, *identity.Recovery, error) {
	return false, nil, nil
}

func (s labIdentity) PendingInvites(_ context.Context, now time.Time) ([]identity.PendingInvite, error) {
	return []identity.PendingInvite{{ID: labID(901), Email: "neu@example.org", Role: identity.RoleUser, CreatedAt: now, ExpiresAt: now.Add(72 * time.Hour)}}, nil
}

func (s labIdentity) TouchSession(context.Context, identity.Hash, time.Time) error { return nil }

func (s labIdentity) Audit(context.Context, identity.AuditEvent) error { return nil }

func (s labIdentity) UserByID(context.Context, uuid.UUID) (identity.User, []identity.Passkey, error) {
	return s.user, []identity.Passkey{{ID: []byte("laptop"), Name: "Laptop", CreatedAt: s.sess.CreatedAt, LastUsed: s.sess.LastSeen.Add(-26 * time.Hour)}}, nil
}

func (s labIdentity) SetLocale(context.Context, uuid.UUID, string) error { return nil }

// labApps is the user's applications.
type labApps struct {
	*fakeAppStore
	list    []application.PipelineApplication
	reasons map[uuid.UUID]string
	queue   []application.QueueItem
	wait    []application.Waiting
	appr    []application.Approval
	ev      map[uuid.UUID]application.Evidence
	keys    map[string]uuid.UUID
	perDay  map[time.Time]int
	notes   map[uuid.UUID]application.NoteData

	mails, silent bool     // mails wait for a word; a company does not answer
	did           []string // what was done with mails and documents
	letters       map[int64]documents.Letter
}

func (a *labApps) byKey(k string) uuid.UUID { return a.keys[k] }

func labID(n int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("00000000-0000-4000-8000-%012d", 100+n))
}

func newLabApps(uid uuid.UUID, now time.Time, scene string) *labApps {
	a := &labApps{fakeAppStore: &fakeAppStore{userID: uid}, reasons: map[uuid.UUID]string{}, ev: map[uuid.UUID]application.Evidence{}, keys: map[string]uuid.UUID{},
		letters: map[int64]documents.Letter{}, mails: scene == "mails", silent: scene == "silent", perDay: map[time.Time]int{}, notes: map[uuid.UUID]application.NoteData{}}
	st := application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 10, RunnerChoice: application.RunnerServer, Mandate: &now, Saved: true}
	a.settings = &st
	n := 0
	add := func(key, company, title, loc string, s application.State, ago time.Duration, reason string) uuid.UUID {
		n++
		id := labID(n)
		a.list = append(a.list, application.PipelineApplication{ID: id, JobID: int64(1000 + n), State: s, CreatedAt: now.Add(-ago - 48*time.Hour), UpdatedAt: now.Add(-ago), Company: company, Title: title, Location: loc, Score: 84})
		if reason != "" {
			a.reasons[id] = reason
		}
		if key != "" {
			a.keys[key] = id
		}
		if s == application.Queued {
			at := now.Add(time.Duration(len(a.queue)*35+4) * time.Minute)
			a.queue = append(a.queue, application.QueueItem{ID: id, JobID: int64(1000 + n), Title: title, Company: company, StartAt: &at})
		}
		return id
	}
	waits := func(id uuid.UUID, stop application.Stop, live bool, qs ...application.Question) {
		i := slices.IndexFunc(a.list, func(x application.PipelineApplication) bool { return x.ID == id })
		w := application.Waiting{ID: id, JobID: a.list[i].JobID, State: a.list[i].State, Title: a.list[i].Title, Company: a.list[i].Company, Since: a.list[i].UpdatedAt, Stop: stop, Questions: qs}
		if live {
			until := now.Add(9*time.Minute + 30*time.Second)
			w.HandoffUntil = &until
		}
		a.wait = append(a.wait, w)
	}
	switch scene {
	case "new":
		a.settings = nil
		return a
	case "first":
		return a
	case "nothing":
		return a
	case "off":
		st.Level = application.LevelSuggest
		return a
	case "paused":
		st.Paused = &now
	case "limit":
		a.sent = 10
	case "used":
		a.sent, a.perMonth = 30, 30
	}
	if scene == "week" || scene == "many" || scene == "bare" {
		a.sent = 7
	}
	monday := weekStart(context.Background(), now)
	for d := monday; !d.After(now); d = d.AddDate(0, 0, 1) {
		a.perDay[d] = 7
	}
	for i := 1; i <= 7; i++ {
		a.perDay[monday.AddDate(0, 0, -i)] = []int{0, 0, 9, 6, 8, 10, 5}[i-1]
	}
	if scene != "waits" && scene != "round" && scene != "sending" {
		run := add("run", "Musterwerk Software", "Senior Platform Engineer", "Berlin", application.Running, 2*time.Minute, "")
		a.ev[run] = application.Evidence{Fields: []application.EvidenceField{{Label: "Name", Value: "Max Mustermann", Source: "profile.personal.first_name"}, {Label: "Notice period", Value: "3 months", Source: "profile.work.notice_period"},
			{Label: "Years of experience with Kubernetes", Value: "5", Source: "resolved#1"}, {Label: "Why do you want to work with us?", Value: "Moving to your own platform is what I did last at Beispiel Cloud.", Source: "resolved#2"}}}
		add("next", "Beispielbank IT", "Go Entwickler, Zahlungsverkehr", "Hamburg", application.Queued, 10*time.Minute, "")
		add("", "Windpark Digital", "Site Reliability Engineer", "Remote (Germany)", application.Queued, 11*time.Minute, "")
		add("", "Fichtenhain Services", "Backend Engineer, Datenplattform", "Leipzig", application.Queued, 12*time.Minute, "")
	} else {
		a.reasons = map[uuid.UUID]string{}
	}
	if scene == "limit" || scene == "used" || scene == "paused" {
		a.list[0].State = application.Submitted
	}
	inv := add("invite", "Nordlicht Systems", "Senior Backend Engineer", "Hamburg", application.Interview, 40*time.Minute, "")
	if slices.Contains([]string{"waits", "limit", "used", "paused", "ask", "round", "mails", "silent", "account"}, scene) {
		a.list[len(a.list)-1].State = application.Confirmed
	}
	proof := application.Evidence{Fields: []application.EvidenceField{{Label: "First name", Value: "Max", Source: "profile.personal.first_name"}, {Label: "Last name", Value: "Mustermann", Source: "profile.personal.last_name"},
		{Label: "CV", Value: "Max_Mustermann_CV.pdf", Source: "document#1", Kind: "file"}, {Label: "Cover letter", Value: "cover-letter.pdf", Source: "document#2", Kind: "file"}, {Label: "Notice period", Value: "3 months", Source: "profile.work.notice_period"},
		{Label: "I have read the privacy notice", Value: "checked", Source: labFound[0].source(), Kind: "checkbox"}, {Label: "Which project are you proud of?", Value: "I moved the payment service from a monolith to Go services. I also ran Kubernetes for 40 services.", Source: labFound[1].source(), Kind: "textarea"},
		{Label: "Years of experience with Rust", Value: "0", Source: labFound[2].source()}, {Label: "Have you worked with SAP?", Value: "No", Source: labFound[3].source(), Kind: "radio"}, {Label: "Country of residence", Value: "Germany", Source: labFound[4].source()}},
		BeforeSubmitCheckpointID: 1, ConfirmationCheckpointID: 2, ConfirmationURL: "https://jobs.example.org/thanks", Confirmed: true,
		Timeline: []application.TimelineEntry{{At: now.Add(-97 * time.Hour), Kind: "event", FromState: application.Matched, ToState: application.Queued}, {At: now.Add(-96 * time.Hour), Kind: "event", FromState: application.Queued, ToState: application.Running},
			{At: now.Add(-96 * time.Hour), Kind: "checkpoint", Page: 1, CheckpointID: 1}, {At: now.Add(-95 * time.Hour), Kind: "event", FromState: application.Submitting, ToState: application.Submitted}, {At: now.Add(-94 * time.Hour), Kind: "event", FromState: application.Submitted, ToState: application.Confirmed}}}
	a.ev[inv] = proof
	done := add("sent", "Birkenweg Labs", "Go Developer", "Remote", application.Confirmed, 66*time.Minute, "")
	a.ev[done] = proof
	add("", "Tannenhof AG", "Cloud Engineer", "München", application.Submitted, 80*time.Minute, "")
	add("", "Seestern Industrie", "DevOps Engineer", "Berlin", application.Submitted, 2*time.Hour, "")
	add("left", "Ahorn Consulting", "Consultant Cloud Native", "Köln", application.Parked, 3*time.Hour, application.ErrExcluded.Error())
	talk := add("talk", "Rosengarten Tech", "Platform Engineer", "Berlin", application.Interview, 26*time.Hour, "")
	at := now.Add(50 * time.Hour).Truncate(time.Hour)
	a.list[len(a.list)-1].InterviewAt = &at
	a.notes[talk] = application.NoteData{InterviewAt: &at, Notes: "Lena asks about on-call duty."}
	a.ev[talk] = proof
	add("no", "Kastanie Media", "Backend Developer", "Berlin", application.Rejected, 80*time.Hour, "")
	add("hand", "Donaudampf Logistik", "Linux System Engineer", "Wien", application.Parked, 28*time.Hour, "external: bot check")
	add("stuck", "Eichenhof Versicherung", "Software Engineer Plattform", "Remote", application.Parked, 30*time.Hour, "the form did not move on")
	switch scene {
	case "week", "bare", "waits", "many":
		q := add("answers", "Kieselstein Robotics", "Platform Engineer", "Dresden", application.Parked, 5*time.Hour, "waiting for your answers")
		waits(q, application.StopAnswers, false, application.Question{Kind: application.QuestionField, Label: pick(i18n.EN, "Have you ever been on call?", ""), Input: "radio", Options: []string{"Yes", "No"}})
	}
	if scene == "account" {
		for _, c := range []string{"Seidenweg Systems", "Tulpenhain Software"} {
			waits(add("account", c, "Backend Engineer", "Berlin", application.Parked, 5*time.Hour, "account: an account is needed on jobs.example.org"), application.StopAccount, false)
		}
	}
	if scene == "sending" { // the user has just said yes
		id := add("yes", "Holunder Health", "Senior Go Engineer", "Berlin", application.Queued, time.Minute, "")
		x := &a.list[len(a.list)-1]
		asked := now.Add(-time.Hour)
		x.ApprovalAskedAt, x.ApprovedAt = &asked, &x.UpdatedAt
		a.ev[id] = application.Evidence{Fields: proof.Fields}
	}
	if scene == "waits" || scene == "many" || scene == "round" {
		for i, c := range []string{"Lindenblatt Software", "Moorlicht IT", "Sanddorn Systeme", "Wacholder Data"} {
			id := add("captcha", c, "Backend Engineer", "Berlin", application.Parked, time.Duration(6+i)*time.Hour, "handoff window closed: captcha")
			waits(id, application.StopCheck, false, application.Question{Kind: "captcha", Label: "captcha"})
		}
	}
	if scene == "waits" || scene == "many" {
		r := add("review", "Holunder Health", "Senior Go Engineer", "Berlin", application.Parked, 7*time.Hour, "waiting for your approval")
		asked := now.Add(-7 * time.Hour)
		a.list[len(a.list)-1].ApprovalAskedAt = &asked
		a.ev[r] = application.Evidence{Fields: proof.Fields}
		a.appr = append(a.appr, application.Approval{ID: r, JobID: a.list[len(a.list)-1].JobID, State: application.Parked, Title: "Senior Go Engineer", Company: "Holunder Health", Asked: asked, Reasons: []application.Reason{application.ReasonLevel}})
		add("unclear", "Quittenweg Mobility", "Backend Engineer", "Hannover", application.SubmitUnknown, 9*time.Hour, "")
	}
	if scene == "many" {
		for i := range 70 {
			s := []application.State{application.Submitted, application.Confirmed, application.Rejected, application.Submitted}[i%4]
			add("", fmt.Sprintf("Sehr Lange Firmenbezeichnung für Softwareentwicklung und Beteiligungen Nummer %d GmbH & Co. KG", i+1), "Senior Software Engineer (m/w/d) für verteilte Systeme mit Schwerpunkt Zahlungsverkehr", "Frankfurt am Main", s, time.Duration(i+4)*7*time.Hour, "")
		}
	}
	return a
}

func (a *labApps) at(id uuid.UUID) (application.PipelineApplication, bool) {
	i := slices.IndexFunc(a.list, func(x application.PipelineApplication) bool { return x.ID == id })
	if i < 0 {
		return application.PipelineApplication{}, false
	}
	return a.list[i], true
}

func (a *labApps) Get(_ context.Context, uid, id uuid.UUID) (application.App, error) {
	x, ok := a.at(id)
	if !ok || uid != a.userID {
		return application.App{}, application.ErrNotFound
	}
	return application.App{ID: id, JobID: x.JobID, State: x.State, UpdatedAt: x.UpdatedAt, PlaceAt: &x.UpdatedAt, ApprovalAsked: x.ApprovalAskedAt, Approved: x.ApprovedAt, RetryAt: x.RetryAt, ApprovalReasons: []application.Reason{application.ReasonLevel}}, nil
}

func (a *labApps) ByJob(ctx context.Context, uid uuid.UUID, job int64) (application.App, error) {
	for _, x := range a.list {
		if x.JobID == job {
			return a.Get(ctx, uid, x.ID)
		}
	}
	return application.App{}, application.ErrNotFound
}

func (a *labApps) Apply(_ context.Context, _ uuid.UUID, app application.App, c application.Change) error {
	for i := range a.list {
		if a.list[i].ID == app.ID {
			a.list[i].State, a.list[i].UpdatedAt = c.To, c.At
			a.queue = slices.DeleteFunc(a.queue, func(q application.QueueItem) bool { return q.ID == app.ID })
			a.wait = slices.DeleteFunc(a.wait, func(w application.Waiting) bool { return w.ID == app.ID })
			if c.To == application.Queued {
				a.queue = append(a.queue, application.QueueItem{ID: app.ID, JobID: app.JobID, Title: a.list[i].Title, Company: a.list[i].Company})
			}
		}
	}
	a.changes = append(a.changes, c)
	return nil
}

func (a *labApps) BookmarkJob(_ context.Context, _ uuid.UUID, job int64, now time.Time) (uuid.UUID, error) {
	for _, x := range a.list {
		if x.JobID == job {
			return x.ID, nil
		}
	}
	id := labID(len(a.list) + 500)
	j := labJob(job, now)
	a.list = append(a.list, application.PipelineApplication{ID: id, JobID: job, State: application.Matched, UpdatedAt: now, Company: j.Company, Title: j.Title, Location: j.Location})
	return id, nil
}

func (a *labApps) Create(ctx context.Context, uid uuid.UUID, job int64, _ application.State, now time.Time) (uuid.UUID, error) {
	return a.BookmarkJob(ctx, uid, job, now)
}

func (a *labApps) Evidence(_ context.Context, _, id uuid.UUID) (application.Evidence, error) {
	return a.ev[id], nil
}
func (a *labApps) Questions(_ context.Context, _, id uuid.UUID) ([]application.Question, error) {
	for _, w := range a.wait {
		if w.ID == id {
			return w.Questions, nil
		}
	}
	return nil, nil
}
func (a *labApps) CheckpointScreenshot(context.Context, uuid.UUID, uuid.UUID, int64) (string, error) {
	return "shot", nil
}
func (a *labApps) Approvals(context.Context, uuid.UUID) ([]application.Approval, error) {
	return a.appr, nil
}
func (a *labApps) Waiting(context.Context, uuid.UUID) ([]application.Waiting, error) {
	return a.wait, nil
}
func (a *labApps) PipelineApplications(context.Context, uuid.UUID) ([]application.PipelineApplication, error) {
	return a.list, nil
}
func (a *labApps) ParkReasons(context.Context, uuid.UUID) (map[uuid.UUID]string, error) {
	return a.reasons, nil
}
func (a *labApps) QueueItems(context.Context, uuid.UUID) ([]application.QueueItem, error) {
	return a.queue, nil
}

// Outcomes are fourteen weeks of invented applications; every scene without any that went out has none.
func (a *labApps) Outcomes(context.Context, uuid.UUID) ([]application.Outcome, error) {
	if len(a.list) == 0 {
		return nil, nil
	}
	now := time.Now()
	titles, companies := []string{"Senior Backend Engineer", "Platform Engineer", "Site Reliability Engineer", "Go Developer"}, []string{"Nordlicht Systems", "Birkenweg Labs", "Tannenhof AG", "Seestern Industrie", "Kastanie Media"}
	var out []application.Outcome
	for i := range 420 {
		sent := now.Add(-time.Duration(i) * 5 * time.Hour * 28 / 25)
		o := application.Outcome{ID: labID(5000 + i), State: application.Submitted, Title: titles[i%4], Company: companies[i%5], Workplace: []string{"remote", "hybrid", "onsite"}[i%3], Score: 62 + i%35,
			Sent: sent, Appeared: sent.Add(-time.Duration(i%5) * 20 * time.Hour)}
		if i%9 != 0 {
			o.State, o.Confirmed = application.Confirmed, sent.Add(time.Minute)
		}
		if i > 20 && i%7 == 0 {
			o.State, o.Declined = application.Rejected, sent.Add(time.Duration(3+i%9)*24*time.Hour)
		}
		if i > 8 && (i%23 == 0 || i%4 == 0 && i%5 == 0 && i%3 == 0) {
			o.State, o.Invited, o.Declined = application.Interview, sent.Add(time.Duration(2+i%6)*24*time.Hour), time.Time{}
		}
		out = append(out, o)
	}
	return out, nil
}

func (a *labApps) SubmitsPerDay(context.Context, uuid.UUID, time.Time) (map[time.Time]int, error) {
	return a.perDay, nil
}
func (a *labApps) GetNotes(_ context.Context, _, id uuid.UUID) (application.NoteData, error) {
	return a.notes[id], nil
}
func (a *labApps) SaveNotes(_ context.Context, _, id uuid.UUID, notes, salary string, at, follow *time.Time, _ time.Time) error {
	a.notes[id] = application.NoteData{ApplicationID: id, Notes: notes, SalaryDiscussed: salary, InterviewAt: at, FollowUpAt: follow}
	for i := range a.list {
		if a.list[i].ID == id {
			a.list[i].InterviewAt = at
		}
	}
	return nil
}
func (a *labApps) NavCounts(context.Context, uuid.UUID) (application.NavCounts, error) {
	var c application.NavCounts
	for _, x := range a.list {
		if x.State == application.Interview && x.InterviewAt != nil {
			continue // agreed: nobody waits for the user
		}
		c.Count(x.State, x.ApprovalAskedAt != nil && x.ApprovedAt == nil, a.reasons[x.ID], x.RetryAt != nil)
	}
	return c, nil
}

const labPosting = `We move the payment service of a bank from one large program to small Go services on Kubernetes.

What you do
- Build services in Go with PostgreSQL and Kafka
- Run them on Kubernetes with Terraform and Prometheus
- Work in a team of eight people

What you bring
- Several years with Go or a similar language
- Good knowledge of Kubernetes, PostgreSQL and AWS
- Experience with Istio and Rust is a plus`

// labJob makes a job up from its number.
func labJob(id int64, now time.Time) matching.Detail {
	names := []struct{ title, company, loc, place string }{
		{"Senior Backend Engineer", "Ankerplatz Payments", "Berlin", "hybrid"}, {"Platform Engineer Kubernetes", "Sternwarte Cloud", "Remote (Germany)", "remote"},
		{"Site Reliability Engineer", "Windrose Energie", "Hamburg", "hybrid"}, {"Go Developer", "Kupferkessel Software", "Leipzig", "onsite"}, {"DevOps Engineer", "Mühlenbach Digital", "Berlin", "remote"},
		{"Senior Software Engineer (m/w/d) für verteilte Systeme mit Schwerpunkt Zahlungsverkehr und Abrechnung", "Vereinigte Norddeutsche Softwarewerkstätten GmbH & Co. KG", "Remote (Germany, Austria, Switzerland, Netherlands, Poland, Czechia)", "remote"}}
	n := names[int(id)%len(names)]
	score := 94 - int(id%7)*5
	d := matching.Detail{Item: matching.Item{JobID: id, Title: n.title, Company: n.company, Location: n.loc, Workplace: n.place, FirstSeen: now.Add(-time.Duration(id%9) * 13 * time.Hour), Score: score, Decision: matching.Match,
		URL: "https://boards.greenhouse.io/example/jobs/" + fmt.Sprint(id), ApplyURL: "https://boards.greenhouse.io/example/jobs/" + fmt.Sprint(id)},
		Description: labPosting, Open: true, Reasons: []matching.Reason{{Code: "title.synonym", Points: 30, Params: map[string]string{"term": "Backend Engineer"}},
			{Code: "location.remote", Points: 15}, {Code: "level.fit", Points: 10, Params: map[string]string{"job": "senior"}}, {Code: "recency.recent", Points: 0, Params: map[string]string{"days": "8"}}, {Code: "language.fit", Points: 5, Params: map[string]string{"lang": "en"}}}}
	if id == 13 { // a site that only lets people in
		d.URL, d.ApplyURL = "https://www.arbeitsagentur.de/jobs/13", ""
	}
	if id == 14 { // one the agent keeps away from by itself
		d.Decision, d.Reasons = matching.Maybe, append(d.Reasons, matching.Reason{Code: "doubt.old", Params: map[string]string{"months": "16"}})
	}
	switch {
	case id <= 214:
	case id <= 694:
		d.Decision, d.Score = matching.Maybe, 58-int(id%9)
		d.Reasons = [][]matching.Reason{{{Code: "level.stretch", Params: map[string]string{"job": "lead"}}, {Code: "skills.fit", Params: map[string]string{"have": "Go", "missing": "Java, Kafka, Scala, Spark"}}},
			{{Code: "title.none"}}, {{Code: "skills.main", Params: map[string]string{"tech": "Java"}}}}[id%3]
	case id <= 706:
		d.Skipped = id%4 != 0
		d.Blocked = !d.Skipped
	default:
		d.Decision, d.Score = matching.Skip, int(id%30)
		d.Reasons = [][]matching.Reason{{{Code: "location.none", Hard: true}}, {{Code: "language.missing", Hard: true, Params: map[string]string{"lang": "de"}}}, {{Code: "kind.temp_work", Hard: true}},
			{{Code: "salary.below", Hard: true, Params: map[string]string{"top": "52000"}}}, {{Code: "skills.none"}, {Code: "title.none"}}}[id%5]
	}
	if id%3 != 0 {
		d.SalaryMin, d.SalaryMax, d.SalaryCurrency = 72000+int(id%5)*2000, 90000+int(id%5)*2000, "EUR"
	}
	return d
}

type labJobs struct {
	matching.Reader
	now   time.Time
	empty bool
	early bool // nothing was compared yet
	apps  *labApps
}

func (l labJobs) ListMatches(_ context.Context, _ uuid.UUID, f matching.Filter, offset, limit int) (out matching.List, err error) {
	out.Counts = map[matching.Decision]int{}
	if l.early {
		return out, nil
	}
	if l.empty {
		out.Counts[matching.Skip] = 40
		return out, nil
	}
	var all []matching.Item
	for i := range 20544 {
		j := labJob(int64(i+1), l.now).Item
		text := strings.ToLower(j.Title + j.Company)
		if f.Query != "" && !strings.Contains(text, strings.ToLower(f.Query)) || !f.SeenAfter.IsZero() && !j.FirstSeen.After(f.SeenAfter) || j.Score < f.MinScore ||
			len(f.Workplaces) > 0 && !slices.Contains(f.Workplaces, j.Workplace) || j.SalaryMax < f.MinSalary || f.WithSalary && j.SalaryMax == 0 || f.Company == "nobody" {
			continue
		}
		view := f.LeftOut == (j.Skipped || j.Blocked)
		switch {
		case j.Skipped || j.Blocked:
			out.LeftOut++
		default:
			out.Counts[j.Decision]++
		}
		if view && (f.LeftOut || len(f.Decisions) == 0 || slices.Contains(f.Decisions, j.Decision)) {
			all = append(all, j)
		}
	}
	switch f.Sort {
	case "match":
		slices.SortStableFunc(all, func(a, b matching.Item) int { return cmp.Compare(b.Score, a.Score) })
	case "salary":
		slices.SortStableFunc(all, func(a, b matching.Item) int { return cmp.Compare(b.SalaryMax, a.SalaryMax) })
	}
	out.Total, out.Items = len(all), all[min(offset, len(all)):min(offset+limit, len(all))]
	for i, it := range out.Items {
		out.Items[i].Reasons = labJob(it.JobID, l.now).Reasons
	}
	return out, nil
}

func (l labJobs) Facets(context.Context, uuid.UUID, matching.Filter) (matching.Facets, error) {
	return matching.Facets{matching.FacetWorkplace: {{Value: "remote", N: 107}, {Value: "hybrid", N: 71}, {Value: "onsite", N: 36}}, matching.FacetSalary: {{Value: "1", N: 143}},
		matching.FacetAge: {{Value: "1", N: 48}, {Value: "3", N: 142}, {Value: "7", N: 214}, {Value: "14", N: 214}, {Value: "30", N: 214}}, matching.FacetLevel: {{Value: "senior", N: 96}, {Value: "mid", N: 31}, {Value: "lead", N: 12}},
		matching.FacetTech:    {{Value: "Go", N: 121}, {Value: "Kubernetes", N: 98}, {Value: "PostgreSQL", N: 74}, {Value: "Docker", N: 61}, {Value: "AWS", N: 55}, {Value: "Terraform", N: 38}, {Value: "Java", N: 29}, {Value: "Kafka", N: 22}},
		matching.FacetCompany: {{Value: "Ankerplatz Payments", N: 36}, {Value: "Sternwarte Cloud", N: 36}}, matching.FacetHow: {{Value: "auto", N: 151}, {Value: "browser", N: 44}, {Value: "hand", N: 19}}}, nil
}

func (l labJobs) Market(context.Context) (matching.Market, error) {
	if l.early {
		return matching.Market{}, nil
	}
	return matching.Market{Jobs: 20544, Companies: 5120, New: 163}, nil
}

func (l labJobs) OpenLocations(context.Context) ([]string, error) {
	return []string{"Berlin", "Hamburg", "Leipzig"}, nil
}
func (l labJobs) LatestMatchedJob(context.Context, uuid.UUID) (int64, error) { return 214, nil }
func (l labJobs) Match(_ context.Context, _ uuid.UUID, id int64) (matching.Detail, error) {
	d := labJob(id, l.now)
	for _, a := range l.apps.list {
		if a.JobID == id {
			d.Title, d.Company, d.Location = a.Title, a.Company, a.Location
			if a.Company == "Donaudampf Logistik" {
				d.ApplyURL = "https://www.linkedin.com/jobs/view/1"
			}
		}
	}
	if id > 5000 {
		return d, matching.ErrNotFound
	}
	return d, nil
}
func (l labJobs) ListBlocklist(context.Context, uuid.UUID) ([]matching.BlocklistItem, error) {
	return []matching.BlocklistItem{{ID: 1, Kind: "company", Pattern: "Musterkonzern"}, {ID: 2, Kind: "keyword", Pattern: "SAP"}}, nil
}
func (l labJobs) AddBlocklist(context.Context, uuid.UUID, string, string) error { return nil }
func (l labJobs) RemoveBlocklist(context.Context, uuid.UUID, int64) error       { return nil }

type labDiscovery struct {
	fakeDiscoverySvc
	first bool
}

func (d *labDiscovery) CrawlStatus(context.Context) (urlimport.CrawlStatus, error) {
	return urlimport.CrawlStatus{Running: d.first, Read: 1240, Sources: 5300}, nil
}

type labNotify struct {
	NotificationService
	apps *labApps
	now  time.Time
}

func (n labNotify) GetPreferences(_ context.Context, u uuid.UUID) (notify.Preferences, error) {
	return notify.DefaultPreferences(u, "max.mustermann@example.org"), nil
}
func (n labNotify) SavePreferences(context.Context, notify.Preferences) error { return nil }
func (n labNotify) Activity(context.Context, uuid.UUID, time.Time, int) (notify.Activity, error) {
	var a notify.Activity
	for _, x := range n.apps.list {
		if x.State == application.Queued || x.State == application.Running {
			continue
		}
		a.Items = append(a.Items, notify.ActivityItem{Kind: notify.KindState, State: string(x.State), ApplicationID: x.ID, Title: x.Title, Company: x.Company, At: x.UpdatedAt})
	}
	return a, nil
}

type labForesight struct {
	l     i18n.Locale
	quiet bool
}

func (f labForesight) Outlook(context.Context, uuid.UUID) (foresight.Outlook, error) {
	return foresight.Outlook{Ready: 61, Waiting: 14, Misfit: 12, ByHand: 1}, nil
}
func (f labForesight) Unlocks(context.Context, uuid.UUID, int) ([]foresight.Unlock, error) {
	if f.quiet {
		return nil, nil
	}
	return []foresight.Unlock{{Question: foresight.Question{Label: pick(f.l, "Have you been on call before?", "Warst du schon einmal im Bereitschaftsdienst?"), Input: "text"}, Jobs: 14,
		Suggestion: pick(f.l, "Yes, for about two years in a rotation with six people.", "Ja, etwa zwei Jahre in einer Rotation mit sechs Leuten.")}}, nil
}
func (f labForesight) SkillAsks(context.Context, uuid.UUID, int) ([]foresight.SkillAsk, error) {
	var out []foresight.SkillAsk
	for i, n := range []string{"Azure", "Helm", "Argo CD", "Python", "React", "Istio", "GitLab CI", "Ansible", "Rust", pick(f.l, "On-call duty", "Bereitschaft")} {
		out = append(out, foresight.SkillAsk{Name: n, Jobs: 90 - 7*i})
	}
	return out, nil
}

func (f labForesight) LeftOut(context.Context, uuid.UUID, int) ([]foresight.Candidate, error) {
	return []foresight.Candidate{{JobID: 21, Title: "Backend Engineer (Werkstudent)", Company: "Kupferkessel Software", Misfit: "student"}, {JobID: 22, Title: "Senior Platform Engineer", Company: "Sternwarte Cloud", Misfit: "clearance"},
		{JobID: 23, Title: "Site Reliability Engineer", Company: "Mühlenbach Digital", Misfit: "country"}}, nil
}

func (f labForesight) ByHand(context.Context, uuid.UUID, int) ([]foresight.Candidate, error) {
	return []foresight.Candidate{{JobID: 5, Title: "Principal Platform Engineer", Company: "Gipfelwind AG"}}, nil
}

func (f labForesight) Preview(context.Context, uuid.UUID, int64) ([]foresight.Entry, error) {
	return []foresight.Entry{{Label: "First name", Value: "Max", Source: "profile.personal.first_name"}, {Label: "Last name", Value: "Mustermann", Source: "profile.personal.last_name"},
		{Label: "Notice period", Value: "3 months", Source: "profile.work.notice_period"}, {Label: "CV", Value: "Max_Mustermann_CV.pdf", Source: "document#1"},
		{Label: "Cover letter", Value: "Dear hiring team", Source: "textblock#1"}}, nil
}

// labPreviews knows only how many jobs are open, which the start page says.
type labPreviews struct{ preview.Store }

func (labPreviews) OpenJobs(context.Context) (int, error) { return 48210, nil }

type labPapers struct {
	l    i18n.Locale
	apps *labApps
}

func (labPapers) Options(context.Context, uuid.UUID) (documents.Options, error) {
	return documents.Options{TailorCV: true, Letters: true}, nil
}
func (p labPapers) SetOptions(_ context.Context, _ uuid.UUID, o documents.Options) error {
	p.apps.did = append(p.apps.did, fmt.Sprintf("options %+v", o))
	return nil
}
func (p labPapers) CV(context.Context, uuid.UUID, int64) (documents.HTMLDoc, error) {
	return documents.HTMLDoc{Name: "CV_Max_Mustermann.pdf", HTML: "<!doctype html><html lang=en><title>CV</title><h1>Max Mustermann</h1><p>Backend Engineer</p></html>",
		Changes: []documents.Change{{Code: "skills", Values: []string{"Go", "Kubernetes"}}, {Code: "lines", Values: []string{"PostgreSQL"}}, {Code: "left_out", Values: []string{"2"}}}}, nil
}
func (p labPapers) Letter(_ context.Context, _ uuid.UUID, job int64) (documents.Letter, error) {
	if l, ok := p.apps.letters[job]; ok {
		return l, nil
	}
	return documents.Letter{Language: string(p.l), Subject: pick(p.l, "Application", "Bewerbung"), Body: pick(p.l, "Hello,\n\nyou move a payment service to Go services. That is what I did last at Beispiel Cloud: I moved the payment service from a monolith to Go services and ran Kubernetes for 40 services.\n\nI look for a team that runs its own platform and writes the services on it.\n\nI look forward to talking to you.\n\nKind regards\nMax Mustermann",
		"Guten Tag,\n\nihr überführt einen Zahlungsdienst in Go-Dienste. Genau das habe ich zuletzt bei Beispiel Cloud gemacht: den Zahlungsdienst von einem Monolithen in Go-Dienste überführt und Kubernetes für 40 Dienste betreut.\n\nIch suche ein Team, das seine Plattform selbst betreibt und die Dienste darauf selbst schreibt.\n\nIch freue mich auf ein Gespräch.\n\nViele Grüße\nMax Mustermann")}, nil
}
func (p labPapers) Edits(context.Context, uuid.UUID) (map[int64]documents.Letter, error) {
	return p.apps.letters, nil
}
func (p labPapers) SaveLetter(_ context.Context, _ uuid.UUID, job int64, l documents.Letter) error {
	p.apps.letters[job] = l
	return nil
}
func (p labPapers) ResetLetter(_ context.Context, _ uuid.UUID, job int64) error {
	delete(p.apps.letters, job)
	return nil
}
func (p labPapers) Sent(ctx context.Context, u, id uuid.UUID) (documents.Sent, error) {
	if id == p.apps.byKey("no") {
		return documents.Sent{}, documents.ErrNotFound
	}
	l := documents.Letter{Body: pick(p.l, "This is the letter as it went out.", "So ging das Anschreiben raus.")}
	cv, _ := p.CV(ctx, u, 0)
	return documents.Sent{Letter: &l, LetterPage: &documents.HTMLDoc{Name: "cover-letter.pdf"}, CV: &cv}, nil
}
func (p labPapers) Match(context.Context, uuid.UUID, int64) (documents.Matching, error) {
	skill := func(name string, have bool, text string) documents.Point {
		return documents.Point{Requirement: documents.Requirement{Kind: documents.KindSkill, Key: name, Name: name, Must: true}, Have: have, Evidence: documents.Evidence{Text: text, Company: "Beispiel Cloud"}}
	}
	return documents.Matching{Points: []documents.Point{skill("Go", true, pick(p.l, "Moved the payment service from a monolith to Go services", "Zahlungsdienst von einem Monolithen in Go-Dienste überführt")), skill("Kubernetes", true, ""), skill("PostgreSQL", true, ""),
		{Requirement: documents.Requirement{Kind: documents.KindLanguage, Key: "en", Level: "C1"}, Have: true}, {Requirement: documents.Requirement{Kind: documents.KindYears, Years: 5}, Have: true}, skill("Istio", false, "")}, Open: []string{"salary", "on_call"}}, nil
}

type labMail struct {
	Mail
	l    i18n.Locale
	now  time.Time
	apps *labApps
}

func (labMail) Address(context.Context, uuid.UUID) (string, bool, error) {
	return "max.mustermann.k7qe@post.example.org", true, nil
}
func (labMail) AddressSettings(context.Context, uuid.UUID) (tracking.Address, error) {
	return tracking.Address{InForms: true}, nil
}
func (labMail) SetAddress(context.Context, uuid.UUID, bool, bool) error { return nil }

func (m labMail) Thread(_ context.Context, _, id uuid.UUID) ([]tracking.Message, error) {
	thanks := tracking.Message{ID: labID(800), From: `"Nordlicht Systems" <jobs@nordlicht.example>`, Subject: pick(m.l, "We have your application", "Deine Bewerbung ist da"), Text: pick(m.l, "Thank you, we get back to you.", "Danke, wir melden uns."),
		At: m.now.Add(-94 * time.Hour), Kind: tracking.CategoryReceived, State: tracking.StateConfirmed, CanAnswer: true}
	switch id {
	case m.apps.byKey("invite"):
		day := m.now.Truncate(24 * time.Hour)
		return []tracking.Message{thanks, {ID: labID(801), From: `"Lena Beispiel" <lena@nordlicht.example>`, Subject: pick(m.l, "Talk with Nordlicht Systems", "Gespräch mit Nordlicht Systems"), Text: pick(m.l, "Hello Max,\n\nyour application convinced us. We would like to get to know you in a video call of 45 minutes. Does one of these dates suit you? Or choose another one: https://nordlicht.example/termin/k7qe\n\nKind regards\nLena",
			"Hallo Max,\n\ndeine Bewerbung hat uns überzeugt. Wir würden dich gern in einem Videogespräch von 45 Minuten kennenlernen. Passt dir einer dieser Termine? Oder such dir einen anderen aus: https://nordlicht.example/termin/k7qe\n\nViele Grüße\nLena"), At: m.now.Add(-40 * time.Minute),
			Kind: tracking.CategoryInvitation, State: tracking.StateInterview, CanAnswer: true, Files: []string{"Unser_Team.pdf"}, Slots: []time.Time{day.Add(81 * time.Hour), day.Add(110*time.Hour + 30*time.Minute), day.Add(128 * time.Hour)}}}, nil
	case m.apps.byKey("no"):
		return []tracking.Message{{ID: labID(802), From: "Kastanie Media <karriere@kastanie.example>", Subject: pick(m.l, "Your application", "Deine Bewerbung"), Text: pick(m.l, "Unfortunately, we chose somebody else.", "Leider haben wir uns für jemand anderen entschieden."), At: m.now.Add(-80 * time.Hour),
			Kind: tracking.CategoryRejection, State: tracking.StateRejected}}, nil
	case m.apps.byKey("sent"):
		thanks.From = "Birkenweg Labs <jobs@birkenweg.example>"
		return []tracking.Message{thanks}, nil
	}
	return nil, nil
}

// Open has two mails in the scene for them: one without an application and one that may be a no.
func (m labMail) Open(context.Context, uuid.UUID) ([]tracking.Message, error) {
	if !m.apps.mails {
		return nil, nil
	}
	sent, other := m.apps.byKey("sent"), m.apps.byKey("no")
	return []tracking.Message{{ID: labID(803), From: "Recruiting Team <no-reply@bewerbung.example>", Subject: pick(m.l, "Your application as Cloud Engineer", "Deine Bewerbung als Cloud Engineer"), Text: pick(m.l, "Thank you for your interest. We look at your documents and get back to you.", "Danke für dein Interesse. Wir sehen uns deine Unterlagen an und melden uns."),
		At: m.now, Kind: tracking.CategoryReceived, Folder: tracking.FolderInbox, Candidates: []uuid.UUID{sent, other}},
		{ID: labID(804), From: "Birkenweg Labs <jobs@birkenweg.example>", Subject: pick(m.l, "News about your application", "Neues zu deiner Bewerbung"), Text: pick(m.l, "The position has changed, we have to start again.", "Die Stelle hat sich geändert, wir müssen neu anfangen."), At: m.now, Kind: tracking.CategoryRejection, Folder: tracking.FolderInbox, Unsure: true, Application: &sent}}, nil
}

func (m labMail) Draft(_ context.Context, _, _ uuid.UUID, k tracking.DraftKind, times []time.Time) (string, error) {
	return fmt.Sprintf("Hello,\n\n(%s, %d)\n\nKind regards\nMax Mustermann", k, len(times)), nil
}

func (m labMail) FollowUps(context.Context, uuid.UUID) ([]tracking.FollowUp, error) {
	if !m.apps.silent {
		return nil, nil
	}
	return []tracking.FollowUp{{Application: m.apps.byKey("sent"), Text: pick(m.l, "Hello,\n\nI applied for the Go Developer position and wanted to ask how things stand. I am still very interested. If you need anything else from me, I am happy to send it.\n\nKind regards\nMax Mustermann",
		"Guten Tag,\n\nich habe mich bei Ihnen als Go Developer beworben und möchte freundlich nach dem Stand fragen. Die Stelle interessiert mich weiterhin sehr.\n\nMit freundlichen Grüßen\nMax Mustermann")}}, nil
}

func (m labMail) CountOpen(ctx context.Context, u uuid.UUID) (int, error) {
	l, err := m.Open(ctx, u)
	return len(l), err
}

func (m labMail) Silent(_ context.Context, _ uuid.UUID, putOff func(uuid.UUID) bool) (uuid.UUID, bool, error) {
	id := m.apps.byKey("sent")
	return id, m.apps.silent && !putOff(id), nil
}

func (m labMail) did(what string) error {
	m.apps.did = append(m.apps.did, what)
	return nil
}
func (m labMail) Reply(_ context.Context, _, _ uuid.UUID, text string) error {
	return m.did("reply " + text)
}
func (m labMail) SendFollowUp(_ context.Context, _, _ uuid.UUID, text string) error {
	return m.did("ask " + text)
}
func (m labMail) Withdraw(_ context.Context, _, _ uuid.UUID, text string) error {
	return m.did("withdraw " + text)
}
func (m labMail) Undo(_ context.Context, _, id uuid.UUID) error { return m.did("undo " + id.String()) }
func (m labMail) Assign(_ context.Context, _, id, app uuid.UUID) error {
	return m.did("assign " + id.String() + " " + app.String())
}
func (m labMail) SetKind(_ context.Context, _, id uuid.UUID, k tracking.Category) error {
	return m.did("kind " + id.String() + " " + string(k))
}
func (m labMail) Accept(_ context.Context, _, id uuid.UUID, at time.Time, _ string) error {
	return m.did("accept " + id.String() + " " + at.UTC().Format(time.RFC3339))
}
func (m labMail) Agree(_ context.Context, _, id uuid.UUID, _ time.Time) error {
	return m.did("agree " + id.String())
}

type labSites struct {
	now  time.Time
	gone bool
}

func (s *labSites) List(context.Context, uuid.UUID) ([]portals.SiteAccount, error) {
	if s.gone {
		return nil, nil
	}
	return []portals.SiteAccount{{Host: "karriere.seestern.example", Login: "max.mustermann.k7qe@post.example.org", Password: "Muster-Wort-7-Beispiel", CreatedAt: s.now.Add(-50 * time.Hour)}}, nil
}
func (s *labSites) Forget(context.Context, uuid.UUID, string) error {
	s.gone = true
	return nil
}

type labLook struct{ prefs profile.Preferences }

func (l labLook) Look(context.Context, uuid.UUID) (wishes.Look, error) {
	two := 2
	k := wishes.Look{Titles: l.prefs.Titles, Places: l.prefs.Locations, Remote: l.prefs.Remote, Regions: l.prefs.RemoteRegions, MinSalary: l.prefs.MinSalary}
	if len(k.Titles) > 0 {
		k.OfficeDays, k.NotKinds = &two, []jobkind.Kind{jobkind.TempWork}
	}
	return k, nil
}
func (labLook) SaveLook(context.Context, uuid.UUID, wishes.Look, wishes.Look) error { return nil }

type labWishes struct{ list []wishes.Stored }

func (s *labWishes) Add(_ context.Context, _ uuid.UUID, x wishes.Stored) error {
	s.list = append([]wishes.Stored{x}, s.list...)
	return nil
}
func (s *labWishes) List(context.Context, uuid.UUID, int) ([]wishes.Stored, error) {
	return s.list, nil
}
func (s *labWishes) Get(_ context.Context, _, id uuid.UUID) (wishes.Stored, error) {
	for _, x := range s.list {
		if x.ID == id {
			return x, nil
		}
	}
	return wishes.Stored{}, wishes.ErrNotFound
}
func (s *labWishes) Undo(_ context.Context, _, id uuid.UUID, at time.Time) (bool, error) {
	for i := range s.list {
		if s.list[i].ID == id {
			s.list[i].Undone = &at
		}
	}
	return true, nil
}

// labShots draws a small grey picture.
type labShots struct{}

func (labShots) Get(context.Context, uuid.UUID, string) ([]byte, error) {
	return base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
}

type labHandoffs struct{}

func (labHandoffs) SessionFor(uuid.UUID) (*gateway.HandoffSession, bool) { return nil, false }

type labPrivacy struct{}

func (labPrivacy) Export(context.Context, uuid.UUID, io.Writer) error { return nil }
func (labPrivacy) DeleteAccount(context.Context, uuid.UUID) error     { return nil }

type labFiles map[string][]byte

func (f labFiles) Put(_ context.Context, _ uuid.UUID, key string, data []byte) error {
	f[key] = data
	return nil
}
func (f labFiles) Get(_ context.Context, _ uuid.UUID, key string) ([]byte, error) {
	if b, ok := f[key]; ok {
		return b, nil
	}
	return nil, errors.New("no file")
}
func (f labFiles) Delete(_ context.Context, _ uuid.UUID, key string) error {
	delete(f, key)
	return nil
}

type labDocs struct {
	profile.DocumentStore
	list []profile.StoredDocument
}

func newLabDocs(filled bool) *labDocs {
	if !filled {
		return &labDocs{}
	}
	doc := func(n int, kind, name string, size int) profile.StoredDocument {
		return profile.StoredDocument{Document: profile.Document{ID: labID(900 + n), Kind: kind, Mime: profile.MimePDF, Size: size, CreatedAt: time.Now().Add(-90 * time.Hour)}, SealedName: []byte(name)}
	}
	return &labDocs{list: []profile.StoredDocument{doc(1, profile.KindCV, "Max_Mustermann_CV.pdf", 182_000), doc(2, profile.KindCertificate, "Arbeitszeugnis_Muster_IT.pdf", 640_000), doc(3, profile.KindCertificate, "Bachelorzeugnis.pdf", 1_400_000)}}
}
func (d *labDocs) Documents(context.Context, uuid.UUID) ([]profile.StoredDocument, error) {
	return d.list, nil
}
func (d *labDocs) CountDocuments(context.Context, uuid.UUID) (int, error) { return len(d.list), nil }
func (d *labDocs) InsertDocument(_ context.Context, _ uuid.UUID, x profile.StoredDocument) error {
	d.list = append(d.list, x)
	return nil
}
func (d *labDocs) Document(_ context.Context, _, id uuid.UUID) (profile.StoredDocument, error) {
	for _, x := range d.list {
		if x.ID == id {
			return x, nil
		}
	}
	return profile.StoredDocument{}, profile.ErrNotFound
}
func (d *labDocs) DeleteDocument(_ context.Context, _, id uuid.UUID) (bool, error) {
	n := len(d.list)
	d.list = slices.DeleteFunc(d.list, func(x profile.StoredDocument) bool { return x.ID == id })
	return len(d.list) < n, nil
}

type labStations struct {
	profile.StationStore
	work []profile.StoredWorkExperience
	edu  []profile.StoredEducation
}

func newLabStations(l i18n.Locale, filled bool) *labStations {
	s := &labStations{}
	if !filled {
		return s
	}
	for i, w := range []profile.WorkExperience{{Company: "Beispiel Cloud", Title: "Backend Engineer", Location: "Berlin", StartDate: "2022-04", IsCurrent: true, DescriptionBullets: []string{
		pick(l, "Moved the payment service from a monolith to Go services", "Zahlungsdienst von einem Monolithen in Go-Dienste überführt"), pick(l, "Ran Kubernetes for 40 services with Terraform and Prometheus", "Kubernetes für 40 Dienste mit Terraform und Prometheus betreut")}},
		{Company: "Muster IT", Title: "Software Developer", Location: "Leipzig", StartDate: "2019-02", EndDate: "2022-03", DescriptionBullets: []string{pick(l, "Built interfaces in Go and PostgreSQL", "Schnittstellen in Go und PostgreSQL gebaut")}}} {
		b, _ := json.Marshal(w)
		s.work = append(s.work, profile.StoredWorkExperience{ID: labID(700 + i), Sealed: b, SortOrder: i})
	}
	b, _ := json.Marshal(profile.EducationStation{Institution: "Hochschule Beispiel", Degree: "B.Sc.", FieldOfStudy: pick(l, "Computer Science", "Informatik"), StartDate: "2015-10", EndDate: "2019-01", Grade: "1,8"})
	s.edu = append(s.edu, profile.StoredEducation{ID: labID(750), Sealed: b})
	return s
}
func (s *labStations) ListWorkExperiences(context.Context, uuid.UUID) ([]profile.StoredWorkExperience, error) {
	return s.work, nil
}
func (s *labStations) CountWorkExperiences(context.Context, uuid.UUID) (int, error) {
	return len(s.work), nil
}
func (s *labStations) GetWorkExperience(_ context.Context, _, id uuid.UUID) (profile.StoredWorkExperience, error) {
	for _, w := range s.work {
		if w.ID == id {
			return w, nil
		}
	}
	return profile.StoredWorkExperience{}, profile.ErrNotFound
}
func (s *labStations) InsertWorkExperience(_ context.Context, w profile.StoredWorkExperience) error {
	s.work = append(s.work, w)
	return nil
}
func (s *labStations) DeleteWorkExperience(_ context.Context, _, id uuid.UUID) (bool, error) {
	n := len(s.work)
	s.work = slices.DeleteFunc(s.work, func(w profile.StoredWorkExperience) bool { return w.ID == id })
	return len(s.work) < n, nil
}
func (s *labStations) ListEducations(context.Context, uuid.UUID) ([]profile.StoredEducation, error) {
	return s.edu, nil
}

type labAnswer struct {
	label, basis string
	method       answers.Method
	options      []string
}

// labFound are answers the server found: allowed, put together, a no from absence, and one that simply follows.
var labFound = []labResolution{{1000, labAnswer{"I have read the privacy notice", "consent:privacy", answers.MethodConsent, nil}}, {1001, labAnswer{"Which project are you proud of?", "work:Beispiel Cloud", answers.MethodDerived, nil}},
	{1002, labAnswer{"Years of experience with Rust", "settled", answers.MethodDerived, nil}}, {1003, labAnswer{"Have you worked with SAP?", "settled", answers.MethodDerived, []string{"Yes", "No"}}}, {1004, labAnswer{"Country of residence", "fact:personal.city", answers.MethodDerived, nil}}}

type labResolution struct {
	n int
	a labAnswer
}

func (r labResolution) source() string { return application.ResolvedSource + labID(r.n).String() }

func labResolutions() foundAnswers {
	var out foundAnswers
	for _, r := range labFound {
		out = append(out, answers.Resolution{ID: labID(r.n), Question: answers.Question{Label: r.a.label, Options: r.a.options}, Answer: answers.Answer{Method: r.a.method, Basis: r.a.basis}})
	}
	return out
}
