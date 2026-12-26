// Package stripe talks to Stripe over plain HTTPS: payment pages, subscriptions, refunds and webhooks. Prices are made
// at Stripe from the plans in the code the first time someone orders one.
package stripe

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

const (
	// API is Stripe's address.
	API = "https://api.stripe.com"
	// version pins the shape of the answers, whatever the account's default is.
	version = "2024-06-20"
	// tolerance is how old a webhook call may be.
	tolerance = 5 * time.Minute
	// pageTTL is how long a payment page stays open; Stripe allows no less than 30 minutes.
	pageTTL   = time.Hour
	maxAnswer = 2 << 20
)

// Client is the gateway to one Stripe account.
type Client struct {
	HTTP    *http.Client
	Base    string // API, or a stand-in for development
	Key     string
	Webhook string // secret that signs the webhook calls
	TaxRate string // ID of an inclusive tax rate for the invoices; empty: none
	AutoTax bool   // Stripe Tax works out the rate from the customer's country instead
	Now     func() time.Time

	mu     sync.Mutex
	prices map[string]string // lookup key to price ID
}

var _ billing.Gateway = (*Client)(nil)

// apiError is Stripe's answer to a call that failed. Its message can hold personal data, so it is left out.
type apiError struct {
	Status     int
	Type, Code string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("stripe: status %d %s %s", e.Status, e.Type, e.Code)
}

func hasCode(err error, codes ...string) bool {
	var e *apiError
	if !errors.As(err, &e) {
		return false
	}
	for _, c := range codes {
		if e.Code == c {
			return true
		}
	}
	return false
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// call sends one request. once makes repeating a changing call harmless.
func (c *Client) call(ctx context.Context, method, path string, form url.Values, once string, out any) error {
	target := strings.TrimRight(c.Base, "/") + path
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(form.Encode())
	} else if len(form) > 0 {
		target += "?" + form.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Stripe-Version", version)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if once != "" {
		req.Header.Set("Idempotency-Key", once)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("stripe: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("stripe: %w", err)
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error struct{ Type, Code string } `json:"error"`
		}
		_ = json.Unmarshal(b, &e) // without a readable body the status has to do
		failed := &apiError{Status: res.StatusCode, Type: e.Error.Type, Code: e.Error.Code}
		if res.StatusCode == http.StatusPaymentRequired {
			return fmt.Errorf("%w: %w", billing.ErrDeclined, failed)
		}
		return failed
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("stripe: unreadable answer")
	}
	return nil
}

type object struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// Customer makes the user's account at Stripe.
func (c *Client) Customer(ctx context.Context, x billing.Contact) (string, error) {
	var out object
	err := c.call(ctx, http.MethodPost, "/v1/customers", url.Values{"email": {x.Email}, "name": {x.Name},
		"metadata[user]": {x.UserID.String()}, "preferred_locales[0]": {string(x.Locale)}}, "customer:"+x.UserID.String(), &out)
	return out.ID, err
}

// UpdateCustomer sets what the invoices show. The country decides on the rate with Stripe Tax.
func (c *Client) UpdateCustomer(ctx context.Context, id string, x billing.Contact) error {
	form := url.Values{"email": {x.Email}, "name": {x.Name}}
	if x.Country != "" {
		form.Set("address[country]", x.Country)
	}
	return c.call(ctx, http.MethodPost, "/v1/customers/"+url.PathEscape(id), form, "", nil)
}

// coupon makes sure Stripe knows a code. Its values never change, so the one that exists is right.
func (c *Client) coupon(ctx context.Context, x billing.Coupon, once bool) (string, error) {
	id := "getafjob_" + x.Code
	form := url.Values{"id": {id}, "percent_off": {strconv.Itoa(x.Percent)}, "duration": {"repeating"}, "duration_in_months": {strconv.Itoa(x.Months)}}
	if once {
		id += "_once"
		form.Set("id", id)
		form.Set("duration", "once")
		form.Del("duration_in_months")
	}
	err := c.call(ctx, http.MethodPost, "/v1/coupons", form, "", nil)
	if hasCode(err, "resource_already_exists") {
		err = nil
	}
	return id, err
}

// price returns Stripe's price for an offer. Its lookup key holds the amount, so a new price in the code makes a new one
// here and running contracts keep theirs.
func (c *Client) price(ctx context.Context, o billing.Offer) (string, error) {
	key := "getafjob_" + o.Key + "_" + strconv.Itoa(o.PriceCents)
	form := url.Values{"currency": {"eur"}, "unit_amount": {strconv.Itoa(o.PriceCents)}, "lookup_key": {key}, "tax_behavior": {"inclusive"},
		"metadata[plan]": {o.Key}, "product_data[name]": {"getafjob " + o.Title(i18n.Default)}}
	if !o.Pass() {
		form.Set("recurring[interval]", "month")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if id := c.prices[key]; id != "" {
		return id, nil
	}
	var list struct {
		Data []object `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/prices", url.Values{"lookup_keys[]": {key}, "active": {"true"}, "limit": {"1"}}, "", &list); err != nil {
		return "", err
	}
	var p object
	if len(list.Data) > 0 {
		p = list.Data[0]
	} else if err := c.call(ctx, http.MethodPost, "/v1/prices", form, "price:"+key, &p); err != nil {
		return "", err
	}
	if c.prices == nil {
		c.prices = map[string]string{}
	}
	c.prices[key] = p.ID
	return p.ID, nil
}

// Checkout opens the payment page for an order.
func (c *Client) Checkout(ctx context.Context, r billing.CheckoutRequest) (billing.Session, error) {
	price, err := c.price(ctx, r.Offer)
	if err != nil {
		return billing.Session{}, err
	}
	order := r.Order.ID.String()
	form := url.Values{"customer": {r.CustomerID}, "client_reference_id": {order},
		"line_items[0][price]": {price}, "line_items[0][quantity]": {"1"}, "locale": {string(r.Locale)},
		"success_url": {r.SuccessURL}, "cancel_url": {r.BackURL}, "expires_at": {strconv.FormatInt(c.now().Add(pageTTL).Unix(), 10)},
		// Card and customer's own word together show which country's tax applies.
		"billing_address_collection": {"required"}, "customer_update[address]": {"auto"}}
	data, rate, note := "subscription_data", "subscription_data[default_tax_rates][0]", "billing.stripe_note"
	if r.Offer.Pass() {
		data, rate, note = "payment_intent_data", "line_items[0][tax_rates][0]", "billing.stripe_note_pass"
		form.Set("mode", "payment")
		form.Set("invoice_creation[enabled]", "true")
		form.Set(data+"[metadata][days]", strconv.Itoa(r.Offer.Days))
	} else {
		form.Set("mode", "subscription")
	}
	form.Set(data+"[metadata][order]", order)
	form.Set(data+"[metadata][plan]", r.Offer.Key)
	form.Set("custom_text[submit][message]", i18n.T(r.Locale, note, map[string]any{"price": i18n.Euro(r.Locale, r.Offer.PriceCents), "days": r.Offer.Days}))
	if r.Coupon.Code != "" {
		id, err := c.coupon(ctx, r.Coupon, r.Offer.Pass())
		if err != nil {
			return billing.Session{}, err
		}
		form.Set("discounts[0][coupon]", id)
	}
	if c.AutoTax {
		form.Set("automatic_tax[enabled]", "true")
	} else if c.TaxRate != "" {
		form.Set(rate, c.TaxRate)
	}
	var out object
	err = c.call(ctx, http.MethodPost, "/v1/checkout/sessions", form, "checkout:"+order, &out)
	return billing.Session{ID: out.ID, URL: out.URL}, err
}

// Session reads a payment page.
func (c *Client) Session(ctx context.Context, id string) (billing.Session, error) {
	var out struct {
		object
		Status       string `json:"status"`
		Subscription string `json:"subscription"`
		Payment      string `json:"payment_intent"`
		Details      struct {
			Address struct {
				Country string `json:"country"`
			} `json:"address"`
		} `json:"customer_details"`
	}
	err := c.call(ctx, http.MethodGet, "/v1/checkout/sessions/"+url.PathEscape(id), nil, "", &out)
	return billing.Session{ID: out.ID, URL: out.URL, Done: out.Status == "complete", SubscriptionID: cmp.Or(out.Subscription, out.Payment),
		Country: out.Details.Address.Country}, err
}

// Expire closes a payment page. One that is paid or closed already gives an error, which the caller logs.
func (c *Client) Expire(ctx context.Context, sessionID string) error {
	return c.call(ctx, http.MethodPost, "/v1/checkout/sessions/"+url.PathEscape(sessionID)+"/expire", nil, "", nil)
}

// subscription is Stripe's object; newer versions keep the period in the item.
type subscription struct {
	ID       string            `json:"id"`
	Customer string            `json:"customer"`
	Status   string            `json:"status"`
	Metadata map[string]string `json:"metadata"`
	Start    int64             `json:"start_date"`
	From     int64             `json:"current_period_start"`
	To       int64             `json:"current_period_end"`
	Ending   bool              `json:"cancel_at_period_end"`
	CancelAt int64             `json:"cancel_at"`
	Discount *struct {
		End    int64 `json:"end"`
		Coupon struct {
			Percent float64 `json:"percent_off"`
		} `json:"coupon"`
	} `json:"discount"`
	Items struct {
		Data []struct {
			ID    string `json:"id"`
			From  int64  `json:"current_period_start"`
			To    int64  `json:"current_period_end"`
			Price struct {
				Amount   int               `json:"unit_amount"`
				Metadata map[string]string `json:"metadata"`
			} `json:"price"`
		} `json:"data"`
	} `json:"items"`
}

func (c *Client) subscription(ctx context.Context, id string) (subscription, error) {
	var x subscription
	if err := c.call(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(id), nil, "", &x); err != nil {
		return x, err
	}
	if len(x.Items.Data) != 1 {
		return x, errors.New("stripe: a subscription without exactly one item")
	}
	return x, nil
}

// states maps Stripe's states to ours. unpaid and paused end the plan: nothing is paid any more.
var states = map[string]string{"active": billing.SubActive, "trialing": billing.SubActive, "past_due": billing.SubPastDue,
	"canceled": billing.SubEnded, "unpaid": billing.SubEnded, "paused": billing.SubEnded, "incomplete": billing.SubIncomplete,
	"incomplete_expired": billing.SubIncomplete}

// payment begins the ID of a payment, which is the ID of a pass.
const payment = "pi_"

// pass reads a pass from its payment. That it ended early is written there, too, so that Stripe stays the one place that
// says what runs.
func (c *Client) pass(ctx context.Context, id string) (billing.Subscription, error) {
	var x struct {
		ID       string            `json:"id"`
		Customer string            `json:"customer"`
		Status   string            `json:"status"`
		Amount   int               `json:"amount_received"`
		Created  int64             `json:"created"`
		Metadata map[string]string `json:"metadata"`
		Charge   struct {
			Created int64 `json:"created"`
		} `json:"latest_charge"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/payment_intents/"+url.PathEscape(id), url.Values{"expand[]": {"latest_charge"}}, "", &x); err != nil {
		return billing.Subscription{}, err
	}
	n, _ := strconv.ParseInt(x.Metadata["days"], 10, 16)
	days := int(n)
	if x.Status != "succeeded" || days <= 0 { // not paid (yet), or a payment for something else
		return billing.Subscription{ID: x.ID, CustomerID: x.Customer, Status: billing.SubIncomplete}, nil
	}
	start := time.Unix(cmp.Or(x.Charge.Created, x.Created), 0)
	s := billing.Subscription{ID: x.ID, CustomerID: x.Customer, Plan: x.Metadata["plan"], PriceCents: x.Amount, Days: days, Status: billing.SubActive,
		StartedAt: start, PeriodStart: start, PeriodEnd: start.AddDate(0, 0, days)}
	s.OrderID, _ = uuid.Parse(x.Metadata["order"])
	s.EndsAt = &s.PeriodEnd
	if x.Metadata["ended"] != "" || !c.now().Before(s.PeriodEnd) {
		s.Status = billing.SubEnded
	}
	return s, nil
}

// Subscription reads a contract.
func (c *Client) Subscription(ctx context.Context, id string) (billing.Subscription, error) {
	if strings.HasPrefix(id, payment) {
		return c.pass(ctx, id)
	}
	x, err := c.subscription(ctx, id)
	if err != nil {
		return billing.Subscription{}, err
	}
	state, ok := states[x.Status]
	if !ok {
		return billing.Subscription{}, errors.New("stripe: unknown subscription state")
	}
	item := x.Items.Data[0]
	if x.From == 0 {
		x.From, x.To = item.From, item.To
	}
	s := billing.Subscription{ID: x.ID, CustomerID: x.Customer, Plan: item.Price.Metadata["plan"], PriceCents: item.Price.Amount,
		Status: state, StartedAt: time.Unix(x.Start, 0), PeriodStart: time.Unix(x.From, 0), PeriodEnd: time.Unix(x.To, 0)}
	if s.Plan == "" {
		s.Plan = x.Metadata["plan"]
	}
	s.OrderID, _ = uuid.Parse(x.Metadata["order"]) // made by hand at Stripe: no order
	if d := x.Discount; d != nil {
		if s.Percent = int(d.Coupon.Percent); d.End > 0 {
			at := time.Unix(d.End, 0)
			s.DiscountUntil = &at
		}
	}
	switch {
	case x.CancelAt > 0:
		at := time.Unix(x.CancelAt, 0)
		s.EndsAt = &at
	case x.Ending:
		s.EndsAt = &s.PeriodEnd
	}
	return s, nil
}

// Quote asks Stripe what changing right now would cost.
func (c *Client) Quote(ctx context.Context, s billing.Subscription, o billing.Offer, at time.Time) (int, error) {
	x, err := c.subscription(ctx, s.ID)
	if err != nil {
		return 0, err
	}
	price, err := c.price(ctx, o)
	if err != nil {
		return 0, err
	}
	var out struct {
		Due int `json:"amount_due"`
	}
	err = c.call(ctx, http.MethodGet, "/v1/invoices/upcoming", url.Values{"customer": {x.Customer}, "subscription": {s.ID},
		"subscription_items[0][id]": {x.Items.Data[0].ID}, "subscription_items[0][price]": {price},
		"subscription_proration_behavior": {"always_invoice"}, "subscription_proration_date": {strconv.FormatInt(at.Unix(), 10)}}, "", &out)
	return out.Due, err
}

// Change moves a contract to another price, charged at once for the rest of the period or from the next one on.
func (c *Client) Change(ctx context.Context, s billing.Subscription, o billing.Offer, order uuid.UUID, at *time.Time) error {
	x, err := c.subscription(ctx, s.ID)
	if err != nil {
		return err
	}
	price, err := c.price(ctx, o)
	if err != nil {
		return err
	}
	form := url.Values{"items[0][id]": {x.Items.Data[0].ID}, "items[0][price]": {price}, "proration_behavior": {"none"},
		"metadata[order]": {order.String()}, "metadata[plan]": {o.Key}}
	if at != nil {
		form.Set("proration_behavior", "always_invoice")
		form.Set("proration_date", strconv.FormatInt(at.Unix(), 10))
		form.Set("payment_behavior", "error_if_incomplete")
	}
	return c.call(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(s.ID), form, "change:"+order.String(), nil)
}

// SetEnding makes a contract end with its period, or go on.
func (c *Client) SetEnding(ctx context.Context, id string, ending bool) error {
	return c.call(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(id),
		url.Values{"cancel_at_period_end": {strconv.FormatBool(ending)}}, "", nil)
}

// End ends a contract at once; one that has ended is fine.
func (c *Client) End(ctx context.Context, id string) error {
	if strings.HasPrefix(id, payment) {
		return c.call(ctx, http.MethodPost, "/v1/payment_intents/"+url.PathEscape(id), url.Values{"metadata[ended]": {strconv.FormatInt(c.now().Unix(), 10)}}, "", nil)
	}
	err := c.call(ctx, http.MethodDelete, "/v1/subscriptions/"+url.PathEscape(id), nil, "", nil)
	if hasCode(err, "resource_missing") {
		return nil
	}
	return err
}

// Invoices lists the bills of a customer, newest first.
func (c *Client) Invoices(ctx context.Context, customerID string, limit int) ([]billing.Invoice, error) {
	var out struct {
		Data []struct {
			ID            string `json:"id"`
			Number        string `json:"number"`
			Status        string `json:"status"`
			Due           int    `json:"amount_due"`
			PaidCents     int    `json:"amount_paid"`
			Created       int64  `json:"created"`
			PaymentIntent string `json:"payment_intent"`
			Subscription  string `json:"subscription"`
			PDF           string `json:"invoice_pdf"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/invoices", url.Values{"customer": {customerID}, "limit": {strconv.Itoa(limit)}}, "", &out); err != nil {
		return nil, err
	}
	list := make([]billing.Invoice, 0, len(out.Data))
	for _, x := range out.Data {
		if x.Status == "draft" || x.Status == "void" {
			continue
		}
		if x.Status == "paid" {
			x.Due = x.PaidCents
		}
		list = append(list, billing.Invoice{ID: x.ID, Number: x.Number, Cents: x.Due, Paid: x.Status == "paid", CreatedAt: time.Unix(x.Created, 0),
			PaymentIntent: x.PaymentIntent, SubscriptionID: cmp.Or(x.Subscription, x.PaymentIntent), URL: x.PDF})
	}
	return list, nil
}

// Refund pays part of a payment back, once per ID. The ID goes along: it finds the refund again when the answer is lost,
// also after the day Stripe remembers the key for.
func (c *Client) Refund(ctx context.Context, r billing.Refund) (string, error) {
	var out object
	err := c.call(ctx, http.MethodPost, "/v1/refunds", url.Values{"payment_intent": {r.Payment}, "amount": {strconv.Itoa(r.Cents)},
		"reason": {"requested_by_customer"}, "metadata[refund]": {r.ID.String()}}, "refund:"+r.ID.String(), &out)
	var no *apiError
	if errors.As(err, &no) && no.Status == http.StatusBadRequest { // less is left than asked for; asking again changes nothing
		return "", fmt.Errorf("%w: %w", billing.ErrRefunded, err)
	}
	return out.ID, err
}

// Refunds lists the refunds of a payment, or all since a time, at most the newest 100.
func (c *Client) Refunds(ctx context.Context, intent string, since time.Time) ([]billing.Refund, error) {
	form := url.Values{"limit": {"100"}, "expand[]": {"data.charge"}}
	if intent != "" {
		form.Set("payment_intent", intent)
	}
	if !since.IsZero() {
		form.Set("created[gte]", strconv.FormatInt(since.Unix(), 10))
	}
	var out struct {
		Data []struct {
			ID       string            `json:"id"`
			Payment  string            `json:"payment_intent"`
			Amount   int               `json:"amount"`
			Status   string            `json:"status"`
			Created  int64             `json:"created"`
			Metadata map[string]string `json:"metadata"`
			Charge   struct {
				Customer string `json:"customer"`
			} `json:"charge"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/refunds", form, "", &out); err != nil {
		return nil, err
	}
	var list []billing.Refund
	for _, x := range out.Data {
		if x.Payment == "" || x.Amount <= 0 {
			continue // not of anything sold here
		}
		r := billing.Refund{ProviderID: x.ID, Payment: x.Payment, Cents: x.Amount, CreatedAt: time.Unix(x.Created, 0), CustomerID: x.Charge.Customer}
		r.ID, _ = uuid.Parse(x.Metadata["refund"]) // made at Stripe: none
		if x.Status == "failed" || x.Status == "canceled" {
			now := c.now()
			r.FailedAt = &now
		}
		list = append(list, r)
	}
	return list, nil
}

// Portal opens Stripe's page to change the payment method.
func (c *Client) Portal(ctx context.Context, customerID, returnURL string, l i18n.Locale) (string, error) {
	var out object
	err := c.call(ctx, http.MethodPost, "/v1/billing_portal/sessions", url.Values{"customer": {customerID}, "return_url": {returnURL},
		"locale": {string(l)}, "flow_data[type]": {"payment_method_update"}}, "", &out)
	return out.URL, err
}

// Event checks the signature of a webhook call (HMAC-SHA256 over time and body) and reads which contract it is about.
func (c *Client) Event(payload []byte, signature string, now time.Time) (billing.Event, error) {
	if !c.signed(payload, signature, now) {
		return billing.Event{}, billing.ErrSignature
	}
	var x struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			Object struct {
				ID           string `json:"id"`
				Object       string `json:"object"`
				Customer     string `json:"customer"`
				Subscription string `json:"subscription"`
				Mode         string `json:"mode"`
				Payment      string `json:"payment_intent"`
				Parent       struct {
					Details struct {
						Subscription string `json:"subscription"`
					} `json:"subscription_details"`
				} `json:"parent"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &x); err != nil || x.ID == "" {
		return billing.Event{}, errors.New("stripe: unreadable webhook call")
	}
	o := x.Data.Object
	e := billing.Event{ID: x.ID, Type: x.Type, CustomerID: o.Customer, SubscriptionID: o.Subscription}
	switch {
	case o.Object == "subscription":
		e.SubscriptionID = o.ID
	case o.Object == "checkout.session" && o.Mode == "payment": // a pass
		e.SubscriptionID = o.Payment
	case o.Object == "refund" || x.Type == "charge.refunded":
		e.SubscriptionID, e.Payment = "", o.Payment
	case e.SubscriptionID == "":
		e.SubscriptionID = o.Parent.Details.Subscription
	}
	return e, nil
}

// signed compares the signatures of the header "t=<unix>,v1=<hex>[,v1=<hex>]" with ours.
func (c *Client) signed(payload []byte, header string, now time.Time) bool {
	var stamp string
	var sums []string
	for _, p := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		switch k {
		case "t":
			stamp = v
		case "v1":
			sums = append(sums, v)
		}
	}
	t, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || c.Webhook == "" || now.Sub(time.Unix(t, 0)).Abs() > tolerance {
		return false
	}
	want := Sign(c.Webhook, stamp, payload)
	for _, s := range sums {
		if got, err := hex.DecodeString(s); err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

// Sign is the signature of a webhook call; the stand-in for Stripe signs with it too.
func Sign(secret, stamp string, payload []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(payload)
	return mac.Sum(nil)
}
