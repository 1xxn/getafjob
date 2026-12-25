package tracking_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/tracking"
)

// world is everything around the service, in memory.
type world struct {
	t       *testing.T
	svc     *tracking.Service
	user    uuid.UUID
	now     time.Time
	addr    *tracking.Address
	apps    []tracking.Application
	mails   []tracking.Record
	content map[uuid.UUID]tracking.Content
	files   map[string][]byte
	sent    []sent
	fail    error // of the mail server
	news    []tracking.Message
	jobs    []func() error
	at      map[uuid.UUID]time.Time // interviews
	box     tracking.MailboxAccount
	inBox   []tracking.Mail
}

type sent struct{ from, to, raw string }

func newWorld(t *testing.T) *world {
	w := &world{t: t, user: uuid.New(), now: time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC), content: map[uuid.UUID]tracking.Content{},
		files: map[string][]byte{}, at: map[uuid.UUID]time.Time{}}
	w.apps = []tracking.Application{
		{ID: uuid.New(), State: "submitted", Company: "Kieselstein Systems AG", Title: "Senior DevOps Engineer (m/w/d)", URL: "https://kieselstein.example/jobs/1", UpdatedAt: w.now.Add(-24 * time.Hour)},
		{ID: uuid.New(), State: "submitted", Company: "Tidal Metrics", Title: "Data Engineer", URL: "https://jobs.lever.co/tidalmetrics/1", UpdatedAt: w.now.Add(-24 * time.Hour)},
	}
	w.svc = tracking.NewService(w, w, tracking.Options{Domain: "post.example", Files: w, Transport: w, Apps: w, People: w, Notifier: w, Jobs: w,
		Mailbox: w, Key: func(context.Context) ([]byte, error) { return []byte("test key"), nil }, Now: func() time.Time { return w.now }})
	return w
}

func (w *world) find(id uuid.UUID) int {
	return slices.IndexFunc(w.mails, func(r tracking.Record) bool { return r.ID == id })
}

func (w *world) GetMailbox(context.Context, uuid.UUID) (tracking.MailboxAccount, error) {
	if w.box.Host == "" {
		return w.box, tracking.ErrNotFound
	}
	return w.box, nil
}
func (w *world) SaveMailbox(_ context.Context, a tracking.MailboxAccount) error {
	w.box = a
	return nil
}
func (w *world) UpdateMailboxCursor(_ context.Context, _ uuid.UUID, uid, v uint32, at time.Time, e string) error {
	w.box.LastUID, w.box.UIDValidity, w.box.LastCheckedAt, w.box.LastError = uid, v, &at, e
	return nil
}
func (w *world) EnabledMailboxes(context.Context, *time.Time) ([]uuid.UUID, error) {
	return []uuid.UUID{w.user}, nil
}
func (w *world) Address(context.Context, uuid.UUID) (tracking.Address, error) {
	if w.addr == nil {
		return tracking.Address{}, tracking.ErrNotFound
	}
	return *w.addr, nil
}
func (w *world) CreateAddress(_ context.Context, u uuid.UUID, local string, _ time.Time) (bool, error) {
	w.addr = &tracking.Address{UserID: u, Local: local, InForms: true}
	return true, nil
}
func (w *world) SetAddress(_ context.Context, a tracking.Address) error { w.addr = &a; return nil }
func (w *world) AddressOwner(_ context.Context, local string) (uuid.UUID, error) {
	if w.addr == nil || w.addr.Local != local {
		return uuid.Nil, tracking.ErrNotFound
	}
	return w.user, nil
}
func (w *world) FollowUpUsers(context.Context) ([]uuid.UUID, error) { return []uuid.UUID{w.user}, nil }
func (w *world) Applications(context.Context, uuid.UUID) ([]tracking.Application, error) {
	return slices.Clone(w.apps), nil
}
func (w *world) SilentApplications(_ context.Context, _ uuid.UUID, before time.Time) (out []uuid.UUID, _ error) {
	for _, a := range w.apps {
		if !slices.ContainsFunc(w.mails, func(r tracking.Record) bool {
			return r.Application != nil && *r.Application == a.ID && (!r.At.Before(before) || r.Kind == tracking.CategoryFollowUp)
		}) {
			out = append(out, a.ID)
		}
	}
	return out, nil
}
func (w *world) AddMessage(_ context.Context, r tracking.Record) (bool, error) {
	w.mails = append(w.mails, r)
	return true, nil
}
func (w *world) UpdateMessage(_ context.Context, r tracking.Record) error {
	i := w.find(r.ID)
	if i < 0 {
		return tracking.ErrNotFound
	}
	w.mails[i] = r
	return nil
}
func (w *world) DeleteMessage(_ context.Context, _, id uuid.UUID) error {
	w.mails = slices.DeleteFunc(w.mails, func(r tracking.Record) bool { return r.ID == id })
	return nil
}
func (w *world) Message(_ context.Context, u, id uuid.UUID) (tracking.Record, error) {
	if i := w.find(id); i >= 0 && w.mails[i].UserID == u {
		return w.mails[i], nil
	}
	return tracking.Record{}, tracking.ErrNotFound
}
func (w *world) MessageOwner(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
	if w.find(id) < 0 {
		return uuid.Nil, tracking.ErrNotFound
	}
	return w.user, nil
}
func (w *world) Known(_ context.Context, _ uuid.UUID, hash []byte, but uuid.UUID) (bool, error) {
	return hash != nil && slices.ContainsFunc(w.mails, func(r tracking.Record) bool { return string(r.Hash) == string(hash) && r.ID != but }), nil
}
func (w *world) ByHash(_ context.Context, _ uuid.UUID, hashes [][]byte) (tracking.Record, error) {
	for _, r := range w.mails {
		if r.Application != nil && slices.ContainsFunc(hashes, func(h []byte) bool { return h != nil && string(h) == string(r.Hash) }) {
			return r, nil
		}
	}
	return tracking.Record{}, tracking.ErrNotFound
}
func (w *world) list(f func(tracking.Record) bool) (out []tracking.Record) {
	for _, r := range w.mails {
		if f(r) {
			out = append(out, r)
		}
	}
	return out
}
func (w *world) Thread(_ context.Context, _, app uuid.UUID) ([]tracking.Record, error) {
	return w.list(func(r tracking.Record) bool {
		return r.Application != nil && *r.Application == app && r.Read && r.Folder == "inbox"
	}), nil
}
func (w *world) Messages(context.Context, uuid.UUID, int) ([]tracking.Record, error) {
	return w.list(func(r tracking.Record) bool { return r.Read }), nil
}
func (w *world) OpenMessages(context.Context, uuid.UUID, int) ([]tracking.Record, error) {
	return w.list(func(r tracking.Record) bool {
		return r.Read && !r.Out && r.Folder == tracking.FolderInbox && (r.Application == nil && r.Kind != tracking.CategoryOther && r.Kind != tracking.CategoryCode || r.Application != nil && r.Unsure)
	}), nil
}
func (w *world) CountOpen(ctx context.Context, u uuid.UUID) (int, error) {
	l, err := w.OpenMessages(ctx, u, 0)
	return len(l), err
}
func refs(l []tracking.Record) (out []tracking.Ref) {
	for _, r := range l {
		out = append(out, tracking.Ref{UserID: r.UserID, ID: r.ID, Read: r.Read, At: r.At})
	}
	return out
}
func (w *world) WaitingCodes(context.Context) ([]tracking.Ref, error) {
	return refs(w.list(func(r tracking.Record) bool { return r.CodeWaits })), nil
}
func (w *world) Undone(_ context.Context, before time.Time) ([]tracking.Ref, error) {
	return refs(w.list(func(r tracking.Record) bool {
		return r.CreatedAt.Before(before) && (r.Delivery == "pending" || !r.Read)
	})), nil
}
func (w *world) OldFiles(_ context.Context, before time.Time) ([]tracking.Ref, error) {
	return refs(w.list(func(r tracking.Record) bool { return r.HasFile && r.CreatedAt.Before(before) })), nil
}
func (w *world) CountSent(_ context.Context, _ uuid.UUID, since time.Time) (int, error) {
	return len(w.list(func(r tracking.Record) bool { return r.Out && r.CreatedAt.After(since) })), nil
}
func (w *world) UserFiles(context.Context, uuid.UUID) (out []uuid.UUID, _ error) {
	for _, r := range w.mails {
		if r.HasFile {
			out = append(out, r.ID)
		}
	}
	return out, nil
}

func (w *world) SealPassword(_ context.Context, _ uuid.UUID, p string) ([]byte, error) {
	return []byte(p), nil
}
func (w *world) OpenPassword(_ context.Context, _ uuid.UUID, b []byte) (string, error) {
	return string(b), nil
}
func (w *world) SealMail(_ context.Context, _, id uuid.UUID, c tracking.Content) ([]byte, error) {
	w.content[id] = c
	return []byte("sealed"), nil
}
func (w *world) OpenMail(_ context.Context, _, id uuid.UUID, _ []byte) (tracking.Content, error) {
	return w.content[id], nil
}

func (w *world) Put(_ context.Context, _ uuid.UUID, k string, b []byte) error {
	w.files[k] = b
	return nil
}
func (w *world) Get(_ context.Context, _ uuid.UUID, k string) ([]byte, error) {
	if b, ok := w.files[k]; ok {
		return b, nil
	}
	return nil, errors.New("no file")
}
func (w *world) Delete(_ context.Context, _ uuid.UUID, k string) error {
	delete(w.files, k)
	return nil
}

func (w *world) Deliver(_ context.Context, from, to string, raw []byte) error {
	if w.fail != nil {
		return w.fail
	}
	w.sent = append(w.sent, sent{from, to, string(raw)})
	return nil
}

func (w *world) state(app uuid.UUID) *string {
	return &w.apps[slices.IndexFunc(w.apps, func(a tracking.Application) bool { return a.ID == app })].State
}
func (w *world) Move(_ context.Context, _, app uuid.UUID, to string, _ bool, _ uuid.UUID) (string, bool, error) {
	s := w.state(app)
	before := *s
	*s = to
	return before, before != to, nil
}
func (w *world) Restore(_ context.Context, _, app uuid.UUID, from, to string) error {
	if s := w.state(app); *s == from {
		*s = to
		return nil
	}
	return tracking.ErrUndone
}
func (w *world) Withdraw(_ context.Context, _, app uuid.UUID) error {
	*w.state(app) = "withdrawn"
	return nil
}
func (w *world) SetInterview(_ context.Context, _, app uuid.UUID, at time.Time) error {
	w.at[app] = at
	return nil
}

func (w *world) Person(context.Context, uuid.UUID) (tracking.Person, error) {
	return tracking.Person{Name: "Max Müstermann", Email: "max@private.example"}, nil
}
func (w *world) MailCame(_ context.Context, _ uuid.UUID, m tracking.Message) error {
	w.news = append(w.news, m)
	return nil
}
func (w *world) Read(ctx context.Context, u, id uuid.UUID) error {
	w.jobs = append(w.jobs, func() error { return w.svc.Read(ctx, u, id) })
	return nil
}
func (w *world) Send(ctx context.Context, u, id uuid.UUID) error {
	w.jobs = append(w.jobs, func() error { return w.svc.Send(ctx, u, id) })
	return nil
}

func (w *world) FetchNewMessages(context.Context, tracking.MailboxAccount, string) ([]tracking.Mail, uint32, uint32, error) {
	return w.inBox, 9, 1, nil
}
func (w *world) TestConnection(context.Context, tracking.MailboxAccount, string) error { return nil }

// work runs what is queued; it returns the errors of the jobs.
func (w *world) work() (err error) {
	for len(w.jobs) > 0 {
		j := w.jobs[0]
		w.jobs = w.jobs[1:]
		err = errors.Join(err, j())
	}
	return err
}

var good = mail.Auth{SPF: "pass", DKIM: "pass", DMARC: "pass", Aligned: true}

func (w *world) address() string {
	w.t.Helper()
	a, _, err := w.svc.Address(w.t.Context(), w.user)
	if err != nil {
		w.t.Fatal(err)
	}
	return a
}

// arrive lets a mail come in and be worked on, and returns its record.
func (w *world) arrive(to, from string, auth mail.Auth, subject, head, text string) tracking.Record {
	w.t.Helper()
	ctx := w.t.Context()
	target, err := w.svc.Recipient(ctx, to)
	if err != nil {
		w.t.Fatal(err)
	}
	raw := "From: " + from + "\r\nTo: " + to + "\r\nSubject: " + subject + "\r\nMessage-ID: <" + uuid.NewString() + "@test.example>\r\n" + head +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" + text + "\r\n"
	if err := w.svc.Receive(ctx, target, "bounce@sender.example", auth, []byte(raw)); err != nil {
		w.t.Fatal(err)
	}
	id := w.mails[len(w.mails)-1].ID
	if err := w.work(); err != nil {
		w.t.Fatal(err)
	}
	if i := w.find(id); i >= 0 {
		return w.mails[i]
	}
	return tracking.Record{}
}

const invitation = "Hallo Herr Mustermann,\r\n\r\ngern laden wir Sie zu einem Gespräch ein: Dienstag, 12.01.2027 um 10:00 Uhr oder Mittwoch, 13.01.2027 um 14:00 Uhr.\r\n\r\nJana Muster\r\nKieselstein Systems AG"

func TestAddressLooksLikeTheUser(t *testing.T) {
	w := newWorld(t)
	a := w.address()
	if !strings.HasPrefix(a, "max.muestermann.") || !strings.HasSuffix(a, "@post.example") || len(a) != len("max.muestermann.abcd@post.example") {
		t.Errorf("address = %s", a)
	}
	if b := w.address(); a != b {
		t.Errorf("a second address: %s", b)
	}
	if _, err := w.svc.Recipient(t.Context(), "r-abc@post.example"); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("a made up reply address: %v", err)
	}
	if _, err := w.svc.Recipient(t.Context(), strings.Replace(a, "post.example", "other.example", 1)); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("another domain: %v", err)
	}
}

func TestInvitationFromArrivalToAppointment(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	app := w.apps[0].ID
	r := w.arrive(w.address(), "Jana Muster <jana.muster@kieselstein.example>", good, "Einladung zum Gespräch", "", invitation)
	if r.Kind != tracking.CategoryInvitation || r.Application == nil || *r.Application != app || len(r.Slots) != 2 || *w.state(app) != "interview" {
		t.Fatalf("read as %+v, application %s", r, *w.state(app))
	}
	if len(w.news) != 1 || w.news[0].Kind != tracking.CategoryInvitation {
		t.Errorf("notified %+v", w.news)
	}
	if len(w.sent) != 1 || w.sent[0].to != "max@private.example" || !strings.HasPrefix(w.sent[0].from, "b-") ||
		!strings.Contains(w.sent[0].raw, "via getafjob") || strings.Contains(w.sent[0].raw, "From: \"Jana Muster\" <jana") {
		t.Fatalf("forwarded %+v", w.sent)
	}

	// Undo, and the user says it after all.
	if err := w.svc.Undo(ctx, w.user, r.ID); err != nil || *w.state(app) != "submitted" {
		t.Fatalf("undo: %v, %s", err, *w.state(app))
	}
	if err := w.svc.Undo(ctx, w.user, r.ID); !errors.Is(err, tracking.ErrUndone) {
		t.Errorf("undo twice: %v", err)
	}
	if err := w.svc.SetKind(ctx, w.user, r.ID, tracking.CategoryInvitation); err != nil || *w.state(app) != "interview" {
		t.Fatalf("said by the user: %v, %s", err, *w.state(app))
	}

	text, err := w.svc.Draft(ctx, w.user, r.ID, tracking.DraftAccept, r.Slots[:1])
	if err != nil || !strings.Contains(text, "Dienstag, 12.01.2027") || !strings.Contains(text, "Guten Tag,") || !strings.Contains(text, "Max Müstermann") {
		t.Fatalf("draft %q, %v", text, err)
	}
	if err := w.svc.Accept(ctx, w.user, r.ID, r.Slots[0], text); err != nil {
		t.Fatal(err)
	}
	if err := w.work(); err != nil {
		t.Fatal(err)
	}
	out := w.sent[1]
	if out.to != "jana.muster@kieselstein.example" || !strings.Contains(out.raw, "In-Reply-To: <") || !strings.Contains(out.raw, w.address()) ||
		strings.Contains(out.raw, "private.example") {
		t.Errorf("answer %+v", out)
	}
	if !w.at[app].Equal(r.Slots[0]) {
		t.Errorf("interview at %v", w.at[app])
	}
	ics, err := w.svc.Calendar(ctx, w.user, r.ID)
	if err != nil || !strings.Contains(string(ics), "DTSTART:20270112T100000Z") || !strings.Contains(string(ics), "Kieselstein Systems AG") {
		t.Errorf("calendar %s, %v", ics, err)
	}
	if list, err := w.svc.Thread(ctx, w.user, app); err != nil || len(list) != 2 || !list[1].Out || list[1].Delivery != tracking.DeliverySent {
		t.Errorf("thread %+v, %v", list, err)
	}

	// The company answers in the thread from an address that names nobody.
	answered := w.mails[len(w.mails)-1]
	id := w.content[answered.ID].MessageID
	r = w.arrive(w.address(), "HR <hr@holding.example>", good, "Re: Einladung", "In-Reply-To: <"+id+">\r\n", "Vielen Dank, bis dann!")
	if r.Application == nil || *r.Application != app {
		t.Errorf("not found by its thread: %+v", r)
	}
}

func TestNobodyElseChangesAnApplication(t *testing.T) {
	w := newWorld(t)
	app := w.apps[0].ID
	const no = "Sehr geehrter Herr Mustermann,\r\n\r\nleider müssen wir Ihnen absagen. Wir wünschen Ihnen viel Erfolg bei der weiteren Suche.\r\n\r\nKieselstein Systems AG"
	r := w.arrive(w.address(), "Kieselstein Systems AG <hr@kieselstein.example>", mail.Auth{SPF: "none", DKIM: "none", DMARC: "none"}, "Ihre Bewerbung", "", no)
	if r.Kind != tracking.CategoryRejection || !r.Unsure || *w.state(app) != "submitted" || len(w.sent) != 1 {
		t.Errorf("an unproven sender: %+v, application %s, %d forwarded", r, *w.state(app), len(w.sent))
	}
	r = w.arrive(w.address(), "Kieselstein Systems AG <hr@kieselstein.example>", mail.Auth{SPF: "fail", DKIM: "fail", DMARC: "fail", Policy: "reject"}, "Ihre Bewerbung", "", no)
	if r.Folder != tracking.FolderSpam || *w.state(app) != "submitted" || len(w.sent) != 1 {
		t.Errorf("a forged sender: %+v, %d forwarded", r, len(w.sent))
	}
	if err := w.svc.SetKind(t.Context(), w.user, w.mails[0].ID, tracking.CategoryRejection); err != nil || *w.state(app) != "rejected" {
		t.Errorf("confirmed by the user: %v, %s", err, *w.state(app))
	}
}

func TestBelongsTo(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	r := w.arrive(w.address(), "Kim Example <kim@agency.example>", good, "Einladung", "", strings.ReplaceAll(invitation, "Kieselstein Systems AG", "Personalberatung"))
	if r.Application != nil || !r.Read {
		t.Fatalf("assigned: %+v", r)
	}
	if list, err := w.svc.Open(ctx, w.user); err != nil || len(list) != 1 || !list[0].Open() {
		t.Fatalf("open = %+v, %v", list, err)
	}
	if err := w.svc.Assign(ctx, w.user, r.ID, w.apps[1].ID); err != nil || w.apps[1].State != "interview" {
		t.Fatalf("assign: %v, %s", err, w.apps[1].State)
	}
	if err := w.svc.Assign(ctx, w.user, r.ID, w.apps[0].ID); err != nil || w.apps[1].State != "submitted" || w.apps[0].State != "interview" {
		t.Errorf("moved to another one: %v, %s, %s", err, w.apps[1].State, w.apps[0].State)
	}
	if err := w.svc.Assign(ctx, w.user, r.ID, uuid.New()); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("an unknown application: %v", err)
	}
	if err := w.svc.Assign(ctx, w.user, r.ID, uuid.Nil); err != nil || w.apps[0].State != "submitted" {
		t.Errorf("to none: %v, %s", err, w.apps[0].State)
	}
	if list, _ := w.svc.Open(ctx, w.user); len(list) != 0 {
		t.Errorf("still open: %+v", list)
	}
}

type runs struct {
	code, link string
	refuse     bool
}

func (r *runs) DeliverCode(_ context.Context, _, _ uuid.UUID, code string) error {
	if r.refuse {
		return errors.New("nothing waits")
	}
	r.code = code
	return nil
}

func (r *runs) DeliverLink(_ context.Context, _, _ uuid.UUID, link string) error {
	r.link = link
	return nil
}

func TestCodeReachesTheForm(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	w.apps[1].State, w.apps[1].UpdatedAt = "needs_input", w.now.Add(-time.Minute)
	const text = "Your verification code is 482913. It expires in 10 minutes."
	w.arrive(w.address(), "Tidal Metrics <no-reply@hire.lever.co>", good, "Your code", "", text)
	r := &runs{refuse: true}
	if n, err := w.svc.DeliverCodes(ctx, r); n != 0 || err != nil {
		t.Fatalf("nothing waits yet: %d, %v", n, err)
	}
	r.refuse = false
	if n, err := w.svc.DeliverCodes(ctx, r); n != 1 || err != nil || r.code != "482913" {
		t.Fatalf("delivered %d, %q, %v", n, r.code, err)
	}
	if c := w.content[w.mails[0].ID]; c.Code != "" || w.mails[0].CodeWaits {
		t.Errorf("the code is still kept: %+v", c)
	}
	r.code = ""
	w.arrive(w.address(), "Tidal Metrics <no-reply@hire.lever.co>", good, "Your code", "", text)
	w.now = w.now.Add(time.Hour)
	r.refuse = true
	if _, err := w.svc.DeliverCodes(ctx, r); err != nil || w.mails[1].CodeWaits {
		t.Errorf("an old code still waits: %v", err)
	}
}

func TestAnswerFromTheUsersMailProgram(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	w.arrive(w.address(), "Jana Muster <jana.muster@kieselstein.example>", good, "Frage", "", "Hallo Max, ab wann kannst du bei Kieselstein Systems AG anfangen?")
	_, reply, ok := strings.Cut(w.sent[0].raw, "<r-")
	if !ok {
		t.Fatalf("no reply address in %s", w.sent[0].raw)
	}
	reply, _, _ = strings.Cut("r-"+reply, ">")
	r := w.arrive(reply, "Somebody <evil@other.example>", good, "Re: Frage", "", "Ich ziehe zurück")
	if r.Folder != tracking.FolderSpam || len(w.sent) != 1 {
		t.Fatalf("somebody else used the reply address: %+v", r)
	}
	r = w.arrive(reply, "Max <max@private.example>", mail.Auth{SPF: "fail"}, "Re: Frage", "", "Ich ziehe zurück")
	if r.Folder != tracking.FolderSpam || len(w.sent) != 1 {
		t.Fatalf("a forged user: %+v", r)
	}
	r = w.arrive(reply, "Max <max@private.example>", good, "Re: Frage", "X-Originating-IP: 192.0.2.7\r\n", "Ab dem 1. März.")
	if !r.Out || r.Delivery != tracking.DeliverySent || r.Application == nil || len(w.sent) != 2 {
		t.Fatalf("answer: %+v", r)
	}
	if out := w.sent[1]; out.to != "jana.muster@kieselstein.example" || !strings.Contains(out.raw, "Ab dem 1. M") ||
		strings.Contains(out.raw, "private.example") || strings.Contains(out.raw, "192.0.2.7") {
		t.Errorf("the company got %+v", out)
	}
	// The company's server refuses it later.
	target, err := w.svc.Recipient(ctx, w.sent[1].from)
	if err != nil || !target.Bounce {
		t.Fatalf("bounce address: %+v, %v", target, err)
	}
	w.arrive(w.sent[1].from, "Mail System <mailer-daemon@mx.example>", good, "Undelivered", "", "User unknown")
	if got, _ := w.svc.Thread(ctx, w.user, w.apps[0].ID); got[len(got)-1].Delivery != tracking.DeliveryFailed {
		t.Errorf("a mail that came back: %+v", got[len(got)-1])
	}
}

func TestNoMailIsLost(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	w.fail = errors.New("connection refused")
	target, _ := w.svc.Recipient(ctx, w.address())
	raw := []byte("From: a@b.example\r\nSubject: Hi\r\n\r\nHello\r\n")
	if err := w.svc.Receive(ctx, target, "a@b.example", good, raw); err != nil {
		t.Fatal(err)
	}
	if err := w.work(); err == nil {
		t.Fatal("the mail server is down, the job must fail and be tried again")
	}
	id := w.mails[0].ID
	w.fail, w.now = nil, w.now.Add(time.Hour)
	if err := errors.Join(w.svc.Sweep(ctx), w.work()); err != nil || len(w.sent) != 1 || w.mails[0].Delivery != tracking.DeliverySent {
		t.Fatalf("second try: %v, %+v", err, w.mails[0])
	}
	w.now = w.now.AddDate(0, 0, tracking.FileDays+1)
	if err := w.svc.Sweep(ctx); err != nil || len(w.files) != 0 || w.mails[0].HasFile || w.content[id].Text == "" {
		t.Errorf("after 30 days: %v, %d files, %+v", err, len(w.files), w.mails[0])
	}
}

func TestOwnMailboxKeepsOnlyApplications(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	if err := w.svc.SaveMailbox(ctx, w.user, "imap.example.org", 0, true, "max", "secret", true); err != nil {
		t.Fatal(err)
	}
	w.apps[1].State, w.apps[1].UpdatedAt = "needs_input", w.now
	for i, m := range []mail.Parsed{
		{MessageID: "1", From: "service@bank.example", FromName: "Bank", Subject: "Your code", Text: "Your security code is 551122."},
		{MessageID: "2", From: "erika@friends.example", FromName: "Erika", Subject: "Freitag", Text: "Wollen wir am Freitag um 18 Uhr essen gehen?"},
		{MessageID: "3", From: "hr@kieselstein.example", FromName: "Kieselstein Systems AG", Subject: "Ihre Bewerbung", Text: "Vielen Dank, Ihre Bewerbung ist bei uns eingegangen."},
		{MessageID: "3", From: "hr@kieselstein.example", FromName: "Kieselstein Systems AG", Subject: "Ihre Bewerbung", Text: "Vielen Dank, Ihre Bewerbung ist bei uns eingegangen."},
	} {
		w.inBox = append(w.inBox, tracking.Mail{Parsed: m, UID: uint32(i + 1)})
	}
	// The same company said no two years ago; this application is new.
	w.apps[0].CreatedAt = w.now.Add(-time.Hour)
	w.inBox = append(w.inBox, tracking.Mail{UID: 9, Parsed: mail.Parsed{MessageID: "4", From: "hr@kieselstein.example", FromName: "Kieselstein Systems AG",
		Subject: "Ihre Bewerbung", Date: w.now.AddDate(-2, 0, 0), Text: "Leider müssen wir Ihnen absagen. Wir wünschen Ihnen viel Erfolg bei der weiteren Suche."}})
	n, err := w.svc.CheckMailbox(ctx, w.user)
	if err != nil || n != 1 || len(w.mails) != 1 || w.apps[0].State != "confirmed" || w.box.LastUID != 9 {
		t.Fatalf("took %d, %v, mails %+v, application %s", n, err, w.mails, w.apps[0].State)
	}
	if len(w.sent) != 0 {
		t.Error("a mail of the user's own mailbox was sent on")
	}
}

func TestLimitsWhatAUserWrites(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	w.arrive(w.address(), "Jana Muster <jana.muster@kieselstein.example>", good, "Frage", "", "Hallo Max, ab wann kannst du bei Kieselstein Systems AG anfangen?")
	for range 50 {
		if err := w.svc.Reply(ctx, w.user, w.apps[0].ID, "Hallo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.svc.Reply(ctx, w.user, w.apps[0].ID, "Hallo"); !errors.Is(err, tracking.ErrTooMany) {
		t.Errorf("mail 51: %v", err)
	}
	if err := w.svc.Reply(ctx, w.user, w.apps[1].ID, "Hallo"); !errors.Is(err, tracking.ErrNoAnswer) {
		t.Errorf("a company that never wrote: %v", err)
	}
}

func TestFollowUp(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	w.arrive(w.address(), "Jana Muster <jana.muster@kieselstein.example>", good, "Ihre Bewerbung", "", "Vielen Dank für Ihre Bewerbung bei der Kieselstein Systems AG, sie ist bei uns eingegangen.")
	if l, err := w.svc.FollowUps(ctx, w.user); err != nil || len(l) != 0 {
		t.Fatalf("too early: %+v, %v", l, err)
	}
	w.now = w.now.AddDate(0, 0, tracking.SilentDays+1)
	l, err := w.svc.FollowUps(ctx, w.user)
	if err != nil || len(l) != 1 || !strings.Contains(l[0].Text, "Senior DevOps Engineer beworben") {
		t.Fatalf("after two weeks: %+v, %v", l, err)
	}
	if n, err := w.svc.AutoFollowUps(ctx); err != nil || n != 1 {
		t.Fatalf("by itself: %d, %v", n, err)
	}
	if l, err := w.svc.FollowUps(ctx, w.user); err != nil || len(l) != 0 {
		t.Errorf("a second one: %+v, %v", l, err)
	}
}
