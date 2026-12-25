// Package forms reads application forms from where job systems publish them, with plain requests and no browser. It types
// nothing, signs in nowhere and starts no application.
package forms

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/1xxn/getafjob/internal/foresight"
)

// Fetcher asks each site politely. It reports foresight.ErrRefused for a bot check or too many requests and
// foresight.ErrGone for an address that is not there.
type Fetcher interface {
	GetJSON(ctx context.Context, u string, out any) error
	PostJSON(ctx context.Context, u string, body, out any) error
	GetPage(ctx context.Context, u string) ([]byte, error)
}

// Reader reads the forms of the systems below.
type Reader struct{ fetch Fetcher }

var _ foresight.Reader = Reader{}

// New returns a reader on f.
func New(f Fetcher) Reader { return Reader{fetch: f} }

// errFormat reports an answer that is not the form expected there.
var errFormat = errors.New("forms: not the expected form")

// ref names the form of a job within its system: board and ID, or the address of the page.
type ref struct{ board, id, url string }

// system is a job system with a published form.
type system struct {
	name string
	site string // whose requests are spaced and rested together
	find func(j foresight.Job) (ref, bool)
	read func(ctx context.Context, f Fetcher, r ref) ([]foresight.Field, error)
}

var systems = []system{
	{"greenhouse", "greenhouse.io", findGreenhouse, readGreenhouse},
	{"ashby", "ashbyhq.com", findAshby, readAshby},
	{"lever", "lever.co", findLever, readLever},
	{"personio", "personio", findPersonio, readPersonio},
	{"recruitee", "recruitee.com", findRecruitee, readRecruitee},
	{"workable", "workable.com", findWorkable, readWorkable},
	{"teamtailor", "teamtailor.com", findTeamtailor, readTeamtailor},
	{"onlyfy", "onlyfy.jobs", findOnlyfy, readOnlyfy},
	{"dvinci", "dvinci-hr.com", findDvinci, readDvinci},
	{"rexx", "rexx-systems.com", findRexx, readRexx},
}

// closed are systems whose form no plain request reaches. The others without a reader are found by use: softgarden shows
// its form only in an application it has started, JOIN only after an e-mail address.
var closed = []struct {
	source string
	host   *regexp.Regexp
	state  foresight.State
}{
	{"smartrecruiters", regexp.MustCompile(`(^|\.)smartrecruiters\.com$`), foresight.Blocked},
	{"workday", regexp.MustCompile(`(^|\.)myworkday(jobs|site)\.com$`), foresight.Account},
	{"successfactors", regexp.MustCompile(`(^|\.)(successfactors|sapsf)\.(com|eu)$`), foresight.Account},
	{"icims", regexp.MustCompile(`(^|\.)icims\.com$`), foresight.Account},
	{"taleo", regexp.MustCompile(`(^|\.)taleo\.net$`), foresight.Account},
}

func find(j foresight.Job) (system, ref, bool) {
	for _, s := range systems {
		if r, ok := s.find(j); ok {
			return s, r, true
		}
	}
	return system{}, ref{}, false
}

// Plan implements foresight.Reader.
func (Reader) Plan(j foresight.Job) (string, foresight.State) {
	if s, _, ok := find(j); ok {
		return s.site, ""
	}
	source, _ := origin(j)
	host := address(target(j)).Hostname()
	for _, c := range closed {
		if source == c.source || c.host.MatchString(host) {
			return "", c.state
		}
	}
	return "", foresight.None
}

// Fields implements foresight.Reader.
func (r Reader) Fields(ctx context.Context, j foresight.Job) ([]foresight.Field, error) {
	s, at, ok := find(j)
	if !ok {
		return nil, foresight.ErrNotFound
	}
	return s.read(ctx, r.fetch, at)
}

// origin splits the source of a job ("greenhouse:acme") into system and board.
func origin(j foresight.Job) (system, board string) {
	system, board, _ = strings.Cut(j.Source, ":")
	return strings.ToLower(system), board
}

// target is where the application goes.
func target(j foresight.Job) string {
	if j.ApplyURL != "" {
		return j.ApplyURL
	}
	return j.URL
}

// address parses a web address; anything else is empty.
func address(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return &url.URL{}
	}
	u.Host = strings.ToLower(u.Host)
	return u
}

// addresses are those a job names, the one for the application first.
func addresses(j foresight.Job) []*url.URL { return []*url.URL{address(target(j)), address(j.URL)} }

// parts are the segments of a path.
func parts(u *url.URL) []string {
	return strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
}

// bare is an address without query and fragment, to add a path to.
func bare(u *url.URL) string { return "https://" + u.Host + strings.TrimSuffix(u.EscapedPath(), "/") }

var (
	slugRx   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._%-]{0,99}$`)
	digitsRx = regexp.MustCompile(`^[0-9]{1,20}$`)
	uuidRx   = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)
