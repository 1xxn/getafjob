package documents

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/prose"
)

// Errors of the service.
var (
	ErrNotFound = errors.New("documents: not found")
	ErrLetter   = errors.New("documents: a letter needs a text of at most 8000 characters in English or German")
)

// Options is what the agent may write for a user. Without TailorCV their own file goes out, without Letters no letter but
// their own.
type Options struct{ TailorCV, Letters bool }

// HTMLDoc is a document as a page; the runner prints it to PDF.
type HTMLDoc struct {
	Name     string   `json:"name"` // of the PDF: "Lebenslauf_Max_Mustermann.pdf"
	Language string   `json:"language"`
	HTML     string   `json:"html"`
	Changes  []Change `json:"changes,omitempty"` // how a CV differs from the profile
}

// Sent is what an application went out with. Of an uploaded file it names the document.
type Sent struct {
	Letter     *Letter   `json:"letter,omitempty"`
	LetterPage *HTMLDoc  `json:"letter_page,omitempty"` // the letter as the file that was offered to the form
	CV         *HTMLDoc  `json:"cv,omitempty"`          // the CV arranged for the job
	CVDocument uuid.UUID `json:"cv_document"`           // or their own file
	CVName     string    `json:"cv_name,omitempty"`
	At         time.Time `json:"-"`
}

// Store keeps options, edits and what was sent per user (row-level security).
type Store interface {
	Options(ctx context.Context, userID uuid.UUID) (Options, error) // zero before the user chose
	SetOptions(ctx context.Context, userID uuid.UUID, o Options) error
	Edits(ctx context.Context, userID uuid.UUID) (map[int64][]byte, error)
	SaveEdit(ctx context.Context, userID uuid.UUID, jobID int64, sealed []byte, at time.Time) error // nil removes it
	Keep(ctx context.Context, userID, appID uuid.UUID, sealed []byte, at time.Time) error
	Sent(ctx context.Context, userID, appID uuid.UUID) ([]byte, time.Time, error) // ErrNotFound
}

// Source reads people and postings from the other modules.
type Source interface {
	Person(ctx context.Context, userID uuid.UUID) (Person, error)
	Posting(ctx context.Context, jobID int64) (Posting, error)
}

// Sealer encrypts with the user's own key.
type Sealer interface {
	Seal(ctx context.Context, userID uuid.UUID, purpose string, plaintext []byte) ([]byte, error)
	Open(ctx context.Context, userID uuid.UUID, purpose string, ciphertext []byte) ([]byte, error)
}

// Service makes the documents of applications.
type Service struct {
	store  Store
	source Source
	sealer Sealer
	now    func() time.Time
}

// NewService returns the service.
func NewService(store Store, source Source, sealer Sealer) *Service {
	return &Service{store: store, source: source, sealer: sealer, now: time.Now}
}

// Options returns what the agent may write.
func (s *Service) Options(ctx context.Context, userID uuid.UUID) (Options, error) {
	return s.store.Options(ctx, userID)
}

// SetOptions changes what the agent may write.
func (s *Service) SetOptions(ctx context.Context, userID uuid.UUID, o Options) error {
	return s.store.SetOptions(ctx, userID, o)
}

// Desk writes for one user, who is loaded once for many jobs. It asks nobody and stores nothing.
type Desk struct {
	Options Options
	userID  uuid.UUID
	who     *known
	edits   map[int64]Letter
	now     time.Time
}

// Desk loads the options and edits of a user for a person the caller has read already.
func (s *Service) Desk(ctx context.Context, userID uuid.UUID, person Person) (*Desk, error) {
	o, err := s.store.Options(ctx, userID)
	if err != nil {
		return nil, err
	}
	edits, err := s.Edits(ctx, userID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	return &Desk{Options: o, userID: userID, who: know(person, now), edits: edits, now: now}, nil
}

// Edits returns the user's own versions of letters by job.
func (s *Service) Edits(ctx context.Context, userID uuid.UUID) (map[int64]Letter, error) {
	sealed, err := s.store.Edits(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]Letter, len(sealed))
	for jobID, b := range sealed {
		var l Letter
		if err := s.open(ctx, userID, editPurpose(jobID), b, &l); err != nil {
			return nil, err
		}
		out[jobID] = l
	}
	return out, nil
}

func (s *Service) desk(ctx context.Context, userID uuid.UUID, jobID int64) (*Desk, Posting, error) {
	posting, err := s.source.Posting(ctx, jobID)
	if err != nil {
		return nil, posting, err
	}
	person, err := s.source.Person(ctx, userID)
	if err != nil {
		return nil, posting, err
	}
	d, err := s.Desk(ctx, userID, person)
	return d, posting, err
}

// Letter is the letter for a job: the user's own version if they changed it, which edited reports.
func (d *Desk) Letter(jobID int64, posting Posting) (l Letter, edited bool) {
	if l, ok := d.edits[jobID]; ok {
		return l, true
	}
	return newDraft(Read(posting), d.who, posting, d.userID.String()+"/"+strconv.FormatInt(jobID, 10), d.now).letter(), false
}

// LetterPage is a letter as a page with the sender on top.
func (d *Desk) LetterPage(l Letter, posting Posting) HTMLDoc {
	return HTMLDoc{Name: fileName(l.Language, "Anschreiben", "Cover_letter", d.who.Person), Language: l.Language, HTML: l.HTML(d.who.Person, posting, d.now)}
}

// CV is the CV arranged for a job.
func (d *Desk) CV(posting Posting) HTMLDoc {
	cv := arrange(Read(posting), d.who, posting, d.now)
	return HTMLDoc{Name: fileName(cv.Language, "Lebenslauf", "CV", d.who.Person), Language: cv.Language, HTML: cv.HTML(), Changes: cv.Changes}
}

func fileName(language, german, english string, p Person) string {
	kind := english
	if language == prose.German {
		kind = german
	}
	return strings.Join(strings.Fields(kind+" "+strings.NewReplacer("/", " ", `\`, " ", ".", " ").Replace(p.name())), "_") + ".pdf"
}

// CV returns the CV of the user arranged for a job, with what was changed.
func (s *Service) CV(ctx context.Context, userID uuid.UUID, jobID int64) (HTMLDoc, error) {
	d, posting, err := s.desk(ctx, userID, jobID)
	if err != nil {
		return HTMLDoc{}, err
	}
	return d.CV(posting), nil
}

// Letter returns the letter for a job; the user's own version wins.
func (s *Service) Letter(ctx context.Context, userID uuid.UUID, jobID int64) (Letter, error) {
	d, posting, err := s.desk(ctx, userID, jobID)
	if err != nil {
		return Letter{}, err
	}
	l, _ := d.Letter(jobID, posting)
	return l, nil
}

// LetterPage returns the letter for a job as a page for printing.
func (s *Service) LetterPage(ctx context.Context, userID uuid.UUID, jobID int64) (HTMLDoc, error) {
	d, posting, err := s.desk(ctx, userID, jobID)
	if err != nil {
		return HTMLDoc{}, err
	}
	l, _ := d.Letter(jobID, posting)
	return d.LetterPage(l, posting), nil
}

// Matching is how a user meets a posting, for the job's page and for getting ready for an interview.
type Matching struct {
	Points []Point
	Open   []string // OpenQuestions the posting leaves open
}

// Match compares a posting with the user.
func (s *Service) Match(ctx context.Context, userID uuid.UUID, jobID int64) (Matching, error) {
	d, posting, err := s.desk(ctx, userID, jobID)
	if err != nil {
		return Matching{}, err
	}
	r := Read(posting)
	return Matching{Points: d.who.match(r), Open: r.Open}, nil
}

const maxLetter = 8000

// SaveLetter keeps the user's version of a letter for a job. ResetLetter goes back to the written one.
func (s *Service) SaveLetter(ctx context.Context, userID uuid.UUID, jobID int64, l Letter) error {
	l.Subject, l.Body = strings.TrimSpace(l.Subject), strings.TrimSpace(strings.ReplaceAll(l.Body, "\r\n", "\n"))
	if l.Body == "" || !utf8.ValidString(l.Subject+l.Body) || utf8.RuneCountInString(l.Subject+l.Body) > maxLetter || l.Language != prose.English && l.Language != prose.German {
		return ErrLetter
	}
	sealed, err := s.seal(ctx, userID, editPurpose(jobID), l)
	if err != nil {
		return err
	}
	return s.store.SaveEdit(ctx, userID, jobID, sealed, s.now())
}

// ResetLetter removes the user's version of a letter.
func (s *Service) ResetLetter(ctx context.Context, userID uuid.UUID, jobID int64) error {
	return s.store.SaveEdit(ctx, userID, jobID, nil, s.now())
}

// Keep stores what an application goes out with; a later run of it replaces that.
func (s *Service) Keep(ctx context.Context, userID, appID uuid.UUID, sent Sent) error {
	sealed, err := s.seal(ctx, userID, sentPurpose(appID), sent)
	if err != nil {
		return err
	}
	return s.store.Keep(ctx, userID, appID, sealed, s.now())
}

// Sent returns what an application went out with (ErrNotFound when no run was handed anything).
func (s *Service) Sent(ctx context.Context, userID, appID uuid.UUID) (Sent, error) {
	sealed, at, err := s.store.Sent(ctx, userID, appID)
	if err != nil {
		return Sent{}, err
	}
	out := Sent{}
	err = s.open(ctx, userID, sentPurpose(appID), sealed, &out)
	out.At = at
	return out, err
}

func editPurpose(jobID int64) string     { return "letter:" + strconv.FormatInt(jobID, 10) }
func sentPurpose(appID uuid.UUID) string { return "sent-documents:" + appID.String() }

func (s *Service) seal(ctx context.Context, userID uuid.UUID, purpose string, v any) ([]byte, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return s.sealer.Seal(ctx, userID, purpose, plain)
}

func (s *Service) open(ctx context.Context, userID uuid.UUID, purpose string, sealed []byte, v any) error {
	plain, err := s.sealer.Open(ctx, userID, purpose, sealed)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}
