package app

import (
	"context"
	"crypto/ecdsa"
	"encoding/base64"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/netguard"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/platform/webpush"
)

// RecoverArgs turns applications stuck in submitting into submit_unknown.
type RecoverArgs struct{}

// Kind implements river.JobArgs.
func (RecoverArgs) Kind() string { return "application_recover" }

// InsertOpts places recovery on the apply queue.
func (RecoverArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Apply, MaxAttempts: 3}
}

type recoverWorker struct {
	river.WorkerDefaults[RecoverArgs]
	svc    *application.Service
	logger *slog.Logger
}

func (w *recoverWorker) Work(ctx context.Context, _ *river.Job[RecoverArgs]) error {
	n, err := w.svc.RecoverCrashed(ctx)
	if n > 0 {
		w.logger.WarnContext(ctx, "applications stuck in submitting marked submit_unknown", "count", n)
	}
	return err
}

// HandoffArgs warns before handoff windows close and parks applications whose window closed.
type HandoffArgs struct{}

// Kind implements river.JobArgs.
func (HandoffArgs) Kind() string { return "application_handoffs" }

// InsertOpts places handoff watching on the apply queue.
func (HandoffArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Apply, MaxAttempts: 3}
}

type handoffWorker struct {
	river.WorkerDefaults[HandoffArgs]
	svc      *application.Service
	notifier application.Notifier
	logger   *slog.Logger
}

func (w *handoffWorker) Work(ctx context.Context, _ *river.Job[HandoffArgs]) error {
	warned, parked, err := w.svc.WatchHandoffs(ctx, w.notifier)
	if warned+parked > 0 {
		w.logger.InfoContext(ctx, "handoff windows", "warned", warned, "parked", parked)
	}
	return err
}

type pushNotifier struct{ push *webpush.Notifier }

// pushKey is the key that signs web push messages: the configured one, else one the instance made on its first start,
// so push works without any setup.
func pushKey(ctx context.Context, env *crypto.Envelope, cfg config.Config) (*ecdsa.PrivateKey, error) {
	if cfg.VAPIDKey != "" {
		return webpush.ParsePrivateKey(cfg.VAPIDKey.Reveal())
	}
	b, err := env.SystemSecret(ctx, "vapid", func() ([]byte, error) {
		keys, err := webpush.GenerateKeys()
		if err != nil {
			return nil, err
		}
		return base64.RawURLEncoding.DecodeString(keys.Private)
	})
	if err != nil {
		return nil, err
	}
	return webpush.ParsePrivateKey(base64.RawURLEncoding.EncodeToString(b))
}

func newPushNotifier(ctx context.Context, pool *pgxpool.Pool, env *crypto.Envelope, cfg config.Config, logger *slog.Logger) (pushNotifier, string) {
	var pub string
	priv, err := pushKey(ctx, env, cfg)
	if err != nil {
		logger.WarnContext(ctx, "web push off: no signing key", "err", err)
	} else {
		pub = webpush.PublicKeyString(priv)
	}
	var client *webpush.Client
	if priv != nil {
		subject := cfg.VAPIDSubject
		if subject == "" {
			subject = "mailto:" + cfg.MailFrom
		}
		var hc *http.Client
		if cfg.EgressProxy != nil {
			hc = netguard.NewClient(netguard.ClientOptions{Proxy: cfg.EgressProxy, Timeout: 10 * time.Second})
		}
		client = &webpush.Client{VAPIDKey: priv, Subject: subject, HTTPClient: hc}
	}
	return pushNotifier{push: &webpush.Notifier{Store: webpush.NewStore(pool), Client: client, Logger: logger}}, pub
}
