package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/support"
)

// labChat is the conversation of the scenes "chat" and "solved", and of the visitor.
var labChat = uuid.MustParse("00000000-0000-4000-8000-00000000c4a7")

// labSupport keeps one conversation in memory; what the pages do not need is not there.
type labSupport struct {
	support.Store
	user uuid.UUID
	now  time.Time
	chat support.Stored
	list []support.Sealed
	here bool
	look time.Time

	wrote []string // what customers wrote and did
}

type labCipher struct{}

func (labCipher) Seal(_ context.Context, _ uuid.UUID, _ string, data []byte) ([]byte, error) {
	return data, nil
}

func (labCipher) Open(_ context.Context, _ uuid.UUID, _ string, sealed []byte) ([]byte, error) {
	return sealed, nil
}

type labSupportFiles struct{}

// labPicture is a gray picture of 320 by 120 pixels.
var labPicture, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAIAAAABCAAAAADRSSBWAAAAC0lEQVR4nGNoaGAAAAMCAQFNXq0sAAAAAElFTkSuQmCC")

func (labSupportFiles) Put(context.Context, uuid.UUID, string, []byte) error { return nil }
func (labSupportFiles) Delete(context.Context, uuid.UUID, string) error      { return nil }
func (labSupportFiles) Get(context.Context, uuid.UUID, string) ([]byte, error) {
	return labPicture, nil
}

func labSupportKey(context.Context) ([]byte, error) { return bytes.Repeat([]byte{1}, 32), nil }

type labPost struct{ to []string }

func (p *labPost) Deliver(_ context.Context, _, to string, _ []byte) error {
	p.to = append(p.to, to)
	return nil
}

func supportOver(store support.Store, now func() time.Time) *support.Service {
	return support.NewService(store, labCipher{}, support.Options{Email: "post@example.org", From: "getafjob@example.org", BaseURL: "https://jobs.example.org", Key: labSupportKey,
		Files: labSupportFiles{}, Transport: &labPost{}, Apps: labReleased{}, Now: now})
}

func labLink() string {
	link, _ := supportOver(nil, nil).VisitorLink(context.Background(), labChat)
	return link
}

func newLabSupport(scene string, l i18n.Locale, user uuid.UUID, now time.Time, apps *labApps) *support.Service {
	return supportOver(newLabSupportStore(scene, l, user, now, apps.byKey("stuck")), time.Now)
}

func newLabSupportStore(scene string, l i18n.Locale, user uuid.UUID, now time.Time, app uuid.UUID) *labSupport {
	s := &labSupport{user: user, now: now, here: scene != "solved"}
	say := func(k support.Kind, ago time.Duration, c support.Content) {
		b, _ := json.Marshal(c)
		s.list = append(s.list, support.Sealed{Message: support.Message{ID: labID(700 + len(s.list)), Kind: k, At: now.Add(-ago)}, Bytes: b})
	}
	s.chat = support.Stored{Conversation: support.Conversation{ID: labChat, Number: 1042, User: user, Locale: l, Topic: support.TopicApplication, Application: app, State: support.WaitsForYou,
		OpenedAt: now.Add(-26 * time.Hour), LastAt: now.Add(-3 * time.Minute), FirstAnswerAt: now.Add(-25 * time.Hour), CustomerReadAt: now.Add(-20 * time.Hour), OperatorReadAt: now.Add(-9 * time.Minute)}}
	switch scene {
	case "chat", "solved":
		s.look = now.Add(21 * time.Hour)
		say(support.FromCustomer, 26*time.Hour, support.Content{Text: pick(l, "The application at Eichenhof stopped twice now. The form seems fine when I open it myself.", "Die Bewerbung bei Eichenhof ist jetzt zweimal stehen geblieben. Wenn ich das Formular selbst öffne, sieht es normal aus."),
			Files: []support.File{{ID: labID(790), Name: "form.png", Mime: "image/png", Size: 90}}})
		say(support.System, 26*time.Hour, support.Content{Code: support.CodeAllowed})
		say(support.System, 25*time.Hour, support.Content{Code: support.CodeLooked})
		say(support.FromOperator, 25*time.Hour, support.Content{Name: "Erika", Text: pick(l, "Hello Max, I had a look. The form wants a file for \"certificates\", and there is none in your documents.\n\nDo you have one? A PDF is enough.", "Hallo Max, ich habe nachgesehen. Das Formular verlangt eine Datei unter \"Zeugnisse\", und bei deinen Unterlagen ist keine.\n\nHast du eins? Ein PDF reicht.")})
		say(support.FromCustomer, 10*time.Minute, support.Content{Text: pick(l, "Yes, here it is.", "Ja, hier ist es."), Files: []support.File{{ID: labID(791), Name: pick(l, "certificate-beispiel-cloud.pdf", "zeugnis-beispiel-cloud.pdf"), Mime: "application/pdf", Size: 90000}}})
		say(support.FromOperator, 3*time.Minute, support.Content{Name: "Erika", Text: pick(l, "Great. Upload it under \"About me\" and choose \"Try again\" here, then it goes through.", "Super. Lade es unter \"Über mich\" hoch und wähl hier \"Noch einmal versuchen\", dann geht sie durch.")})
		if scene == "solved" {
			s.chat.State, s.chat.CustomerReadAt, s.look = support.Done, now, time.Time{}
			say(support.System, time.Minute, support.Content{Code: support.CodeClosed})
		}
	case "none":
		s.chat.User, s.chat.Application, s.chat.Topic = uuid.Nil, uuid.Nil, support.TopicOther
		s.chat.Sealed = []byte(`{"email":"nina@example.org"}`)
		say(support.FromCustomer, 26*time.Hour, support.Content{Text: pick(l, "Does this work for jobs in Austria too?", "Geht das auch für Stellen in Österreich?")})
		say(support.FromOperator, 25*time.Hour, support.Content{Name: "Erika", Text: pick(l, "Yes. Germany, Austria and Switzerland, and remote jobs open to people in Europe.", "Ja. Deutschland, Österreich und die Schweiz, dazu Remote-Stellen, die Menschen in Europa offenstehen.")})
	default:
		s.chat = support.Stored{}
	}
	return s
}

func (s *labSupport) Mine(context.Context, uuid.UUID, int) ([]support.Stored, error) {
	if s.chat.ID == uuid.Nil {
		return nil, nil
	}
	c := s.chat
	if c.State != support.Done {
		c.Unread = 1
	}
	return []support.Stored{c}, nil
}

func (s *labSupport) Unread(context.Context, uuid.UUID) (int, error) {
	if s.chat.State == support.WaitsForYou {
		return 1, nil
	}
	return 0, nil
}

func (s *labSupport) Own(_ context.Context, w support.Who, id uuid.UUID) (support.Stored, error) {
	if w.User == uuid.Nil && s.chat.User != uuid.Nil && id == labChat { // the visitor's view of "solved": not confirmed yet
		c := s.chat
		c.User, c.State, c.Application, c.Sealed = uuid.Nil, support.Unconfirmed, uuid.Nil, []byte(`{"email":"nina@example.org"}`)
		return c, nil
	}
	if id != s.chat.ID || w.User != s.chat.User {
		return support.Stored{}, support.ErrNotFound
	}
	return s.chat, nil
}

func (s *labSupport) Messages(context.Context, support.Who, uuid.UUID) ([]support.Sealed, error) {
	return s.list, nil
}

func (s *labSupport) CustomerRead(context.Context, support.Who, uuid.UUID, time.Time) error {
	return nil
}

func (s *labSupport) LookUntil(context.Context, support.Who, uuid.UUID, time.Time) (time.Time, error) {
	return s.look, nil
}
func (s *labSupport) Here(context.Context, time.Time) (bool, error) { return s.here, nil }
func (s *labSupport) FirstAnswers(context.Context, time.Time) (int, time.Duration, time.Duration, error) {
	return 12, time.Hour, 150 * time.Minute, nil
}

func (s *labSupport) Counts(context.Context, support.Who, []byte, []byte, time.Time) (support.Counts, error) {
	return support.Counts{}, nil
}

func (s *labSupport) Written(context.Context, support.Who, uuid.UUID, time.Time) (int, error) {
	return 0, nil
}

func (s *labSupport) Create(_ context.Context, c support.Stored, m support.Sealed) (int64, error) {
	s.wrote = append(s.wrote, string(c.Topic)+":"+m.Text)
	s.chat, s.list = c, []support.Sealed{m}
	return 1043, nil
}

func (s *labSupport) Write(_ context.Context, _ support.Who, _ uuid.UUID, m support.Sealed) (bool, error) {
	s.wrote = append(s.wrote, string(m.Kind)+":"+m.Text+m.Code)
	s.list = append(s.list, m)
	return true, nil
}

func (s *labSupport) Solve(_ context.Context, _ support.Who, _ uuid.UUID, m support.Sealed, helpful *bool) error {
	s.chat.State, s.chat.Helpful = support.Done, helpful
	s.list = append(s.list, m)
	return nil
}

func (s *labSupport) SetHelpful(_ context.Context, _ support.Who, _ uuid.UUID, helpful bool) error {
	s.chat.Helpful = &helpful
	return nil
}

func (s *labSupport) AllowLook(_ context.Context, _, _ uuid.UUID, _, until time.Time) (bool, error) {
	s.look = until
	return true, nil
}

func (s *labSupport) EndLook(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	s.look = time.Time{}
	return true, nil
}

func (s *labSupport) Tell(context.Context, support.Who, uuid.UUID, bool, string) error { return nil }
func (s *labSupport) Confirm(context.Context, uuid.UUID, time.Time) (bool, error)      { return true, nil }
func (s *labSupport) File(_ context.Context, w support.Who, id uuid.UUID) (uuid.UUID, support.Sealed, error) {
	for _, m := range s.list {
		if bytes.Contains(m.Bytes, []byte(id.String())) && w.User == s.chat.User {
			return s.chat.ID, m, nil
		}
	}
	return uuid.Nil, support.Sealed{}, support.ErrNotFound
}

func (a *labApps) Briefs(_ context.Context, _ uuid.UUID, ids []uuid.UUID) (out []application.Brief, err error) {
	for _, x := range a.list {
		if slices.Contains(ids, x.ID) {
			out = append(out, application.Brief{ID: x.ID, JobID: x.JobID, State: x.State, Title: x.Title, Company: x.Company})
		}
	}
	return out, nil
}

func (s *labSupport) Beat(context.Context, uuid.UUID, time.Time) error { return nil }
