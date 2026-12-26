package operator

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Severities of an alert.
const (
	Note   = 1 // when there is time
	Soon   = 2 // today
	Urgent = 3 // now: it also goes out by mail and push, once a day
)

// Codes of the alerts this package finds; the texts are admin.alert.<code> in the catalogs.
const (
	AlertRunner      = "runner_silent"
	AlertQueue       = "queue_stuck"
	AlertGivenUp     = "jobs_given_up"
	AlertNothingSent = "nothing_sent"
	AlertPayment     = "payments_failed"
	AlertWebhook     = "webhooks_stuck"
	AlertDeclared    = "declarations_waiting"
	AlertRefund      = "refund_failed"
	AlertSystem      = "system_failing" // Subject: the application system
	AlertSources     = "sources_failing"
	AlertCrawl       = "crawl_stopped"
	AlertBackup      = "backup_old"
	AlertMail        = "mail_failing"
	AlertErrors      = "errors_new"
	AlertHelp        = "customers_help"
	AlertAccounts    = "accounts_full"
	AlertAbuse       = "sign_up_abuse"
	AlertMaintenance = "maintenance_long"
	AlertHeld        = "sending_held"
)

// Alert is something that needs the operator.
type Alert struct {
	Code     string
	Severity int
	Count    int
	Since    time.Time // zero: not known
	Subject  string    // what it is about, such as the name of a system; empty: none
	Href     string    // where to do something about it
}

// AlertSource finds alerts; other packages add theirs with AddAlerts.
type AlertSource func(ctx context.Context) ([]Alert, error)

// AlertStore reads what the alerts of this package follow from.
type AlertStore interface {
	Alerts(ctx context.Context, now time.Time) ([]Alert, error)
	// Tell marks an alert as sent for a day; false when it was already. Untell takes it back.
	Tell(ctx context.Context, a Alert, day time.Time) (bool, error)
	Untell(ctx context.Context, a Alert, day time.Time) error
	Owners(ctx context.Context) ([]Owner, error)
}

// Owner is somebody who is told when something is urgent.
type Owner struct {
	ID            uuid.UUID
	Email, Locale string
}

// Owners are the owners who can sign in.
func (s *Service) Owners(ctx context.Context) ([]Owner, error) { return s.store.Owners(ctx) }

// AddAlerts adds a source. Call it while wiring, before the first request.
func (s *Service) AddAlerts(src AlertSource) { s.sources = append(s.sources, src) }

// A system fails when it stopped at least failingFrom applications since yesterday, more than it sent.
const failingFrom = 5

// Alerts returns what needs the operator, most urgent first. A source that fails does not hide the others: what was
// found comes with the error.
func (s *Service) Alerts(ctx context.Context) ([]Alert, error) {
	now := s.now()
	out, err := s.store.Alerts(ctx, now)
	errs := []error{err}
	systems, err := s.Systems(ctx, now.AddDate(0, 0, -1), now)
	errs = append(errs, err)
	for _, x := range systems {
		if x.Stopped >= failingFrom && x.Stopped > x.Sent {
			out = append(out, Alert{Code: AlertSystem, Severity: Soon, Count: x.Stopped, Subject: x.Name, Href: "/admin/applications?system=" + url.QueryEscape(x.Name)})
		}
	}
	c, err := s.Settings(ctx)
	errs = append(errs, err)
	if c.SignUp == SignUpOpen && (c.MaxAccounts > 0 || c.SignUpsPerDay > 0) {
		full, err := s.full(ctx, c)
		errs = append(errs, err)
		if full {
			out = append(out, Alert{Code: AlertAccounts, Severity: Soon, Href: "/admin/settings"})
		}
	}
	for _, src := range s.sources {
		more, err := src(ctx)
		out, errs = append(out, more...), append(errs, err)
	}
	slices.SortStableFunc(out, func(a, b Alert) int { return cmp.Or(b.Severity-a.Severity, a.Since.Compare(b.Since)) })
	return out, errors.Join(errs...)
}

// TellUrgent hands the urgent alerts nobody was told of today to send. When that fails they count as not told.
func (s *Service) TellUrgent(ctx context.Context, send func(context.Context, []Alert) error) error {
	list, err := s.Alerts(ctx)
	errs := []error{err}
	day := s.day(s.now())
	var tell []Alert
	for _, a := range list {
		if a.Severity < Urgent {
			continue
		}
		fresh, err := s.store.Tell(ctx, a, day)
		errs = append(errs, err)
		if fresh {
			tell = append(tell, a)
		}
	}
	if len(tell) == 0 {
		return errors.Join(errs...)
	}
	if err := send(ctx, tell); err != nil {
		errs = append(errs, err)
		for _, a := range tell {
			errs = append(errs, s.store.Untell(ctx, a, day))
		}
	}
	return errors.Join(errs...)
}
