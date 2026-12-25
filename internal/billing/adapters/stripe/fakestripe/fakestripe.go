// Package fakestripe is a small stand-in for Stripe: the calls the client makes, a payment page and signed webhook
// calls, all in memory. Tests and the development stack use it, so nothing ever calls Stripe itself.
package fakestripe

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/1xxn/getafjob/internal/billing/adapters/stripe"
)

type price struct {
	ID, Lookup string
	Amount     int
	Plan       string
}

type sub struct {
	ID, Customer, Status string
	Price                string // price ID
	Metadata             map[string]string
	Start, From, To      time.Time
	Ending               bool
	Item                 string
}

type session struct {
	ID, Customer, Price, Success, Cancel, Status, Sub string
	Metadata                                          map[string]string
	Expires                                           time.Time
}

type invoice struct {
	ID, Customer, Sub, Status, Intent string
	Cents                             int
	Created                           time.Time
}

// Refund is money paid back.
type Refund struct {
	Intent string
	Cents  int
}

// Server is the stand-in. Deliver gets every webhook call with its signature header; it runs outside the lock.
type Server struct {
	Key, Secret string
	// Public is the address of this server as a browser reaches it, for the links to its pages.
	Public  string
	Now     func() time.Time
	Deliver func(payload []byte, signature string)

	mu        sync.Mutex
	offset    time.Duration
	declines  map[string]bool // customers whose card is declined
	customers map[string]url.Values
	prices    []*price
	subs      map[string]*sub
	sessions  map[string]*session
	portals   map[string]string // where the portal leads back to, by customer
	invoices  []*invoice
	refunds   []Refund
	once      map[string][]byte // answers by idempotency key
	pending   [][]byte
}

// New returns an empty account.
func New(key, secret, public string) *Server {
	return &Server{Key: key, Secret: secret, Public: strings.TrimRight(public, "/"), Now: time.Now, declines: map[string]bool{},
		customers: map[string]url.Values{}, subs: map[string]*sub{}, sessions: map[string]*session{}, portals: map[string]string{}, once: map[string][]byte{}}
}

func id(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func (s *Server) now() time.Time { return s.Now().Add(s.offset).Truncate(time.Second) }

// Refunds are the refunds so far.
func (s *Server) Refunds() []Refund {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.refunds)
}

// Decline makes the cards of every customer fail or work again.
func (s *Server) Decline(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.customers {
		s.declines[c] = on
	}
}

// Advance moves the clock on and renews, charges or ends what is due.
func (s *Server) Advance(d time.Duration) {
	s.mu.Lock()
	s.offset += d
	now := s.now()
	for _, x := range s.subs {
		for x.Status == "active" && !x.To.After(now) {
			if x.Ending {
				x.Status = "canceled"
				s.event("customer.subscription.deleted", s.subJSON(x))
				break
			}
			x.From, x.To = x.To, x.To.AddDate(0, 1, 0)
			s.charge(x, s.price(x.Price).Amount)
		}
	}
	s.mu.Unlock()
	s.flush()
}

// Retry charges the open bills again, as Stripe does for a while.
func (s *Server) Retry() {
	s.mu.Lock()
	for _, i := range s.invoices {
		if x := s.subs[i.Sub]; i.Status == "open" && x != nil && x.Status == "past_due" && !s.declines[i.Customer] {
			i.Status, x.Status = "paid", "active"
			s.event("invoice.paid", s.invoiceJSON(i))
		}
	}
	s.mu.Unlock()
	s.flush()
}

// Replay sends the last webhook call again.
func (s *Server) Replay(payload []byte) { s.send(payload) }

func (s *Server) price(id string) *price {
	for _, p := range s.prices {
		if p.ID == id {
			return p
		}
	}
	return &price{}
}

func (s *Server) charge(x *sub, cents int) bool {
	i := &invoice{ID: id("in"), Customer: x.Customer, Sub: x.ID, Status: "paid", Intent: id("pi"), Cents: cents, Created: s.now()}
	s.invoices = append([]*invoice{i}, s.invoices...)
	if s.declines[x.Customer] {
		i.Status, x.Status = "open", "past_due"
		s.event("invoice.payment_failed", s.invoiceJSON(i))
		return false
	}
	s.event("invoice.paid", s.invoiceJSON(i))
	return true
}

func (s *Server) subJSON(x *sub) map[string]any {
	p := s.price(x.Price)
	return map[string]any{"object": "subscription", "id": x.ID, "customer": x.Customer, "status": x.Status, "metadata": x.Metadata,
		"start_date": x.Start.Unix(), "current_period_start": x.From.Unix(), "current_period_end": x.To.Unix(), "cancel_at_period_end": x.Ending,
		"items": map[string]any{"data": []any{map[string]any{"id": x.Item, "price": map[string]any{"id": p.ID, "unit_amount": p.Amount,
			"metadata": map[string]string{"plan": p.Plan}}}}}}
}

func (s *Server) invoiceJSON(i *invoice) map[string]any {
	paid := 0
	if i.Status == "paid" {
		paid = i.Cents
	}
	return map[string]any{"object": "invoice", "id": i.ID, "number": "TEST-" + strings.ToUpper(i.ID[len(i.ID)-6:]), "customer": i.Customer,
		"subscription": i.Sub, "status": i.Status, "amount_due": i.Cents, "amount_paid": paid, "created": i.Created.Unix(), "payment_intent": i.Intent,
		"invoice_pdf": s.Public + "/invoice/" + i.ID}
}

func (s *Server) sessionJSON(x *session) map[string]any {
	return map[string]any{"object": "checkout.session", "id": x.ID, "url": s.Public + "/pay/" + x.ID, "status": x.Status,
		"customer": x.Customer, "subscription": x.Sub}
}

// event queues a webhook call; flush delivers after the lock is free.
func (s *Server) event(kind string, object map[string]any) {
	b, _ := json.Marshal(map[string]any{"id": id("evt"), "type": kind, "data": map[string]any{"object": object}})
	s.pending = append(s.pending, b)
}

func (s *Server) flush() {
	s.mu.Lock()
	list := s.pending
	s.pending = nil
	s.mu.Unlock()
	for _, b := range list {
		s.send(b)
	}
}

func (s *Server) send(payload []byte) {
	if s.Deliver == nil {
		return
	}
	s.mu.Lock()
	stamp := strconv.FormatInt(s.now().Unix(), 10)
	s.mu.Unlock()
	s.Deliver(payload, "t="+stamp+",v1="+hex.EncodeToString(stripe.Sign(s.Secret, stamp, payload)))
}

// ServeHTTP answers the API, the pages and the switches under /test/.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/v1/") {
		s.api(w, r)
	} else {
		s.pages(w, r)
	}
	s.flush()
}

func fail(w http.ResponseWriter, status int, kind, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": kind, "code": code, "message": "made up"}})
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+s.Key {
		fail(w, http.StatusUnauthorized, "invalid_request_error", "")
		return
	}
	_ = r.ParseForm()
	key := r.Header.Get("Idempotency-Key")
	if b, ok := s.once[key]; ok && key != "" {
		_, _ = w.Write(b)
		return
	}
	out, status, code := s.answer(r)
	if status != http.StatusOK {
		fail(w, status, map[bool]string{true: "card_error", false: "invalid_request_error"}[status == http.StatusPaymentRequired], code)
		return
	}
	b, _ := json.Marshal(out)
	if key != "" {
		s.once[key] = b
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (s *Server) answer(r *http.Request) (out any, status int, code string) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/"), "/"), "/")
	f, post := r.Form, r.Method == http.MethodPost
	const ok = http.StatusOK
	missing := func() (any, int, string) { return nil, http.StatusNotFound, "resource_missing" }
	switch route := parts[0]; {
	case route == "customers" && post:
		c := id("cus")
		s.customers[c] = f
		return map[string]any{"id": c}, ok, ""
	case route == "prices" && !post:
		list := []any{}
		for _, p := range s.prices {
			if p.Lookup == f.Get("lookup_keys[]") {
				list = append(list, map[string]any{"id": p.ID})
			}
		}
		return map[string]any{"data": list}, ok, ""
	case route == "prices":
		n, _ := strconv.Atoi(f.Get("unit_amount"))
		p := &price{ID: id("price"), Lookup: f.Get("lookup_key"), Amount: n, Plan: f.Get("metadata[plan]")}
		s.prices = append(s.prices, p)
		return map[string]any{"id": p.ID}, ok, ""
	case route == "checkout" && len(parts) == 2:
		x := &session{ID: id("cs"), Customer: f.Get("customer"), Price: f.Get("line_items[0][price]"), Success: f.Get("success_url"),
			Cancel: f.Get("cancel_url"), Status: "open", Metadata: metadata(f, "subscription_data[metadata]"), Expires: s.now().Add(time.Hour)}
		if s.customers[x.Customer] == nil || s.price(x.Price).ID == "" {
			return missing()
		}
		s.sessions[x.ID] = x
		return s.sessionJSON(x), ok, ""
	case route == "checkout":
		x := s.sessions[parts[2]]
		if x == nil {
			return missing()
		}
		if len(parts) == 4 {
			if x.Status != "open" {
				return nil, http.StatusBadRequest, "session_not_open"
			}
			x.Status = "expired"
		}
		return s.sessionJSON(x), ok, ""
	case route == "subscriptions" && len(parts) == 2:
		x := s.subs[parts[1]]
		if x == nil || (r.Method != http.MethodGet && x.Status == "canceled") {
			return missing()
		}
		return s.changeSub(r, x)
	case route == "invoices" && len(parts) == 2 && parts[1] == "upcoming":
		x := s.subs[f.Get("subscription")]
		if x == nil {
			return missing()
		}
		return map[string]any{"amount_due": s.difference(x, f.Get("subscription_items[0][price]"), f.Get("subscription_proration_date"))}, ok, ""
	case route == "invoices":
		list := []any{}
		for _, i := range s.invoices {
			if i.Customer == f.Get("customer") {
				list = append(list, s.invoiceJSON(i))
			}
		}
		return map[string]any{"data": list}, ok, ""
	case route == "refunds" && post:
		n, _ := strconv.Atoi(f.Get("amount"))
		s.refunds = append(s.refunds, Refund{Intent: f.Get("payment_intent"), Cents: n})
		return map[string]any{"id": id("re")}, ok, ""
	case route == "billing_portal" && post:
		s.portals[f.Get("customer")] = f.Get("return_url")
		return map[string]any{"url": s.Public + "/portal?customer=" + url.QueryEscape(f.Get("customer"))}, ok, ""
	}
	return missing()
}

// difference is what the rest of the period costs more at another price.
func (s *Server) difference(x *sub, priceID, date string) int {
	at, _ := strconv.ParseInt(date, 10, 64)
	left, total := x.To.Unix()-at, x.To.Unix()-x.From.Unix()
	return int(int64(s.price(priceID).Amount-s.price(x.Price).Amount) * left / total)
}

func (s *Server) changeSub(r *http.Request, x *sub) (out any, status int, code string) {
	f := r.Form
	switch r.Method {
	case http.MethodDelete:
		x.Status = "canceled"
		s.event("customer.subscription.deleted", s.subJSON(x))
	case http.MethodPost:
		if v := f.Get("cancel_at_period_end"); v != "" {
			x.Ending = v == "true"
		}
		if p := f.Get("items[0][price]"); p != "" {
			due := 0
			if f.Get("proration_behavior") == "always_invoice" {
				if due = s.difference(x, p, f.Get("proration_date")); due > 0 && s.declines[x.Customer] {
					return nil, http.StatusPaymentRequired, "card_declined"
				}
			}
			x.Price = p
			for k, v := range metadata(f, "metadata") {
				x.Metadata[k] = v
			}
			if due > 0 {
				s.charge(x, due)
			}
		}
		s.event("customer.subscription.updated", s.subJSON(x))
	}
	return s.subJSON(x), http.StatusOK, ""
}

func metadata(f url.Values, prefix string) map[string]string {
	out := map[string]string{}
	for k, v := range f {
		if name, ok := strings.CutPrefix(k, prefix+"["); ok && len(v) > 0 {
			out[strings.TrimSuffix(name, "]")] = v[0]
		}
	}
	return out
}

// Pay completes a payment page the way a person would and returns where the browser goes; false: the card failed.
func (s *Server) Pay(sessionID string) (next string, ok bool) {
	s.mu.Lock()
	x := s.sessions[sessionID]
	if x == nil || x.Status != "open" || s.declines[x.Customer] {
		s.mu.Unlock()
		return "", false
	}
	now := s.now()
	y := &sub{ID: id("sub"), Customer: x.Customer, Status: "active", Price: x.Price, Metadata: x.Metadata, Start: now, From: now,
		To: now.AddDate(0, 1, 0), Item: id("si")}
	s.subs[y.ID] = y
	s.charge(y, s.price(y.Price).Amount)
	x.Status, x.Sub = "complete", y.ID
	s.event("checkout.session.completed", s.sessionJSON(x))
	s.mu.Unlock()
	s.flush()
	return x.Success, true
}

func (s *Server) pages(w http.ResponseWriter, r *http.Request) {
	name, arg, _ := strings.Cut(strings.Trim(r.URL.Path, "/"), "/")
	switch name {
	case "pay":
		s.mu.Lock()
		x := s.sessions[arg]
		s.mu.Unlock()
		if x == nil {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost {
			if next, ok := s.Pay(arg); ok {
				http.Redirect(w, r, next, http.StatusSeeOther)
				return
			}
			page(w, "Payment failed", `<p><a href="`+html.EscapeString(x.Cancel)+`">Back to the shop</a></p>`)
			return
		}
		page(w, "Pay", fmt.Sprintf(`<p>%d.%02d EUR a month. Nothing is charged, this is a stand-in for Stripe.</p><form method="post"><button>Pay</button></form><p><a href="%s">Back</a></p>`,
			s.price(x.Price).Amount/100, s.price(x.Price).Amount%100, html.EscapeString(x.Cancel)))
	case "portal":
		c := r.URL.Query().Get("customer")
		s.mu.Lock()
		back := s.portals[c]
		s.mu.Unlock()
		if r.Method == http.MethodPost {
			s.mu.Lock()
			s.declines[c] = r.FormValue("card") == "bad"
			s.mu.Unlock()
			s.Retry()
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		page(w, "Payment method", `<form method="post"><button name="card" value="good">A card that works</button> <button name="card" value="bad">A card that is declined</button></form>`)
	case "invoice":
		page(w, "Invoice "+arg, "<p>A stand-in for the PDF.</p>")
	case "test":
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		switch arg {
		case "advance":
			s.Advance(time.Duration(days) * 24 * time.Hour)
		case "decline":
			s.Decline(r.URL.Query().Get("on") != "0")
		case "retry":
			s.Retry()
		}
		page(w, "Done", "")
	default:
		http.NotFound(w, r)
	}
}

func page(w http.ResponseWriter, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><meta name="viewport" content="width=device-width"><title>%s</title><body style="font-family:system-ui;max-width:32rem;margin:4rem auto;padding:0 1rem"><h1>%s</h1>%s`,
		html.EscapeString(title), html.EscapeString(title), body)
}
