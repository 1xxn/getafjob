package views

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// PublicData is what every page for visitors needs.
type PublicData struct {
	SignUp string // closed, waitlist or open
	Legal  legal.Facts
	Base   string          // the public address of the instance
	Path   string          // of the page
	Lang   string          // asked for in the address; empty: none
	User   bool            // signed in
	Jobs   int             // open jobs, for the start page; 0: not shown
	Try    bool            // visitors can upload a CV
	Ask    *AskData        // they can write to support
	Offers []billing.Offer // plans for sale, the free one first
}

func (d PublicData) waitlist() bool { return d.SignUp == "waitlist" }

// signUpKey picks the wording for sign-up or waitlist.
func (d PublicData) signUpKey(key string) string {
	if d.waitlist() {
		return "signup.waitlist." + key
	}
	return "signup.open." + key
}

// open reports whether visitors can do something here at all.
func (d PublicData) open() bool { return d.SignUp == "open" || d.waitlist() }

// link is the full address of the page in a language; empty: the one the browser asks for.
func (d PublicData) link(lang string) string {
	s := strings.TrimRight(d.Base, "/") + d.Path
	if lang != "" {
		s += "?lang=" + url.QueryEscape(lang)
	}
	return s
}

func (d PublicData) asset(p string) string { return strings.TrimRight(d.Base, "/") + Asset(p) }

// PageMeta describes a public page. Index lets search engines list it.
type PageMeta struct {
	Title, Description string
	Index              bool
	Forward            string // the browser goes on there by itself
	Script             bool
	Help               bool // with the search and the conversation of js/help.js
}

// otherLanguage is the language the visitor can switch to.
func otherLanguage(ctx context.Context) string {
	if Locale(ctx) == "de" {
		return "en"
	}
	return "de"
}

func ogLocale(ctx context.Context) string {
	if Locale(ctx) == "de" {
		return "de_DE"
	}
	return "en_US"
}

// SocialPicture is the picture a link to the start page is shown with.
func SocialPicture(l i18n.Locale) string { return "social-" + string(l) + ".png" }

// paragraphs splits a catalog text at blank lines.
func paragraphs(s string) []string { return strings.Split(s, "\n\n") }

func (d PublicData) offers() []billing.Offer {
	if !d.Legal.Billing {
		return nil
	}
	return d.Offers
}

func price(ctx context.Context, cents int) string { return i18n.Euro(Locale(ctx), cents) }

// start is where the start page takes who has read it to the end.
func (d PublicData) start() templ.SafeURL {
	if d.Try {
		return "#cv"
	}
	return "#email"
}

// questions are the ones the start page answers; what the instance does not have it does not talk about.
func (d PublicData) questions() []string {
	q := []string{"where", "review", "companies", "ai", "stop"}
	if d.Legal.Billing {
		q = append([]string{"count"}, append(q, "cancel")...)
	}
	return q
}

// answer is the text to a question.
func (d PublicData) answer(ctx context.Context, q string) string {
	if q == "ai" && d.Legal.Model {
		return T(ctx, "public.faq.ai.a_model")
	}
	return T(ctx, "public.faq."+q+".a")
}

// structured describes the service, its plans and the answers for search engines (schema.org).
func (d PublicData) structured(ctx context.Context) string {
	app := map[string]any{"@type": "WebApplication", "name": "getafjob", "url": d.link(""), "description": T(ctx, "public.description"),
		"applicationCategory": "BusinessApplication", "operatingSystem": "Web", "inLanguage": []string{"en", "de"},
		"provider": map[string]any{"@type": "Organization", "name": d.Legal.Operator.Name, "email": d.Legal.Operator.Email}}
	var offers []any
	for _, o := range d.offers() {
		offers = append(offers, map[string]any{"@type": "Offer", "name": o.Name, "price": plainPrice(o.PriceCents), "priceCurrency": "EUR", "url": d.Base + "/plans"})
	}
	if offers != nil {
		app["offers"] = offers
	}
	var faq []any
	for _, q := range d.questions() {
		faq = append(faq, map[string]any{"@type": "Question", "name": T(ctx, "public.faq."+q+".q"),
			"acceptedAnswer": map[string]any{"@type": "Answer", "text": d.answer(ctx, q)}})
	}
	b, err := json.Marshal(map[string]any{"@context": "https://schema.org", "@graph": []any{app, map[string]any{"@type": "FAQPage", "mainEntity": faq}}})
	if err != nil {
		return "{}"
	}
	return string(b) // json escapes <, > and &, so it cannot leave the element
}

// PreviewData is the page with the jobs that fit a visitor's CV.
type PreviewData struct {
	PublicData
	Name, Titles, Place string
	Years, Fits         int
	Skills              []string
	Remote              bool
	Examples            []PreviewJob
	Until               string
	Email, Problem      string // of the sign-up below
	Google              bool
}

// PreviewJob is one of the examples.
type PreviewJob struct {
	Title, Company, Where string
	Skills                []string
}

// SignUpData is the form for an account.
type SignUpData struct {
	PublicData
	Email, Problem string
	Google         bool
	CV             bool // a CV waits to come along
}

func plainPrice(cents int) string { return i18n.Decimal(cents) }

// Number writes a number with separators.
func Number(ctx context.Context, n int) string { return i18n.Number(Locale(ctx), n) }

func legalDate(ctx context.Context) string {
	t, err := time.Parse(time.DateOnly, legal.Version)
	if err != nil {
		return legal.Version
	}
	return i18n.Date(Locale(ctx), t)
}

// taxKey says whether VAT is in the prices: who runs a small business charges none, and nothing is said about it.
func taxKey(d PublicData) string {
	if d.Legal.Tax {
		return "billing.tax"
	}
	return "billing.final"
}

// about sums up the CV: years and main skills.
func (d PreviewData) about(ctx context.Context) string {
	var parts []string
	if d.Titles != "" {
		parts = append(parts, strings.Split(d.Titles, ",")[0])
	}
	if d.Years > 0 {
		parts = append(parts, T(ctx, "preview.years", "n", d.Years))
	}
	if len(d.Skills) > 0 {
		parts = append(parts, T(ctx, "preview.skills", "list", strings.Join(d.Skills, ", ")))
	}
	return strings.Join(parts, ", ")
}

func (j PreviewJob) where() string {
	if j.Where == "" {
		return ""
	}
	return ", " + j.Where
}

// PlanData is the page of the user's own plan.
type PlanData struct {
	PublicData
	Plan           billing.Plan
	Free           int           // applications a month without a contract
	Next           billing.Offer // the smaller plan that follows; no key: none
	Notice         string
	Bad            bool
	Invoices       []InvoiceRow
	InvoicesFailed bool
}

// InvoiceRow is a bill.
type InvoiceRow struct {
	Number, Date, Amount, URL string
	Paid                      bool
}

// state says in words how the plan goes on.
func (d PlanData) state(ctx context.Context) string {
	p := d.Plan
	date := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return i18n.Date(Locale(ctx), t.In(Zone(ctx)))
	}
	switch p.Status {
	case billing.StatusEnding:
		return T(ctx, "billing.mine.ends", "date", date(p.EndsAt), "n", d.Free)
	case billing.StatusPastDue:
		return T(ctx, "billing.mine.past_due", "date", date(p.GraceUntil))
	case billing.StatusActive:
		if next := d.Next; next.Key != "" {
			return T(ctx, "billing.mine.next", "date", date(p.RenewsAt), "plan", next.Name, "price", price(ctx, next.PriceCents))
		}
		return T(ctx, "billing.mine.renews", "date", date(p.RenewsAt), "price", price(ctx, p.PriceCents))
	}
	return ""
}

// share is the used part of the plan in percent.
func (d PlanData) share() int {
	if d.Plan.PerMonth == 0 {
		return 0
	}
	return min(100, 100*d.Plan.Used/d.Plan.PerMonth)
}

// OrderData is the page an order is placed on. Have is the running plan of someone who changes.
type OrderData struct {
	PublicData
	Offer      billing.Offer
	Have       string
	Today      int    // to pay now, in cents
	From       string // when a smaller plan starts; empty: at once
	At         string // the moment Today was worked out for
	Problem    string
	NeedsCheck bool // the box was not ticked
}

// DeclareData is the page to cancel or to withdraw.
type DeclareData struct {
	PublicData
	Kind                         string // billing.KindCancel or KindWithdraw
	Until                        string // of the signed-in user's contract; empty: a form for anybody
	Due                          bool   // a payment is open, so there is no paid time to wait for
	Name, Email, Contract, Cause string
	Problem                      string
}

// DeclaredData confirms a declaration.
type DeclaredData struct {
	PublicData
	Kind, Received, Name, Email, Contract, Cause string
	Ends, Refund                                 string // empty: not carried out yet
}

func orderTitle(ctx context.Context, d OrderData) string {
	if d.Have != "" {
		return T(ctx, "billing.order.change", "plan", d.Offer.Name)
	}
	return T(ctx, "billing.order.title", "plan", d.Offer.Name)
}

// Day is a day in words, in the instance's time zone.
func Day(ctx context.Context, t time.Time) string { return i18n.Date(Locale(ctx), t.In(Zone(ctx))) }

// Cut shortens a typed value to n characters.
func Cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// LoginWays are the ways into an account besides the link by mail.
type LoginWays struct{ Google, SignUp bool }
