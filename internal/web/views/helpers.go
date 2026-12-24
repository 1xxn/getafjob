package views

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/1xxn/getafjob/internal/web/views/ui"
)

func itoa(n int) string { return strconv.Itoa(n) }

// When formats a time for the reader's locale in the instance time zone, with the zone's abbreviation: for tooltips
// and operator pages. Job seekers read Since or DateTime.
func When(ctx context.Context, t time.Time) string {
	if Locale(ctx) == "de" {
		return t.In(Zone(ctx)).Format("02.01.2006 15:04 MST")
	}
	return t.In(Zone(ctx)).Format("Jan 2, 2006 15:04 MST")
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// Size formats a byte count (KB; MB and GB with one decimal).
func Size(n int) string {
	switch {
	case n >= 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.Itoa(n>>10) + " KB"
	default:
		return strconv.Itoa(n) + " B"
	}
}

func i64(n int64) string { return strconv.FormatInt(n, 10) }

// points shows score points with their sign.
func points(n int) string {
	if n > 0 {
		return "+" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// htmxConfig: only the reviewed extensions, no indicator styles, view transitions on swaps.
const htmxConfig = `extensions:"hx-csp,hx-sse",includeIndicatorCSS:false,transitions:true`

// HX returns htmx attributes as name/value pairs plus the response's hx-nonce; elements without it are inert
// under hx-csp. Use it for every element with hx-* attributes.
func HX(ctx context.Context, kv ...string) templ.Attributes { return ui.HX(ctx, kv...) }

// Amount groups the digits of a whole number for the reader's locale: 90,000 or 90.000.
func Amount(ctx context.Context, digits string) string {
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return digits
	}
	sep := ","
	if Locale(ctx) == "de" {
		sep = "."
	}
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteString(sep)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// DayLabel is a short date for the reader's locale, as the dashboard shows it.
func DayLabel(ctx context.Context, t time.Time) string { return dayLabel(ctx, t) }

// ScoreLabel turns a numeric match score into a plain fit label.
func ScoreLabel(ctx context.Context, score int) string {
	switch {
	case score >= 80:
		return T(ctx, "match.fit.very_good")
	case score >= 60:
		return T(ctx, "match.fit.good")
	default:
		return T(ctx, "match.fit.maybe")
	}
}

// UpperFirst returns s with its first letter in upper case, for reason fragments that start a sentence.
func UpperFirst(s string) string {
	for i, r := range s {
		return strings.ToUpper(string(r)) + s[i+len(string(r)):]
	}
	return s
}

// dayLabel is a short date: 24.11. or Nov 24.
func dayLabel(ctx context.Context, t time.Time) string {
	if Locale(ctx) == "de" {
		return t.In(Zone(ctx)).Format("02.01.")
	}
	return t.In(Zone(ctx)).Format("Jan 2")
}

// Since says when t was for running text: relative within a week ("2 h ago"), then the date ("Nov 23"), with the
// year only when it is not this year. Never a zone (docs/content-style.md).
func Since(ctx context.Context, t time.Time) string {
	if time.Since(t) < 7*24*time.Hour {
		return Ago(ctx, t)
	}
	return Date(ctx, t)
}

// ShortLocation shortens a posting's long list of allowed countries for a job row (#623): "Remote (Afghanistan,
// Albania, ...)" becomes "Remote · 150 countries". The full text goes into the title attribute.
func ShortLocation(ctx context.Context, loc string) string {
	head, list := loc, ""
	if i, j := strings.Index(loc, "("), strings.LastIndex(loc, ")"); i >= 0 && j > i {
		head, list = strings.TrimSpace(loc[:i]), loc[i+1:j]
	} else if strings.Count(loc, ",") >= manyCountries-1 {
		head, list = "", loc
	}
	n := len(strings.Split(list, ","))
	if list == "" || n < manyCountries {
		return loc
	}
	if head == "" {
		return T(ctx, "jobs.countries", "n", n)
	}
	return head + " · " + T(ctx, "jobs.countries", "n", n)
}

// manyCountries is where a list of countries stops being readable in a row.
const manyCountries = 5

// monthsDE are the German month abbreviations (Duden).
var monthsDE = [12]string{"Jan.", "Feb.", "März", "Apr.", "Mai", "Juni", "Juli", "Aug.", "Sept.", "Okt.", "Nov.", "Dez."}

// Date is a short date: 23. Nov. or Nov 23, with the year when it is not this year.
func Date(ctx context.Context, t time.Time) string {
	t = t.In(Zone(ctx))
	thisYear := t.Year() == time.Now().In(Zone(ctx)).Year()
	m := t.Month().String()[:3]
	if Locale(ctx) == "de" {
		m = monthsDE[t.Month()-1]
		if thisYear {
			return strconv.Itoa(t.Day()) + ". " + m
		}
		return strconv.Itoa(t.Day()) + ". " + m + " " + strconv.Itoa(t.Year())
	}
	if thisYear {
		return m + " " + strconv.Itoa(t.Day())
	}
	return m + " " + strconv.Itoa(t.Day()) + ", " + strconv.Itoa(t.Year())
}

// DateTime is a date with the time of day and no zone, for appointments and deadlines: Nov 23, 15:00.
func DateTime(ctx context.Context, t time.Time) string {
	return Date(ctx, t) + ", " + t.In(Zone(ctx)).Format("15:04")
}

// Clock is the time of day for today and the date with it for any other day: 14:00, or Nov 23, 14:00.
func Clock(ctx context.Context, t time.Time) string {
	if d, now := t.In(Zone(ctx)), time.Now().In(Zone(ctx)); d.Year() == now.Year() && d.YearDay() == now.YearDay() {
		return d.Format("15:04")
	}
	return DateTime(ctx, t)
}

// Span is a duration in its largest whole unit: minutes, hours, then days.
func Span(ctx context.Context, d time.Duration) string {
	switch {
	case d < time.Hour:
		return T(ctx, "time.span.min", "n", int(d.Minutes()))
	case d < 48*time.Hour:
		return T(ctx, "time.span.hours", "n", int(d.Hours()))
	default:
		return T(ctx, "time.span.days", "n", int(d.Hours()/24))
	}
}

// Ago says how long ago t was: just now, minutes, hours, then days.
func Ago(ctx context.Context, t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return T(ctx, "time.ago.now")
	case d < time.Hour:
		return T(ctx, "time.ago.min", "n", int(d.Minutes()))
	case d < 24*time.Hour:
		return T(ctx, "time.ago.hours", "n", int(d.Hours()))
	default:
		return T(ctx, "jobs.age_days", "days", int(d.Hours()/24))
	}
}
