package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/wishes"
)

// What the user says in a sentence, and what the agent looks for in words.

// look is what the agent looks for.
func (s *Server) look(ctx context.Context, u *identity.User, snap profile.Snapshot) (wishes.Look, error) {
	if s.Looks != nil {
		return s.Looks.Look(ctx, u.ID)
	}
	blocked, err := s.blocklist(ctx, u)
	if err != nil {
		return wishes.Look{}, err
	}
	p := snap.Preferences
	l := wishes.Look{Titles: p.Titles, Places: p.Locations, Remote: p.Remote, Regions: p.RemoteRegions, MinSalary: p.MinSalary,
		NotTitles: slices.Concat(p.ExcludeTitles, patterns(blocked, "keyword")), NotCompanies: patterns(blocked, "company")}
	if n, err := strconv.Atoi(snap.Profile.Work.OfficeDays); err == nil {
		l.OfficeDays = &n
	}
	return l, nil
}

// changeWords says one change in a few words, for a chip or a list.
func changeWords(ctx context.Context, c wishes.Change) string {
	value := c.Value
	switch c.Field {
	case wishes.Places:
		value = placeWords(ctx, value)
	case wishes.Regions:
		value = regionWord(ctx, value)
	case wishes.NotKinds:
		value = T(ctx, "kind."+value)
	case wishes.Language:
		value = T(ctx, "language."+value)
	case wishes.Contract:
		value = T(ctx, "statement.contract."+value)
	case wishes.Time:
		value = T(ctx, "statement.working_time."+value)
	case wishes.Paused:
		if c.Op == wishes.Set && !c.At.IsZero() {
			return T(ctx, "wish.paused.until", "when", views.DateTime(ctx, c.At))
		}
	default:
	}
	return T(ctx, "wish."+string(c.Field)+"."+string(c.Op), "value", value, "n", c.N, "amount", views.Amount(ctx, strconv.Itoa(c.N)))
}

// placeWords is a place with its radius in words: "Berlin +50 km" is Berlin and up to 50 km around.
func placeWords(ctx context.Context, p string) string {
	place, km, ok := strings.Cut(p, " +")
	if !ok {
		if code := places.CountryCode(p); code != "" {
			return places.CountryName(code, string(views.Locale(ctx)))
		}
		return p
	}
	return T(ctx, "wish.around", "place", place, "km", strings.TrimSuffix(km, " km"))
}

func changesWords(ctx context.Context, cs []wishes.Change) []string {
	var out []string
	for _, c := range cs {
		out = append(out, changeWords(ctx, c))
	}
	return out
}

func toldView(ctx context.Context, e wishes.Entry) views.Told {
	return views.Told{ID: e.ID.String(), Text: e.Said, Done: changesWords(ctx, e.Done), Already: changesWords(ctx, e.Already), Unknown: e.Unknown, Undone: e.Undone}
}

// tell takes a sentence about what should be different.
func (s *Server) tell(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Wishes == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx, text := r.Context(), posted(r)("text")
	if text == "" {
		s.told(w, r, views.Told{})
		return
	}
	if countRx.MatchString(text) {
		answer, err := s.countWords(ctx, u)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.told(w, r, views.Told{Text: text, Answer: answer})
		return
	}
	e, err := s.Wishes.Tell(ctx, u.ID, text, views.Zone(ctx))
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	t := toldView(ctx, e)
	if len(t.Unknown) > 0 && seatRx.MatchString(text) {
		t.Unknown, t.Answer = nil, T(ctx, "tell.seat")
	}
	s.told(w, r, t)
}

var (
	// countRx is a question about numbers, seatRx a wish about where companies come from.
	countRx = regexp.MustCompile(`(?i)\b(wie ?viele?|wieviele?|how many)\b.*(bewerbung|applicat|einladung|invit|absage|declin|antwort|answer)|\b(wie viel|was) hast du .*(verschickt|gesendet|beworben)`)
	seatRx  = regexp.MustCompile(`(?i)\b(firm\w*|compan\w+|unternehmen|konzerne?n?|arbeitgeber\w*|employers?)\b.*\b(aus|from|based in|mit sitz)\b|\b(amerikanisch|american|chinesisch|chinese|russisch|russian|ausl[äa]ndisch|foreign|indisch|indian|britisch|british|deutsch|german)\w* (firm|compan|unternehm|konzern|arbeitgeb|employer)`)
)

// countWords answers a question about numbers with all of them: which one was meant does not matter then.
func (s *Server) countWords(ctx context.Context, u *identity.User) (string, error) {
	list, err := s.outcomes(ctx, u)
	if err != nil {
		return "", err
	}
	now := time.Now()
	var today, week, invited, declined int
	for _, o := range list {
		if o.Sent.In(views.Zone(ctx)).Format(time.DateOnly) == now.In(views.Zone(ctx)).Format(time.DateOnly) {
			today++
		}
		if inWeek(ctx, o.Sent, weekStart(ctx, now)) {
			week++
		}
		switch at := o.Answered(); {
		case !o.Invited.IsZero():
			invited++
		case !at.IsZero():
			declined++
		}
	}
	return T(ctx, "tell.count", "today", today, "week", week, "all", views.Amount(ctx, strconv.Itoa(len(list))), "invited", invited, "declined", declined), nil
}

// tellUndo takes back what a sentence changed.
func (s *Server) tellUndo(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if u == nil || s.Wishes == nil || err != nil {
		s.notFound(w, r, u)
		return
	}
	switch err := s.Wishes.Undo(r.Context(), u.ID, id); {
	case errors.Is(err, wishes.ErrNotFound):
		s.notFound(w, r, u)
	case err != nil && !errors.Is(err, wishes.ErrUndone):
		s.failed(w, r, u, err)
	default:
		s.told(w, r, views.Told{Undone: true})
	}
}

// told answers with what was understood; without a script the page says so in a toast.
func (s *Server) told(w http.ResponseWriter, r *http.Request, t views.Told) {
	unclear := len(t.Done)+len(t.Already) == 0 && !t.Undone && t.Answer == ""
	if partial(r) {
		d := views.TellData{Reply: &t}
		if unclear {
			d.Text = t.Text // to change the words
		}
		w.Header().Set("HX-Trigger", "getafjob:jobs") // the page around it shows the new plan
		s.render(w, r, http.StatusOK, views.Tell(d))
		return
	}
	key := "flash.told"
	switch {
	case unclear:
		key = "flash.told_failed"
	case t.Undone:
		key = "flash.untold"
	}
	s.flash(w, key)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// searchSentence says in words what the agent looks for.
func searchSentence(ctx context.Context, l wishes.Look) string {
	if len(l.Titles) == 0 {
		return T(ctx, "search.none")
	}
	out := []string{orList(ctx, l.Titles) + "."}
	var places []string
	for _, p := range l.Places {
		places = append(places, placeWords(ctx, p))
	}
	if l.Remote {
		remote := T(ctx, "search.remote")
		if len(l.Regions) > 0 {
			remote = remoteIn(ctx, l.Regions)
		}
		places = append(places, remote)
	}
	if len(places) > 0 {
		out = append(out, views.UpperFirst(orList(ctx, places))+".")
	}
	var more []string
	if l.MinSalary > 0 {
		more = append(more, T(ctx, "search.salary", "n", views.Amount(ctx, strconv.Itoa(l.MinSalary))))
	}
	if l.OfficeDays != nil {
		more = append(more, T(ctx, "search.office", "n", *l.OfficeDays))
	}
	if l.Travel != nil {
		more = append(more, T(ctx, "search.travel", "n", *l.Travel))
	}
	if l.Contract != "" && l.Contract != "either" {
		more = append(more, T(ctx, "search.contract."+l.Contract))
	}
	if l.Time != "" && l.Time != "either" {
		more = append(more, T(ctx, "search.time."+l.Time))
	}
	if l.Strict {
		more = append(more, T(ctx, "search.strict"))
	}
	if len(more) > 0 {
		out = append(out, views.UpperFirst(strings.Join(more, ", "))+".")
	}
	var no []string
	for _, k := range l.NotKinds {
		no = append(no, T(ctx, "kind."+string(k)))
	}
	if no = slices.Concat(no, l.NotTitles, l.NotCompanies); len(no) > 0 {
		if len(no) > 6 {
			no = append(no[:6:6], T(ctx, "search.more", "n", len(no)-6))
		}
		out = append(out, T(ctx, "search.not", "what", views.SentenceList(ctx, no)))
	}
	return strings.Join(out, " ")
}
