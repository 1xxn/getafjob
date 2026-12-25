package tracking

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
)

// DraftKind is an answer getafjob can write in a few sentences. The user reads and sends it.
type DraftKind string

// Drafts.
const (
	DraftAccept   DraftKind = "accept"    // yes to one proposed time
	DraftCounter  DraftKind = "counter"   // other times instead
	DraftWithdraw DraftKind = "withdraw"  // the application is taken back
	DraftFollowUp DraftKind = "follow_up" // a question to a silent company
)

// Draft writes an answer to a mail in its language. times are the accepted time or the ones to propose instead.
func (s *Service) Draft(ctx context.Context, userID, id uuid.UUID, k DraftKind, times []time.Time) (string, error) {
	r, err := s.store.Message(ctx, userID, id)
	if err != nil {
		return "", err
	}
	if r.Out || k == DraftAccept && len(times) != 1 || k == DraftCounter && len(times) == 0 || len(times) > 5 {
		return "", ErrInvalid
	}
	c, err := s.cipher.OpenMail(ctx, userID, id, r.Sealed)
	if err != nil {
		return "", err
	}
	p, err := s.o.People.Person(ctx, userID)
	if err != nil {
		return "", err
	}
	title := ""
	if r.Application != nil {
		apps, err := s.store.Applications(ctx, userID)
		if err != nil {
			return "", err
		}
		for _, a := range apps {
			if a.ID == *r.Application {
				title = a.Title
			}
		}
	}
	return draft(k, c, p.Name, title, times, s.o.Zone), nil
}

func draft(k DraftKind, c Content, name, title string, times []time.Time, zone *time.Location) string {
	title = strings.TrimSpace(strings.Join(strings.Fields(genderRx.ReplaceAllString(title, " ")), " "))
	de, du := c.Language == "de", c.Informal
	var when []string
	for _, t := range times {
		when = append(when, clock(t.In(zone), de))
	}
	pick := func(formal, informal, english string) string {
		switch {
		case !de:
			return english
		case du:
			return informal
		default:
			return formal
		}
	}
	job := func(german, english string) string {
		if title == "" {
			return ""
		}
		if de {
			return fmt.Sprintf(german, title)
		}
		return fmt.Sprintf(english, title)
	}
	var body string
	switch k {
	case DraftAccept:
		body = pick("vielen Dank für die Einladung. Der Termin am "+when[0]+" passt mir gut. Ich freue mich auf das Gespräch.",
			"danke für die Einladung! Der Termin am "+when[0]+" passt mir gut. Ich freue mich auf das Gespräch.",
			"thank you for the invitation. "+when[0]+" works well for me. I look forward to talking to you.")
	case DraftCounter:
		list := "\n\n- " + strings.Join(when, "\n- ") + "\n\n"
		body = pick("vielen Dank für die Einladung. Zu den vorgeschlagenen Zeiten kann ich leider nicht. Diese Termine würden mir passen:"+list+"Ist davon etwas für Sie möglich?",
			"danke für die Einladung! Zu den vorgeschlagenen Zeiten kann ich leider nicht. Diese Termine würden mir passen:"+list+"Ist davon etwas für dich möglich?",
			"thank you for the invitation. Unfortunately, I am not available at the proposed times. These would work for me:"+list+"Would one of them suit you?")
	case DraftWithdraw:
		body = pick("vielen Dank für Ihre Zeit. Ich möchte meine Bewerbung"+job(" als %s", "")+" zurückziehen und bitte Sie, sie nicht weiter zu berücksichtigen. Ich wünsche Ihnen viel Erfolg bei der Besetzung der Stelle.",
			"danke für deine Zeit. Ich möchte meine Bewerbung"+job(" als %s", "")+" zurückziehen. Ich wünsche euch viel Erfolg bei der Besetzung der Stelle.",
			"thank you for your time. I would like to withdraw my application"+job("", " for the %s position")+". I wish you every success in filling the role.")
	case DraftFollowUp:
		body = pick("ich habe mich bei Ihnen"+job(" als %s", "")+" beworben und möchte freundlich nach dem Stand fragen. Die Stelle interessiert mich weiterhin sehr. Wenn Sie noch etwas von mir brauchen, schicke ich es gern.",
			"ich habe mich bei euch"+job(" als %s", "")+" beworben und wollte kurz nach dem Stand fragen. Die Stelle interessiert mich weiterhin sehr. Wenn ihr noch etwas von mir braucht, schicke ich es gern.",
			"I applied"+job("", " for the %s position")+" and wanted to ask how things stand. I am still very interested. If you need anything else from me, I am happy to send it.")
	}
	return greet(c, de, du) + "\n\n" + body + "\n\n" + pick("Mit freundlichen Grüßen", "Viele Grüße", "Kind regards") + "\n" + name
}

// greet addresses the sender by first name where the mail does the same, and nobody by a name that may be a company's.
func greet(c Content, de, du bool) string {
	first := ""
	if a, err := mail.ParseAddress(c.From); err == nil {
		// "Jana Muster <jana.muster@...>": a person writes from an address with their own name.
		words := strings.Fields(a.Name)
		if len(words) >= 2 && len(words) <= 3 && strings.Contains(norm(a.Address), norm(words[0])) {
			first = words[0]
		}
	}
	switch {
	case de && du && first != "":
		return "Hallo " + first + ","
	case de && du:
		return "Hallo,"
	case de:
		return "Guten Tag,"
	case first != "":
		return "Hi " + first + ","
	default:
		return "Hello,"
	}
}

var germanDays = [...]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}

// clock writes a time as it stands in a letter. English mails often cross borders, so they name the zone.
func clock(t time.Time, de bool) string {
	if de {
		return germanDays[t.Weekday()] + t.Format(", 02.01.2006, um 15:04") + " Uhr"
	}
	return t.Format("Monday, 2 January 2006 at 15:04 (MST)")
}

// eventLength is how long an interview is in the calendar when the mail does not say it.
const eventLength = time.Hour

// Calendar returns the agreed time of a mail as a calendar file.
func (s *Service) Calendar(ctx context.Context, userID, id uuid.UUID) ([]byte, error) {
	r, err := s.store.Message(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if r.Agreed == nil || r.Application == nil {
		return nil, ErrNotFound
	}
	c, err := s.cipher.OpenMail(ctx, userID, id, r.Sealed)
	if err != nil {
		return nil, err
	}
	apps, err := s.store.Applications(ctx, userID)
	if err != nil {
		return nil, err
	}
	title := c.Subject
	for _, a := range apps {
		if a.ID == *r.Application {
			title = a.Company + ": " + a.Title
		}
	}
	notes := "From: " + c.From
	for _, u := range urlRx.FindAllString(c.Text, 20) {
		if meeting.MatchString(u) {
			notes += "\n" + strings.TrimRight(u, ".,;:!?")
		}
	}
	const utc = "20060102T150405Z"
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//getafjob//mail//EN", "METHOD:PUBLISH", "BEGIN:VEVENT",
		"UID:" + r.ID.String() + "@getafjob", "DTSTAMP:" + s.now().UTC().Format(utc), "DTSTART:" + r.Agreed.UTC().Format(utc),
		"DTEND:" + r.Agreed.Add(eventLength).UTC().Format(utc), "SUMMARY:" + icsText(title), "DESCRIPTION:" + icsText(notes),
		"BEGIN:VALARM", "ACTION:DISPLAY", "DESCRIPTION:" + icsText(title), "TRIGGER:-PT30M", "END:VALARM", "END:VEVENT", "END:VCALENDAR"}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(fold(l) + "\r\n")
	}
	return []byte(b.String()), nil
}

func icsText(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r", "", "\n", `\n`).Replace(s)
}

// fold breaks a line after 73 bytes, never inside a character (RFC 5545).
func fold(l string) string {
	var b strings.Builder
	n := 0
	for _, r := range l {
		if w := len(string(r)); n+w > 73 {
			b.WriteString("\r\n ")
			n = 1
		}
		b.WriteRune(r)
		n += len(string(r))
	}
	return b.String()
}
