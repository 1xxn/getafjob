// Package web serves the server-rendered UI (templ views) of the serve role.
package web

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/assist"
	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/presence"
	"github.com/1xxn/getafjob/internal/platform/webpush"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/wishes"
)

//go:generate go run ./tsbuild

//go:embed static
var staticFiles embed.FS

// TrackingService keeps the access to the user's own mailbox.
type TrackingService interface {
	GetMailbox(ctx context.Context, userID uuid.UUID) (tracking.MailboxAccount, error)
	SaveMailbox(ctx context.Context, userID uuid.UUID, host string, port int, tls bool, username, password string, enabled bool) error
}

// NotificationService manages user notification settings and test alerts.
type NotificationService interface {
	GetPreferences(ctx context.Context, userID uuid.UUID) (notify.Preferences, error)
	SavePreferences(ctx context.Context, prefs notify.Preferences) error
	SendTestNotification(ctx context.Context, userID uuid.UUID) error
	// OffKind says which mails the link in one of them switches off; SwitchOff does it. Both are false for a link
	// that is not ours.
	OffKind(token string) (kind string, ok bool)
	SwitchOff(ctx context.Context, token string) (bool, error)
	Activity(ctx context.Context, userID uuid.UUID, before time.Time, limit int) (notify.Activity, error)
}

// AssistService manages extension pairing and tokens.
type AssistService interface {
	GeneratePairingCode(ctx context.Context, userID uuid.UUID) (string, error)
	ListExtensionTokens(ctx context.Context, userID uuid.UUID) ([]assist.Token, error)
	RevokeExtensionToken(ctx context.Context, id, userID uuid.UUID) error
}

// PortalsService manages portal sessions and accounts for Easy Apply.
type PortalsService interface {
	ListAccounts(ctx context.Context, userID uuid.UUID) ([]portals.AccountView, error)
	SaveCookies(ctx context.Context, userID uuid.UUID, portal string, cookiesJSON []byte, dailyLimit int) error
	Disconnect(ctx context.Context, userID uuid.UUID, portal string) error
	SetDailyLimit(ctx context.Context, userID uuid.UUID, portal string, limit int) error
}

// PrivacyService exports and permanently deletes user data.
type PrivacyService interface {
	Export(ctx context.Context, userID uuid.UUID, w io.Writer) error
	DeleteAccount(ctx context.Context, userID uuid.UUID) error
}

// DiscoveryService manages job URL ingestion, crawl triggers, status, and board additions.
type DiscoveryService interface {
	ImportJob(ctx context.Context, userID uuid.UUID, rawURL string) (urlimport.Import, error)
	Coverage(ctx context.Context, days int) (discovery.Coverage, error)
	TriggerCrawl(ctx context.Context) (queued bool, err error)
	CrawlStatus(ctx context.Context) (urlimport.CrawlStatus, error)
	AddBoard(ctx context.Context, rawURL string) (discovery.Board, error)
}

// Server holds the dependencies of the UI.
type Server struct {
	Identity       *identity.Service
	Profile        *profile.Service
	Documents      *profile.Documents
	Items          *profile.Items
	Stations       *profile.Stations
	Importer       *cvimport.Importer // nil: no CV import
	Jobs           *matching.Listings
	Searches       *matching.SavedSearchService // saved searches of earlier versions, to end their alerts; nil: none
	Discovery      DiscoveryService             // nil: no discovery controls
	Apps           *application.Service
	Tracking       TrackingService
	Notify         NotificationService
	Assist         AssistService
	Portals        PortalsService
	Privacy        PrivacyService
	Shots          Screenshots
	Handoffs       HandoffHub
	Found          FoundAnswers      // what the server answered itself; nil: such values show without their basis
	Events         *events.Hub       // live application changes; nil turns /events off
	Presence       *presence.Tracker // who is in front of the app; nil: nobody asks
	Foresight      Foresight         // looks at forms ahead; this and the parts below may be nil (ports.go)
	Papers         Papers
	Mail           Mail
	SiteAccounts   SiteAccounts
	Wishes         Wishes
	Looks          wishes.Looks
	Features       views.Features     // optional features the operator switched on (ADR 0034)
	TimeZone       *time.Location     // instance time zone of UI times, summaries and quiet hours
	System         SystemService      // nil: the system page shows the build only
	Operator       *operator.Service  // settings, log and figures of the console
	Ops            AdminOps           // nil: no runner, source and queue pages
	Maintenance    MaintenanceService // nil: no maintenance mode
	Public         Public             // pages and sign-up for visitors
	Billing        *billing.Service   // plans; nil or without a provider: none are sold
	Support        *support.Service   // nil or without an operator: nobody to write to
	PushStore      webpush.Store
	VAPIDPublicKey string
	Logger         *slog.Logger
	limiter        *limiter
	uploads        *limiter // CVs of visitors
	declared       *limiter // cancellations and withdrawals without sign-in
	codes          *limiter // tries of coupon codes
	terms          sync.Map // user to the version of the terms they are known to have agreed to
	asks           *limiter // messages of visitors to support
}

// Register adds all UI routes to mux.
func (s *Server) Register(mux *http.ServeMux) {
	s.limiter = newLimiter(rate.Every(6*time.Second), 10)
	sub, _ := fs.Sub(staticFiles, "static")
	if err := views.SetAssets(sub); err != nil && s.Logger != nil {
		s.Logger.Error("static file versions", "err", err)
	}
	static := http.StripPrefix("/static/", http.FileServerFS(sub))
	mux.Handle("GET /static/", staticCache(static))
	mux.Handle("GET /sw.js", cacheFor(time.Hour, http.HandlerFunc(s.serviceWorker)))
	mux.Handle("GET /push/key", http.HandlerFunc(s.vapidPublicKey))
	mux.Handle("POST /push/subscribe", s.limited(s.page(s.pushSubscribe)))
	mux.Handle("DELETE /push/subscribe", s.limited(s.page(s.pushUnsubscribe)))
	mux.Handle("GET /speculation-rules", cacheFor(time.Hour, http.HandlerFunc(speculationRules)))

	s.publicRoutes(mux)
	s.helpRoutes(mux)
	mux.Handle("GET /login", s.page(s.loginForm))
	mux.Handle("POST /login", s.limited(s.page(s.loginSubmit)))
	mux.Handle("GET /login/link/{token}", s.page(s.linkConfirm))
	mux.Handle("POST /login/link/{token}", s.limited(s.page(s.linkSubmit)))
	mux.Handle("GET /invite/{token}", s.page(s.inviteForm))
	mux.Handle("POST /invite/{token}", s.limited(s.page(s.inviteSubmit)))
	mux.Handle("POST /logout", s.page(s.logout))
	mux.Handle("GET /shell/state", s.page(s.shellState))
	mux.Handle("POST /pause", s.page(s.pause))
	mux.Handle("POST /announcements/{id}/close", s.page(s.announcementClose))
	mux.Handle("POST /tell", s.limited(s.page(s.tell)))
	mux.Handle("POST /tell/{id}/undo", s.page(s.tellUndo))
	mux.Handle("POST /later", s.page(s.later))
	mux.Handle("POST /answers", s.page(s.answersSave))
	mux.Handle("GET /round", s.page(s.roundPage))
	mux.Handle("POST /round", s.page(s.roundStep))
	mux.Handle("GET /history", s.page(s.historyPage))
	mux.Handle("GET /results", s.page(s.resultsPage))
	mux.Handle("GET /report", s.page(s.reportPage))
	mux.Handle("GET /jobs", s.page(s.jobsPage))
	mux.Handle("POST /jobs/many", s.page(s.jobsMany))
	mux.Handle("POST /jobs/import", s.limited(s.page(s.importJob)))
	mux.Handle("GET /jobs/{id}", s.page(s.jobPage))
	mux.Handle("POST /jobs/{id}/apply", s.page(s.jobDo(s.jobApply)))
	mux.Handle("POST /jobs/{id}/leave", s.page(s.jobLeave))
	mux.Handle("POST /jobs/{id}/hand", s.page(s.jobHand))
	mux.Handle("POST /jobs/{id}/hide-company", s.page(s.jobDo(s.jobHideCompany)))
	mux.Handle("POST /jobs/{id}/applied", s.page(s.jobDo(s.jobApplied)))
	mux.Handle("POST /jobs/{id}/skills", s.page(s.addJobSkill))
	mux.Handle("POST /jobs/{id}/cv", s.page(s.setJobCV))
	mux.Handle("GET /places", s.page(s.suggestPlaces))
	mux.Handle("GET /applications", s.page(s.applicationsPage))
	mux.Handle("POST /applications/add", s.limited(s.page(s.applicationAdd)))
	mux.Handle("GET /applications/{id}", s.page(s.applicationPage))
	mux.Handle("GET /applications/{id}/cv", s.page(s.appCV))
	mux.Handle("GET /jobs/{id}/cv", s.page(s.jobCV))
	mux.Handle("POST /applications/{id}/letter", s.page(s.appDo(s.appLetter, "flash.saved")))
	mux.Handle("POST /applications/{id}/field", s.page(s.appField))
	mux.Handle("POST /applications/{id}/send", s.page(s.appDo(s.appSend, "flash.apps.sending")))
	mux.Handle("POST /applications/{id}/skip", s.page(s.appDo(s.appSkip, "flash.apps.skipped")))
	mux.Handle("POST /applications/{id}/start", s.page(s.appDo(s.appStart, "flash.jobs.started")))
	mux.Handle("POST /applications/{id}/stop", s.page(s.appDo(s.appStop, "flash.apps.stopped")))
	mux.Handle("POST /applications/{id}/code", s.limited(s.page(s.appDo(s.appCode, "flash.apps.code"))))
	mux.Handle("POST /applications/{id}/resume", s.page(s.appDo(s.appResume, "flash.apps.resumed")))
	mux.Handle("POST /applications/{id}/retry", s.page(s.appDo(s.appRetry, "flash.apps.retry")))
	mux.Handle("POST /applications/{id}/release", s.page(s.appDo(s.appRelease, "flash.apps.retry")))
	mux.Handle("POST /applications/{id}/reconcile", s.page(s.appDo(s.appReconcile, "flash.saved")))
	mux.Handle("POST /applications/{id}/move", s.page(s.appDo(s.appMove, "flash.saved")))
	mux.Handle("POST /mails/{mail}/kind", s.page(s.mailDo(s.mailKind, "flash.saved")))
	mux.Handle("POST /mails/{mail}/assign", s.page(s.mailDo(s.mailAssign, "flash.saved")))
	mux.Handle("POST /mails/{mail}/undo", s.page(s.mailDo(s.mailUndo, "flash.mail.undone")))
	mux.Handle("POST /applications/{id}/counter", s.page(s.appCounter))
	mux.Handle("POST /applications/{id}/reply", s.limited(s.page(s.appDo(s.appWrite(func(m Mail) func(context.Context, uuid.UUID, uuid.UUID, string) error { return m.Reply }), "flash.apps.replied"))))
	mux.Handle("POST /applications/{id}/follow-up", s.limited(s.page(s.appDo(s.appWrite(func(m Mail) func(context.Context, uuid.UUID, uuid.UUID, string) error { return m.SendFollowUp }), "flash.mail.asked"))))
	mux.Handle("POST /applications/{id}/withdraw", s.limited(s.page(s.appDo(s.appWrite(func(m Mail) func(context.Context, uuid.UUID, uuid.UUID, string) error { return m.Withdraw }), "flash.mail.withdrawn"))))
	mux.Handle("POST /applications/{id}/slot", s.limited(s.page(s.appDo(s.appSlot, "flash.apps.agreed"))))
	mux.Handle("POST /applications/{id}/interview", s.page(s.appDo(s.appInterview, "flash.saved")))
	mux.Handle("POST /applications/{id}/notes", s.page(s.appDo(s.appNotes, "flash.saved")))
	mux.Handle("GET /applications/{id}/interview.ics", s.page(s.appCalendar))
	mux.Handle("GET /applications/{id}/screenshots/{checkpoint}", s.page(s.applicationScreenshot))
	mux.Handle("GET /applications/{id}/screen", s.page(s.screenWebSocket))
	mux.Handle("GET /events", s.page(s.eventStream))
	mux.Handle("GET /me", s.page(s.mePage))
	mux.Handle("GET /me/fact/{key}", s.page(s.factPart))
	mux.Handle("POST /me/fact/{key}", s.page(s.factSave))
	mux.Handle("GET /me/skills", s.page(s.skillsPart))
	mux.Handle("POST /me/skills", s.page(s.skillsSave))
	mux.Handle("GET /me/story/{topic}", s.page(s.storyPart))
	mux.Handle("POST /me/story/{topic}", s.page(s.storySave))
	mux.Handle("GET /me/station/{kind}/{id}", s.page(s.stationPart))
	mux.Handle("POST /me/station/{kind}/{id}", s.page(s.stationSave))
	mux.Handle("POST /me/station/{kind}/{id}/{step}", s.page(s.stationStep))
	mux.Handle("POST /answers/{id}", s.page(s.answerSave))
	mux.Handle("POST /answers/{id}/delete", s.page(s.answerDelete(profile.ItemAnswer)))
	mux.Handle("POST /texts/{id}", s.page(s.textSave))
	mux.Handle("POST /texts/{id}/delete", s.page(s.answerDelete(profile.ItemText)))
	mux.Handle("POST /documents", s.limited(s.page(s.documentUpload)))
	mux.Handle("GET /documents/{id}", s.page(s.documentDownload))
	mux.Handle("POST /documents/{id}/read", s.limited(s.page(s.documentRead)))
	mux.Handle("POST /documents/{id}/variant", s.page(s.documentVariant))
	mux.Handle("POST /documents/{id}/delete", s.page(s.documentDelete))
	mux.Handle("GET /settings", s.page(s.settingsPage))
	mux.Handle("GET /settings/{topic}", s.page(s.settingsTopic))
	mux.Handle("POST /settings/apply", s.page(s.applySave))
	mux.Handle("POST /settings/notifications", s.page(s.notificationsSave))
	mux.Handle("POST /settings/notifications/test", s.page(s.notifyTest))
	mux.Handle("POST /settings/ntfy", s.page(s.ntfySave))
	mux.Handle("POST /settings/searches/{id}/delete", s.page(s.searchDelete))
	mux.Handle("POST /settings/address", s.page(s.addressSave))
	mux.Handle("POST /settings/mailbox", s.page(s.mailboxSave))
	mux.Handle("POST /settings/accounts/allow", s.page(s.accountsAllow))
	mux.Handle("POST /settings/accounts/forget", s.page(s.accountForget))
	mux.Handle("POST /settings/accounts/password", s.limited(s.page(s.sitePassword)))
	mux.Handle("POST /settings/connections", s.page(s.connectionsSave))
	mux.Handle("POST /settings/connections/extension", s.page(s.assistPair))
	mux.Handle("POST /settings/connections/computer", s.page(s.runnerToken))
	mux.Handle("POST /settings/theme", s.page(s.setTheme))
	mux.Handle("POST /settings/language", s.page(s.setLanguage))
	// Addresses of earlier versions, for bookmarks and links in mails.
	for old, now := range map[string]string{"/tracker": "/applications", "/pipeline": "/applications", "/profile": "/me", "/autopilot": "/settings/apply",
		"/preferences": "/me", "/answers": "/me#answers", "/texts": "/me#stories", "/documents": "/me#documents", "/activity": "/", "/searches": "/settings/notify",
		"/account": "/settings/sign-in"} {
		mux.Handle("GET "+old, http.RedirectHandler(now, http.StatusMovedPermanently))
	}
	for _, old := range []string{"/approvals", "/needs-input", "/inbox", "/live"} {
		mux.Handle("GET "+old, http.HandlerFunc(oldInbox))
	}
	s.operate(mux, s.consoleRoutes()...)
	for old, now := range consoleMoved {
		mux.Handle("GET "+old, http.RedirectHandler(now, http.StatusMovedPermanently))
	}
	mux.Handle("GET /setup", s.page(s.setupStart))
	mux.Handle("GET /setup/{step}", s.page(s.setupPage))
	mux.Handle("POST /setup/{step}", s.page(s.setupSave))
	mux.Handle("POST /setup/look/read", s.page(s.setupRead))
	mux.Handle("POST /setup/cv", s.limited(s.page(s.setupCVUpload)))
	mux.Handle("POST /setup/cv/import/{id}", s.limited(s.page(s.setupCVImport)))
	mux.Handle("POST /account/sessions/others", s.page(s.signOutOthers))
	mux.Handle("POST /account/sessions/{id}/end", s.page(s.sessionEnd))
	mux.Handle("POST /account/passkeys/options", s.page(s.passkeyAddOptions))
	mux.Handle("POST /account/passkeys", s.page(s.passkeyAdd))
	mux.Handle("POST /account/passkeys/{id}/delete", s.page(s.passkeyDelete))
	mux.Handle("POST /account/recovery/cancel", s.page(s.cancelRecovery))
	mux.Handle("GET /account/export", s.page(s.accountExport))
	mux.Handle("POST /account/delete", s.page(s.accountDelete))
	s.accountRoutes(mux)
	mux.Handle("POST /login/passkey/options", s.limited(s.page(s.passkeyLoginOptions)))
	mux.Handle("POST /login/passkey", s.limited(s.page(s.passkeyLogin)))
	mux.Handle("/", s.page(s.notFound))
}

// page sets the locale, forbids caching of personal pages and recovers the signed-in user.
func (s *Server) page(h func(http.ResponseWriter, *http.Request, *identity.User)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Speculation-Rules", `"/speculation-rules"`)
		w.Header().Add("Vary", "HX-Request")
		if r.Method == http.MethodPost {
			// What the user sent is done, also when they are already on the next page: a code half delivered is lost.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
			defer cancel()
			r = r.WithContext(ctx)
		}
		u, token := s.currentUser(w, r)
		l := visitorLocale(r)
		if u != nil {
			l = u.Locale
			if s.Presence != nil && !byScript(r.URL.Path) {
				s.Presence.Seen(u.ID)
			}
		}
		ctx := context.WithValue(views.WithZone(views.WithLocale(r.Context(), l), s.TimeZone), tokenKey{}, token)
		ctx = views.WithFeatures(ctx, s.features(r.Context()))
		ctx = templ.WithNonce(ctx, httpx.Nonce(ctx))
		if r.Method == http.MethodGet {
			ctx = context.WithValue(ctx, onceKey{}, &onceARequest{})
		}
		r = r.WithContext(ctx)
		maint := s.maintenanceState(ctx)
		if s.blockedForMaintenance(w, r, u, maint) {
			return
		}
		sh := s.shell(w, r, u)
		sh.Maintenance = maint.On && sh.Admin
		r = r.WithContext(views.WithShell(ctx, sh))
		defer func() {
			if p := recover(); p != nil {
				if err, ok := p.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(p)
				}
				s.Logger.ErrorContext(ctx, "page panicked", "route", r.Pattern, "stack", string(debug.Stack()))
				s.failed(w, r, u, fmt.Errorf("panic: %v", p))
			}
		}()
		h(w, r, u)
	})
}

// byScript reports requests an open page makes by itself, which say nothing about the person.
func byScript(path string) bool {
	return path == "/events" || path == "/jobs/since" || strings.HasPrefix(path, "/shell")
}

func cacheFor(d time.Duration, h http.Handler) http.Handler {
	v := "public, max-age=" + itoa(int(d.Seconds()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", v)
		h.ServeHTTP(w, r)
	})
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil {
		s.Logger.ErrorContext(r.Context(), "render failed", "err", err)
	}
}

func (s *Server) problem(w http.ResponseWriter, r *http.Request, u *identity.User, status int, title, text string) {
	d := views.ProblemData{PublicData: s.publicData(r, u), Title: views.T(r.Context(), title), Text: text, Ways: s.waysOn(r.Context(), u)}
	if u != nil {
		d.Name = u.DisplayName
	}
	if status == http.StatusInternalServerError && r.Method == http.MethodGet {
		d.Ways = append([]views.Link{{Text: views.T(r.Context(), "problem.again"), Href: r.URL.RequestURI()}}, d.Ways...)
	}
	if partial(r) {
		w.Header().Set("HX-Reswap", "none") // the part stays as it is, the page says that it did not work
	}
	s.render(w, r, status, views.Problem(d))
}

// waysOn are where somebody goes from a page that does not work: the start and the help.
func (s *Server) waysOn(ctx context.Context, u *identity.User) []views.Link {
	home := "problem.start"
	if u != nil {
		home = "problem.home"
	}
	return []views.Link{{Text: views.T(ctx, home), Href: "/"}, {Text: views.T(ctx, "help.title"), Href: "/help"}}
}

// failed logs an unexpected error and shows a generic page with a number to ask about (no details for the client). It logs the route pattern,
// not the path: paths of sign-in and invitation links carry one-time tokens.
func (s *Server) failed(w http.ResponseWriter, r *http.Request, u *identity.User, err error) {
	s.problem(w, r, u, http.StatusInternalServerError, "error.generic.title", views.T(r.Context(), "error.generic.text", "number", s.noteError(r, u, err)))
}

// noteError logs an error, stores it for the console and returns its number.
func (s *Server) noteError(r *http.Request, u *identity.User, err error) string {
	msg := ""
	if err != nil {
		msg = strings.ReplaceAll(strings.ReplaceAll(err.Error(), "\r", " "), "\n", " ")
	}
	number := operator.NewNumber()
	s.Logger.ErrorContext(r.Context(), "request failed", "route", r.Pattern, "err", msg, "number", number)
	if s.Operator != nil && !isCanceled(err) {
		f := operator.Failure{Kind: operator.FaultPage, Place: r.Pattern, Err: err, Number: number}
		if u != nil {
			f.UserID = u.ID
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		if err := s.Operator.Fail(ctx, f); err != nil {
			s.Logger.WarnContext(ctx, "error not stored", "err", err)
		}
	}
	return number
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.problem(w, r, u, http.StatusNotFound, "error.not_found.title", views.T(r.Context(), "error.not_found.text"))
}

// limiter is a token bucket per client address.
type limiter struct {
	mu      sync.Mutex
	limit   rate.Limit
	burst   int
	buckets map[string]*bucket
}

type bucket struct {
	lim  *rate.Limiter
	seen time.Time
}

func newLimiter(l rate.Limit, burst int) *limiter {
	return &limiter{limit: l, burst: burst, buckets: map[string]*bucket{}}
}

func (l *limiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) > 10000 {
		for k, b := range l.buckets {
			if now.Sub(b.seen) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{lim: rate.NewLimiter(l.limit, l.burst)}
		l.buckets[key] = b
	}
	b.seen = now
	return b.lim.AllowN(now, 1)
}

// clientIP is the address Caddy reports (it replaces untrusted X-Forwarded-For); serve is reachable only via Caddy.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) limited(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.limiter.allow(clientIP(r), time.Now()) {
			ctx := views.WithLocale(r.Context(), i18n.FromAcceptLanguage(r.Header.Get("Accept-Language")))
			r = r.WithContext(ctx)
			s.problem(w, r, nil, http.StatusTooManyRequests, "error.generic.title", views.T(ctx, "error.rate_limited"))
			return
		}
		h.ServeHTTP(w, r)
	})
}

func isCanceled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// speculation prefetches job pages a user is about to open (hover or touch); prefetch only, nothing runs early.
const speculation = `{"prefetch":[{"where":{"href_matches":"/jobs/*"},"eagerness":"moderate"}]}`

func speculationRules(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/speculationrules+json")
	_, _ = w.Write([]byte(speculation))
}

// staticCache lets browsers keep a static file for a year when the URL names its current version (views.Asset),
// and for an hour otherwise.
func staticCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/static/")
		if v := r.URL.Query().Get("v"); v != "" && v == views.AssetVersion(p) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		next.ServeHTTP(w, r)
	})
}
