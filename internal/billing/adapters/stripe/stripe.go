// Package stripe talks to Stripe over plain HTTPS: payment pages, subscriptions, refunds and webhooks. Prices are made
// at Stripe from the plans in the code the first time someone orders one.
package stripe

import (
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

// price returns Stripe's price for an offer. Its lookup key holds the amount, so a new price in the code makes a new one
// here and running contracts keep theirs.
func (c *Client) price(ctx context.Context, o billing.Offer) (string, error) {
	key := "getafjob_" + o.Key + "_" + strconv.Itoa(o.PriceCents)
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
	} else if err := c.call(ctx, http.MethodPost, "/v1/prices", url.Values{"currency": {"eur"}, "unit_amount": {strconv.Itoa(o.PriceCents)},
		"recurring[interval]": {"month"}, "lookup_key": {key}, "tax_behavior": {"inclusive"}, "metadata[plan]": {o.Key},
		"product_data[name]": {"getafjob " + o.Name}}, "price:"+key, &p); err != nil {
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
	form := url.Values{"mode": {"subscription"}, "customer": {r.CustomerID}, "client_reference_id": {order},
		"line_items[0][price]": {price}, "line_items[0][quantity]": {"1"}, "locale": {string(r.Locale)},
		"success_url": {r.SuccessURL}, "cancel_url": {r.BackURL}, "expires_at": {strconv.FormatInt(c.now().Add(pageTTL).Unix(), 10)},
		"subscription_data[metadata][order]": {order}, "subscription_data[metadata][plan]": {r.Offer.Key},
		"custom_text[submit][message]": {i18n.T(r.Locale, "billing.stripe_note", map[string]any{"price": i18n.Euro(r.Locale, r.Offer.PriceCents)})}}
	if c.TaxRate != "" {
		form.Set("subscription_data[default_tax_rates][0]", c.TaxRate)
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
	}
	err := c.call(ctx, http.MethodGet, "/v1/checkout/sessions/"+url.PathEscape(id), nil, "", &out)
	return billing.Session{ID: out.ID, URL: out.URL, Done: out.Status == "complete", SubscriptionID: out.Subscription}, err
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
	Items    struct {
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

// Subscription reads a contract.
func (c *Client) Subscription(ctx context.Context, id string) (billing.Subscription, error) {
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
			PaymentIntent: x.PaymentIntent, SubscriptionID: x.Subscription, URL: x.PDF})
	}
	return list, nil
}

// Refund pays part of a bill back, once per bill.
func (c *Client) Refund(ctx context.Context, i billing.Invoice, cents int) error {
	if i.PaymentIntent == "" {
		return nil // nothing was charged
	}
	err := c.call(ctx, http.MethodPost, "/v1/refunds", url.Values{"payment_intent": {i.PaymentIntent}, "amount": {strconv.Itoa(cents)},
		"reason": {"requested_by_customer"}}, "refund:"+i.ID, nil)
	if hasCode(err, "charge_already_refunded") {
		return nil
	}
	return err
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
