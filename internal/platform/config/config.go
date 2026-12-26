// Package config loads the configuration of every role from environment variables.
//
// Every variable GETAFJOB_<NAME> can be given as GETAFJOB_<NAME>_FILE instead; the value is then read from that
// file (Docker secrets). Setting both is an error. Secrets use the [Secret] type, which redacts itself when
// printed or logged.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Prefix starts every variable name.
const Prefix = "GETAFJOB_"

// maxFileSize caps *_FILE files (secrets are small; guards against accidentally linked huge files).
const maxFileSize = 64 << 10

// Config is the complete configuration. Each role checks the fields it needs itself.
type Config struct {
	// HTTPAddr is the address of the web UI/API (serve).
	HTTPAddr string
	// HealthAddr is the internal address for /healthz and /readyz of the worker and runner roles.
	HealthAddr string
	// GatewayAddr is the internal address of the runner gateway (serve); only the gateway network reaches it.
	GatewayAddr string
	// RunnerSecret authenticates the server's runners at the gateway; empty: the gateway stays off.
	RunnerSecret Secret
	// RunnerKind is "server" (default) or "home" for a home runner.
	RunnerKind string
	// RunnerParallel is how many runs one runner works on at the same time (1..16, default 3); runs waiting for the
	// user do not count.
	RunnerParallel int
	// QuestionHold is how long a runner keeps the browser when the run only asks form questions (30s..15m,
	// default 2m); the answer starts a new run.
	QuestionHold time.Duration
	// GatewayURL is where a runner reaches the gateway (http://serve:8090). Empty: the runner only self-tests.
	GatewayURL *url.URL
	// ReaderAddr is where the reader role listens (ADR 0041); ReaderURL is where the worker reaches it (empty: no
	// reader); ReaderSecret authenticates the worker at the reader on both sides.
	ReaderAddr   string
	ReaderURL    *url.URL
	ReaderSecret Secret
	// PublicURL is the public address behind Caddy (links in mails, WebAuthn origin, cookies).
	PublicURL *url.URL
	// DatabaseURL is the PostgreSQL connection (postgres://…); the password should rather come from DatabasePassword.
	DatabaseURL Secret
	// DatabasePassword overrides the password in DatabaseURL.
	DatabasePassword Secret
	// DatabaseAppPassword is set on the application role by migrate (serve and worker log in with it).
	DatabaseAppPassword Secret
	// DatabaseBackupPassword is set on the role of the backup by migrate.
	DatabaseBackupPassword Secret
	// Backup says where the backup role keeps its copies.
	Backup Backup
	// LogLevel and LogFormat configure slog.
	LogLevel  slog.Level
	LogFormat string
	// BrowserBin is the path to Chromium/headless-shell (runner). Empty: look it up.
	BrowserBin string
	// EgressProxy is the egress proxy for the browser and source fetches (http://egress:4750). Empty: direct.
	EgressProxy *url.URL
	// OTelEndpoint is the OTLP/HTTP endpoint for traces and metrics (http://otel-collector:4318). Empty: off.
	OTelEndpoint *url.URL
	// AlertmanagerURL is where the open alerts are read (http://alertmanager:9093). Empty: none are shown.
	AlertmanagerURL *url.URL
	// MasterKey wraps the users' data keys (32 bytes, base64url); MasterKeyOld is the previous one during a
	// rotation (admin rotate-master-key).
	MasterKey, MasterKeyOld Secret
	// BlobURL names the file store: file:///var/lib/getafjob/blobs or s3://bucket/prefix?endpoint=…&region=….
	// BlobAccessKey and BlobSecretKey are the S3 credentials.
	BlobURL                      string
	BlobAccessKey, BlobSecretKey Secret
	// SMTPURL is the mail server (smtps://user:pass@host:465, smtp://…:587 with STARTTLS). Empty: no mail.
	SMTPURL Secret
	// MailFrom is the sender address of all mail.
	MailFrom string
	// MailDomain is the domain of the users' application addresses (jobs.example.org); empty: no such addresses. MailHost
	// is the name of the receiving server as in the MX record (default: the domain), MailAddr where the mail role listens.
	// MailCertFile and MailCertPrivate are the PEM files (certificate and key) for STARTTLS, read again when they change.
	MailDomain, MailHost, MailAddr string
	MailCertFile, MailCertPrivate  string
	// VAPIDKey is the P-256 private key for Web Push notifications (32 bytes, base64url).
	VAPIDKey Secret
	// VAPIDSubject is the contact address in VAPID tokens (mailto: or https://).
	VAPIDSubject string
	// ShutdownTimeout bounds the graceful shutdown.
	ShutdownTimeout time.Duration
	// DrainTimeout is how long serve and runner let applications finish that are being sent when they are told to stop,
	// before the shutdown.
	DrainTimeout time.Duration
	// CrawlInterval is the time between two crawls (worker); 0 schedules none.
	CrawlInterval time.Duration
	// WatchInterval is the time between two watch passes (worker, ADR 0039); 0 schedules none.
	WatchInterval time.Duration
	// SourceCookies keeps the cookies Workday's sites set and sends them back (worker, #802): a switch for a measured
	// trial whether that changes their bot checks. Off by default.
	SourceCookies bool
	// PortalSearches are the job portals whose public search the crawl reads (linkedin, xing, stepstone, indeed,
	// glassdoor).
	PortalSearches []string
	// EasyApplyEnabled is an operator switch enabling the Easy Apply module (#43). Default: false.
	EasyApplyEnabled bool
	// ExtensionEnabled is the operator switch of the browser extension and its API (ADR 0034, #703). Default: false.
	ExtensionEnabled bool
	// HomeRunnerEnabled, NtfyEnabled and MailboxEnabled are the operator switches of the home runner, ntfy
	// notifications and mailbox tracking (ADR 0034, #633). Default: false.
	HomeRunnerEnabled, NtfyEnabled, MailboxEnabled bool
	// DevFixtureHost is the host:port of the development fixture site whose plain http origin may take form values;
	// honored only when PublicURL is local.
	DevFixtureHost string

	// TimeZone is the instance time zone for daily summaries and quiet hours. Default: Europe/Berlin.
	TimeZone *time.Location

	// EmbedModel is the directory of the static embedding model for matching (ADR 0029) and for finding saved answers
	// to similar questions; the app image ships it. Without it matching uses the rules alone.
	EmbedModel string

	// PerMonth is how many applications a user without a plan of their own may send in 30 days; 0: no limit.
	PerMonth int
	// FirstMonth is the same for the first 30 days of an account; 0: PerMonth from the start.
	FirstMonth int
	// ContractYears is how long the record of the contracts of a deleted account stays, counted from the end of the year.
	ContractYears int
	// Pace plans automatic applications over the day, the first ones of a user with an hour of notice; off: they start at
	// once (tests, demos).
	Pace bool
	// SignUp says who may create an account: closed (by invitation), waitlist or open.
	SignUp string
	// StripeKey switches on plans and payment; empty: no plans, no limits, no prices. StripeWebhookSecret signs Stripe's
	// calls to /billing/webhook, StripeTaxRate is the ID of an inclusive tax rate for the invoices (optional). StripeURL
	// is Stripe's API; another address is a stand-in for development.
	StripeKey, StripeWebhookSecret Secret
	StripeTaxRate                  string
	StripeAutoTax                  bool // Stripe Tax works out the rate from the country of the customer; instead of StripeTaxRate
	StripeURL                      *url.URL
	// GoogleClientID and GoogleClientSecret switch on the sign-in with Google. GoogleIssuer is who signs its tokens;
	// another address is a stand-in for development.
	GoogleClientID     string
	GoogleClientSecret Secret
	GoogleIssuer       *url.URL
	// Operator names who runs the instance, for the imprint, the privacy policy and the terms.
	Operator Operator
	// AnthropicKey switches on the language model for form questions nothing else answers; empty: off. AnswerModel and
	// AnswerEffort (low to max) choose how it works, AnswerFallbacks lets the API answer with another model when the
	// safety check of the first one declines.
	AnthropicKey    Secret
	AnswerModel     string
	AnswerEffort    string
	AnswerFallbacks bool

	// Unknown lists GETAFJOB_* variables that are set but read by nobody (typos); names only, never values.
	Unknown []string
}

// Ways to create an account.
const (
	SignUpClosed   = "closed"
	SignUpWaitlist = "waitlist"
	SignUpOpen     = "open"
)

// Operator is who runs the instance.
type Operator struct {
	Name    string
	Address string // lines separated by ;
	Email   string
	Phone   string
	Details string // register, VAT ID and the like; lines separated by ;
	// Processors are the companies that process data for the operator, such as hosting, mail and backups; lines
	// separated by ;
	Processors string
}

// Known reports whether the operator can be named on the legal pages.
func (o Operator) Known() bool { return o.Name != "" && o.Address != "" && o.Email != "" }

// Source abstracts environment and file system (tests).
type Source struct {
	LookupEnv func(string) (string, bool)
	Environ   func() []string
	Open      func(string) (io.ReadCloser, error)
}

// OS reads the real process environment.
func OS() Source {
	return Source{
		LookupEnv: os.LookupEnv,
		Environ:   os.Environ,
		Open:      func(name string) (io.ReadCloser, error) { return os.Open(name) }, //nolint:gosec // path is set by the operator (Docker secret)
	}
}

type spec struct {
	name string
	def  string
	set  func(c *Config, v string) error
}

var specs = []spec{
	{"HTTP_ADDR", ":8080", func(c *Config, v string) error { return setAddr(&c.HTTPAddr, v) }},
	{"HEALTH_ADDR", ":8081", func(c *Config, v string) error { return setAddr(&c.HealthAddr, v) }},
	{"GATEWAY_ADDR", ":8090", func(c *Config, v string) error { return setAddr(&c.GatewayAddr, v) }},
	{"RUNNER_SECRET", "", setRunnerSecret},
	{"RUNNER_KIND", "server", setRunnerKind},
	{"QUESTION_HOLD", "2m", func(c *Config, v string) error {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil || d < 30*time.Second || d > 15*time.Minute {
			return errors.New("must be a duration between 30s and 15m")
		}
		c.QuestionHold = d
		return nil
	}},
	{"RUNNER_PARALLEL", "3", func(c *Config, v string) error {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 1 || n > 16 {
			return errors.New("must be a number from 1 to 16")
		}
		c.RunnerParallel = n
		return nil
	}},
	{"GATEWAY_URL", "", setGatewayURL},
	{"READER_ADDR", ":8095", func(c *Config, v string) error { return setAddr(&c.ReaderAddr, v) }},
	{"READER_URL", "", setReaderURL},
	{"READER_SECRET", "", setReaderSecret},
	{"PUBLIC_URL", "https://localhost:8443", setPublicURL},
	{"DATABASE_URL", "", setDatabaseURL},
	{"DATABASE_PASSWORD", "", func(c *Config, v string) error { c.DatabasePassword = Secret(v); return nil }},
	{"DATABASE_APP_PASSWORD", "", func(c *Config, v string) error { c.DatabaseAppPassword = Secret(v); return nil }},
	{"DATABASE_BACKUP_PASSWORD", "", func(c *Config, v string) error { c.DatabaseBackupPassword = Secret(v); return nil }},
	{"LOG_LEVEL", "info", func(c *Config, v string) error { return c.LogLevel.UnmarshalText([]byte(v)) }},
	{"LOG_FORMAT", "json", setLogFormat},
	{"BROWSER_BIN", "", func(c *Config, v string) error { c.BrowserBin = v; return nil }},
	{"EGRESS_PROXY", "", setEgressProxy},
	{"OTEL_ENDPOINT", "", setOTelEndpoint},
	{"ALERTMANAGER_URL", "", setAlertmanagerURL},
	{"MASTER_KEY", "", func(c *Config, v string) error { return setKey(&c.MasterKey, v) }},
	{"MASTER_KEY_OLD", "", func(c *Config, v string) error { return setKey(&c.MasterKeyOld, v) }},
	{"BACKUP_REPOSITORY", "", setBackupRepository},
	{"BACKUP_PASSWORD", "", func(c *Config, v string) error { c.Backup.Password = Secret(v); return nil }},
	{"BACKUP_ACCESS_KEY", "", func(c *Config, v string) error { c.Backup.AccessKey = Secret(v); return nil }},
	{"BACKUP_SECRET_KEY", "", func(c *Config, v string) error { c.Backup.SecretKey = Secret(v); return nil }},
	{"BACKUP_SSH_KEY", "", func(c *Config, v string) error { c.Backup.SSHKey = Secret(v); return nil }},
	{"BACKUP_KNOWN_HOSTS", "", func(c *Config, v string) error { c.Backup.KnownHosts = v; return nil }},
	{"BACKUP_LOCAL", "false", func(c *Config, v string) error { return setBool(&c.Backup.Local, v) }},
	{"BACKUP_INTERVAL", "5m", setBackupInterval},
	{"BLOB_URL", "", setBlobURL},
	{"BLOB_ACCESS_KEY", "", func(c *Config, v string) error { c.BlobAccessKey = Secret(v); return nil }},
	{"BLOB_SECRET_KEY", "", func(c *Config, v string) error { c.BlobSecretKey = Secret(v); return nil }},
	{"SHUTDOWN_TIMEOUT", "20s", func(c *Config, v string) error { return setStop(&c.ShutdownTimeout, v) }},
	{"DRAIN_TIMEOUT", "90s", func(c *Config, v string) error { return setStop(&c.DrainTimeout, v) }},
	{"SMTP_URL", "", func(c *Config, v string) error { c.SMTPURL = Secret(v); return nil }},
	{"MAIL_FROM", "getafjob@localhost", setMailFrom},
	{"MAIL_DOMAIN", "", func(c *Config, v string) error { return setDomain(&c.MailDomain, v) }},
	{"MAIL_HOST", "", func(c *Config, v string) error { return setDomain(&c.MailHost, v) }},
	{"MAIL_ADDR", ":2525", func(c *Config, v string) error { return setAddr(&c.MailAddr, v) }},
	{"MAIL_TLS_CERT", "", func(c *Config, v string) error { c.MailCertFile = strings.TrimSpace(v); return nil }},
	{"MAIL_TLS_KEY", "", func(c *Config, v string) error { c.MailCertPrivate = strings.TrimSpace(v); return nil }},
	{"VAPID_KEY", "", func(c *Config, v string) error { return setKey(&c.VAPIDKey, v) }},
	{"VAPID_SUBJECT", "", setVAPIDSubject},
	{"CRAWL_INTERVAL", "6h", setCrawlInterval},
	{"WATCH_INTERVAL", "10m", setWatchInterval},
	{"PORTAL_SEARCHES", "linkedin,xing,stepstone", setPortalSearches},
	{"SOURCE_COOKIES", "false", func(c *Config, v string) error { return setBool(&c.SourceCookies, v) }},
	{"EASY_APPLY_ENABLED", "false", func(c *Config, v string) error { return setBool(&c.EasyApplyEnabled, v) }},
	{"EXTENSION_ENABLED", "false", func(c *Config, v string) error { return setBool(&c.ExtensionEnabled, v) }},
	{"HOME_RUNNER_ENABLED", "false", func(c *Config, v string) error { return setBool(&c.HomeRunnerEnabled, v) }},
	{"NTFY_ENABLED", "false", func(c *Config, v string) error { return setBool(&c.NtfyEnabled, v) }},
	{"MAILBOX_ENABLED", "false", func(c *Config, v string) error { return setBool(&c.MailboxEnabled, v) }},
	{"DEV_FIXTURE_HOST", "", func(c *Config, v string) error { c.DevFixtureHost = strings.ToLower(strings.TrimSpace(v)); return nil }},
	{"TIMEZONE", "Europe/Berlin", setTimeZone},
	{"PACE", "true", func(c *Config, v string) error { return setBool(&c.Pace, v) }},
	{"APPLICATIONS_PER_MONTH", "0", func(c *Config, v string) error { return setApplications(&c.PerMonth, v) }},
	{"APPLICATIONS_FIRST_MONTH", "0", func(c *Config, v string) error { return setApplications(&c.FirstMonth, v) }},
	{"CONTRACT_YEARS", "8", setContractYears},
	{"SIGNUP", SignUpClosed, setSignUp},
	{"OPERATOR_NAME", "", func(c *Config, v string) error { c.Operator.Name = strings.TrimSpace(v); return nil }},
	{"OPERATOR_ADDRESS", "", func(c *Config, v string) error { c.Operator.Address = strings.TrimSpace(v); return nil }},
	{"OPERATOR_EMAIL", "", func(c *Config, v string) error { c.Operator.Email = strings.TrimSpace(v); return nil }},
	{"OPERATOR_PHONE", "", func(c *Config, v string) error { c.Operator.Phone = strings.TrimSpace(v); return nil }},
	{"OPERATOR_DETAILS", "", func(c *Config, v string) error { c.Operator.Details = strings.TrimSpace(v); return nil }},
	{"OPERATOR_PROCESSORS", "", func(c *Config, v string) error { c.Operator.Processors = strings.TrimSpace(v); return nil }},
	{"STRIPE_KEY", "", func(c *Config, v string) error { return setToken(&c.StripeKey, v) }},
	{"STRIPE_WEBHOOK_SECRET", "", func(c *Config, v string) error { return setToken(&c.StripeWebhookSecret, v) }},
	{"STRIPE_TAX_RATE", "", func(c *Config, v string) error { c.StripeTaxRate = strings.TrimSpace(v); return nil }},
	{"STRIPE_AUTOMATIC_TAX", "false", func(c *Config, v string) error { return setBool(&c.StripeAutoTax, v) }},
	{"STRIPE_URL", "https://api.stripe.com", func(c *Config, v string) error { return setService(&c.StripeURL, v) }},
	{"GOOGLE_CLIENT_ID", "", func(c *Config, v string) error { c.GoogleClientID = strings.TrimSpace(v); return nil }},
	{"GOOGLE_CLIENT_SECRET", "", func(c *Config, v string) error { return setToken(&c.GoogleClientSecret, v) }},
	{"GOOGLE_ISSUER", "https://accounts.google.com", func(c *Config, v string) error { return setService(&c.GoogleIssuer, v) }},
	{"EMBED_MODEL", "/usr/share/getafjob/embed", func(c *Config, v string) error { c.EmbedModel = strings.TrimSpace(v); return nil }},
	{"ANTHROPIC_API_KEY", "", func(c *Config, v string) error { return setToken(&c.AnthropicKey, v) }},
	{"ANSWER_MODEL", "claude-opus-5-6", setAnswerModel},
	{"ANSWER_EFFORT", "medium", setAnswerEffort},
	{"ANSWER_FALLBACKS", "true", func(c *Config, v string) error { return setBool(&c.AnswerFallbacks, v) }},
}

// Backup is the place for backups in the words of restic, with what it takes to get in.
type Backup struct {
	// Repository is s3:https://host/bucket, sftp://user@host/path, rest:https://host/path or a directory.
	Repository string
	// Password encrypts the backups.
	Password Secret
	// AccessKey and SecretKey open S3 (user and password of a rest server).
	AccessKey, SecretKey Secret
	// SSHKey is a private key for sftp, KnownHosts the keys of the server in the format of known_hosts.
	SSHKey     Secret
	KnownHosts string
	// Local allows a directory on the server itself outside of development.
	Local bool
	// Every is the time between two copies of the log of changes: what a loss of the server costs at most.
	Every time.Duration
}

// Elsewhere reports whether the backups leave the server.
func (b Backup) Elsewhere() bool {
	for _, p := range []string{"s3:", "sftp:", "rest:"} {
		if strings.HasPrefix(b.Repository, p) {
			return true
		}
	}
	return false
}

func setBackupRepository(c *Config, v string) error {
	v = strings.TrimSpace(v)
	c.Backup.Repository = v
	if scheme, _, ok := strings.Cut(v, ":"); ok && !c.Backup.Elsewhere() && len(scheme) > 1 {
		return errors.New("must begin with s3:, sftp: or rest:, or be a directory")
	}
	if u, err := url.Parse(strings.TrimPrefix(strings.TrimPrefix(v, "s3:"), "rest:")); err == nil && u.User != nil {
		if _, secret := u.User.Password(); secret {
			return errors.New("must not contain a password; use GETAFJOB_BACKUP_ACCESS_KEY and GETAFJOB_BACKUP_SECRET_KEY")
		}
	}
	return nil
}

func setAlertmanagerURL(c *Config, v string) error {
	if v = strings.TrimSpace(v); v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be http(s)://host[:port]")
	}
	c.AlertmanagerURL = u
	return nil
}

func setBackupInterval(c *Config, v string) error {
	d, err := time.ParseDuration(v)
	if err != nil || d < 10*time.Second || d > 24*time.Hour {
		return errors.New("must be a duration between 10s and 24h")
	}
	c.Backup.Every = d
	return nil
}

// Names returns all known variable names (with prefix), e.g. for the docs.
func Names() []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, Prefix+s.name)
	}
	return out
}

// Load reads and validates the configuration. Errors name variables only, never values.
func Load(src Source) (Config, error) {
	var c Config
	var errs []error
	known := map[string]bool{}
	for _, s := range specs {
		known[Prefix+s.name] = true
		known[Prefix+s.name+"_FILE"] = true
		v, ok, err := lookup(src, s.name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok {
			v = s.def
		}
		if err := s.set(&c, v); err != nil {
			errs = append(errs, fmt.Errorf("%s%s: %w", Prefix, s.name, err))
		}
	}
	if src.Environ != nil {
		for _, kv := range src.Environ() {
			name, _, _ := strings.Cut(kv, "=")
			if strings.HasPrefix(name, Prefix) && !known[name] {
				c.Unknown = append(c.Unknown, name)
			}
		}
		slices.Sort(c.Unknown)
	}
	if (c.MailCertFile == "") != (c.MailCertPrivate == "") {
		errs = append(errs, fmt.Errorf("%sMAIL_TLS_CERT and %sMAIL_TLS_KEY belong together", Prefix, Prefix))
	}
	if c.MailHost == "" {
		c.MailHost = c.MailDomain
	}
	if c.SignUp != SignUpClosed && c.SignUp != "" && !c.Operator.Known() {
		// Strangers must be able to see whom they give their data to.
		errs = append(errs, fmt.Errorf("%sSIGNUP: %s needs %sOPERATOR_NAME, %sOPERATOR_ADDRESS and %sOPERATOR_EMAIL", Prefix, c.SignUp, Prefix, Prefix, Prefix))
	}
	if c.StripeKey != "" && (c.StripeWebhookSecret == "" || c.SMTPURL == "" || !c.Operator.Known()) {
		// A contract needs a named partner and a confirmation by mail, and without the webhook no plan would start or end.
		errs = append(errs, fmt.Errorf("%sSTRIPE_KEY needs %sSTRIPE_WEBHOOK_SECRET, %sSMTP_URL, %sOPERATOR_NAME, %sOPERATOR_ADDRESS and %sOPERATOR_EMAIL", Prefix, Prefix, Prefix, Prefix, Prefix, Prefix))
	}
	if c.StripeAutoTax && c.StripeTaxRate != "" {
		errs = append(errs, fmt.Errorf("%sSTRIPE_AUTOMATIC_TAX and %sSTRIPE_TAX_RATE exclude each other", Prefix, Prefix))
	}
	if (c.GoogleClientID == "") != (c.GoogleClientSecret == "") {
		errs = append(errs, fmt.Errorf("%sGOOGLE_CLIENT_ID and %sGOOGLE_CLIENT_SECRET belong together", Prefix, Prefix))
	}
	for name, u := range map[string]*url.URL{"STRIPE_URL": c.StripeURL, "GOOGLE_ISSUER": c.GoogleIssuer} {
		if u != nil && u.Scheme != "https" && !c.Local() {
			errs = append(errs, fmt.Errorf("%s%s: must be https", Prefix, name))
		}
	}
	return c, errors.Join(errs...)
}

// Local reports whether the instance is only reachable on the operator's own computer (development).
func (c Config) Local() bool {
	if c.PublicURL == nil {
		return false
	}
	h := c.PublicURL.Hostname()
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".test")
}

func setSignUp(c *Config, v string) error {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case SignUpClosed, SignUpWaitlist, SignUpOpen:
		c.SignUp = v
		return nil
	default:
		return errors.New("must be closed, waitlist or open")
	}
}

// lookup reads GETAFJOB_<name> or GETAFJOB_<name>_FILE.
func lookup(src Source, name string) (string, bool, error) {
	key := Prefix + name
	v, ok := src.LookupEnv(key)
	path, fileOK := src.LookupEnv(key + "_FILE")
	switch {
	case ok && fileOK:
		return "", false, fmt.Errorf("%s and %s_FILE are both set", key, key)
	case !fileOK:
		return v, ok, nil
	}
	if path == "" {
		return "", false, fmt.Errorf("%s_FILE is empty", key)
	}
	f, err := src.Open(path)
	if err != nil {
		// Only the kind of error, not the path.
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, fmt.Errorf("%s_FILE: file does not exist", key)
		}
		return "", false, fmt.Errorf("%s_FILE: cannot open file", key)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return "", false, fmt.Errorf("%s_FILE: cannot read file", key)
	}
	if len(b) > maxFileSize {
		return "", false, fmt.Errorf("%s_FILE: file larger than %d bytes", key, maxFileSize)
	}
	s := string(b)
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	return s, true, nil
}

// setRunnerSecret takes a secret of at least 32 characters (admin gen-secret gives 43).
func setRunnerSecret(c *Config, v string) error {
	if v != "" && len(v) < 32 {
		return errors.New("must be at least 32 characters (getafjob admin gen-secret)")
	}
	c.RunnerSecret = Secret(v)
	return nil
}

// setToken takes a key of another service; a value with white space inside is no key but a mix-up of files.
func setToken(dst *Secret, v string) error {
	v = strings.TrimSpace(v)
	if strings.ContainsAny(v, " \t\r\n") {
		return errors.New("must be one key without white space")
	}
	*dst = Secret(v)
	return nil
}

// setService takes the address of another service.
func setService(dst **url.URL, v string) error {
	u, err := url.Parse(strings.TrimSpace(v))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must be an http(s) URL without credentials or query")
	}
	*dst = u
	return nil
}

// modelName is the shape of a model ID, such as claude-opus-5-6.
var modelName = regexp.MustCompile(`^claude-[a-z0-9]+(-[a-z0-9]+)*$`)

func setAnswerModel(c *Config, v string) error {
	if v = strings.TrimSpace(v); !modelName.MatchString(v) {
		return errors.New("must be a Claude model ID, e.g. claude-opus-5-6")
	}
	c.AnswerModel = v
	return nil
}

func setAnswerEffort(c *Config, v string) error {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "low", "medium", "high", "xhigh", "max":
		c.AnswerEffort = v
		return nil
	}
	return errors.New("must be low, medium, high, xhigh or max")
}

func setRunnerKind(c *Config, v string) error {
	v = strings.ToLower(strings.TrimSpace(v))
	if v != "" && v != "server" && v != "home" && v != "home_runner" {
		return fmt.Errorf("GETAFJOB_RUNNER_KIND: unknown runner kind %q (must be server or home)", v)
	}
	if v == "home" || v == "home_runner" {
		c.RunnerKind = "home"
	} else {
		c.RunnerKind = "server"
	}
	return nil
}

func setAddr(dst *string, v string) error {
	if _, _, err := net.SplitHostPort(v); err != nil {
		return errors.New("must be host:port, e.g. :8080")
	}
	*dst = v
	return nil
}

func setPublicURL(c *Config, v string) error {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("must be an absolute http(s) URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must not contain credentials, query or fragment")
	}
	c.PublicURL = u
	return nil
}

func setDatabaseURL(c *Config, v string) error {
	if v == "" {
		return nil
	}
	// url.Parse errors contain the URL including the password, hence our own message.
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return errors.New("must be a postgres:// URL")
	}
	c.DatabaseURL = Secret(v)
	return nil
}

func setLogFormat(c *Config, v string) error {
	if v != "json" && v != "text" {
		return errors.New("must be json or text")
	}
	c.LogFormat = v
	return nil
}

func setGatewayURL(c *Config, v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") {
		return errors.New("must be an http(s) URL without path or credentials")
	}
	c.GatewayURL = u
	return nil
}

func setReaderURL(c *Config, v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") {
		return errors.New("must be an http(s) URL without path or credentials")
	}
	c.ReaderURL = u
	return nil
}

// setReaderSecret takes a secret of at least 32 characters (admin gen-secret gives 43).
func setReaderSecret(c *Config, v string) error {
	if v != "" && len(v) < 32 {
		return errors.New("must be at least 32 characters (getafjob admin gen-secret)")
	}
	c.ReaderSecret = Secret(v)
	return nil
}

func setEgressProxy(c *Config, v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http(s) URL")
	}
	c.EgressProxy = u
	return nil
}

// domainName is a domain with at least two labels.
var domainName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

func setDomain(dst *string, v string) error {
	v = strings.ToLower(strings.TrimSpace(v))
	if v != "" && (len(v) > 190 || !domainName.MatchString(v)) {
		return errors.New("must be a domain, e.g. jobs.example.org")
	}
	*dst = v
	return nil
}

func setMailFrom(c *Config, v string) error {
	if strings.ContainsAny(v, "\r\n <>") || !strings.Contains(v, "@") {
		return errors.New("must be a plain e-mail address")
	}
	c.MailFrom = v
	return nil
}

func setStop(to *time.Duration, v string) error {
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Second || d > 5*time.Minute {
		return errors.New("must be a duration between 1s and 5m")
	}
	*to = d
	return nil
}

func setTimeZone(c *Config, v string) error {
	loc, err := time.LoadLocation(strings.TrimSpace(v))
	if err != nil {
		return errors.New("must be an IANA time zone such as Europe/Berlin")
	}
	c.TimeZone = loc
	return nil
}

func setCrawlInterval(c *Config, v string) error {
	if v == "0" {
		c.CrawlInterval = 0 // no scheduled crawl (development stacks); "Crawl now" still works
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 30*time.Minute || d > 7*24*time.Hour {
		return errors.New("must be 0 or a duration between 30m and 168h")
	}
	c.CrawlInterval = d
	return nil
}

func setWatchInterval(c *Config, v string) error {
	if v == "0" {
		c.WatchInterval = 0
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 5*time.Minute || d > 6*time.Hour {
		return errors.New("must be 0 or a duration between 5m and 6h")
	}
	c.WatchInterval = d
	return nil
}

func setVAPIDSubject(c *Config, v string) error {
	if v == "" {
		return nil
	}
	if !strings.HasPrefix(v, "mailto:") && !strings.HasPrefix(v, "https://") {
		return errors.New("must be a mailto: or https:// URL")
	}
	c.VAPIDSubject = v
	return nil
}

// LogValue logs harmless fields only.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("http_addr", c.HTTPAddr),
		slog.String("health_addr", c.HealthAddr),
		slog.String("public_url", urlString(c.PublicURL)),
		slog.Bool("database_configured", c.DatabaseURL != ""),
		slog.Bool("runner_secret_set", c.RunnerSecret != ""),
		slog.String("runner_kind", c.RunnerKind),
		slog.String("log_level", c.LogLevel.String()),
		slog.String("log_format", c.LogFormat),
		slog.Bool("egress_proxy_set", c.EgressProxy != nil),
		slog.String("otel_endpoint", urlString(c.OTelEndpoint)),
		slog.Bool("smtp_configured", c.SMTPURL != ""),
		slog.Bool("vapid_configured", c.VAPIDKey != ""),
		slog.Bool("master_key_set", c.MasterKey != ""),
		slog.Bool("language_model", c.AnthropicKey != ""),
		slog.Bool("billing", c.StripeKey != ""),
		slog.Bool("google_sign_in", c.GoogleClientID != ""),
		slog.Bool("old_master_key_set", c.MasterKeyOld != ""),
		slog.String("blob_store", blobScheme(c.BlobURL)),
		slog.Duration("shutdown_timeout", c.ShutdownTimeout),
		slog.Duration("drain_timeout", c.DrainTimeout),
	)
}

func urlString(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.String()
}

func setOTelEndpoint(c *Config, v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("must be an http(s) URL without credentials")
	}
	c.OTelEndpoint = u
	return nil
}

// setKey accepts 32 bytes in base64url (admin gen-secret); the error never shows the value.
func setKey(dst *Secret, v string) error {
	v = strings.TrimRight(strings.TrimSpace(v), "=")
	if v == "" {
		return nil
	}
	if b, err := base64.RawURLEncoding.DecodeString(v); err != nil || len(b) != 32 {
		return errors.New("must be 32 bytes, base64url encoded (admin gen-secret)")
	}
	*dst = Secret(v)
	return nil
}

func setBlobURL(c *Config, v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "file" && u.Scheme != "s3") || u.User != nil {
		return errors.New("must be file:///path or s3://bucket/prefix?endpoint=…, without credentials")
	}
	c.BlobURL = v
	return nil
}

// blobScheme logs only the kind of store.
func blobScheme(v string) string {
	scheme, _, _ := strings.Cut(v, ":")
	return scheme
}

func setBool(dst *bool, v string) error {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "true", "1", "yes", "on":
		*dst = true
	case "false", "0", "no", "off", "":
		*dst = false
	default:
		return errors.New("must be a boolean (true or false)")
	}
	return nil
}

// setPortalSearches reads a comma list of job portals to search; "none" or empty searches none. Indeed and Glassdoor
// answer 403 to every request that is not a disguised browser (#571), so the default is LinkedIn, XING and
// StepStone (#675).
func setPortalSearches(c *Config, v string) error {
	c.PortalSearches = nil
	for _, p := range strings.Split(strings.ToLower(v), ",") {
		switch p = strings.TrimSpace(p); p {
		case "", "none":
		case "linkedin", "xing", "stepstone", "indeed", "glassdoor":
			if !slices.Contains(c.PortalSearches, p) {
				c.PortalSearches = append(c.PortalSearches, p)
			}
		default:
			return fmt.Errorf("unknown job portal %q (linkedin, xing, stepstone, indeed, glassdoor or none)", p)
		}
	}
	return nil
}

func setContractYears(c *Config, v string) error {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 3 || n > 10 {
		return errors.New("must be a number from 3 to 10")
	}
	c.ContractYears = n
	return nil
}

func setApplications(dst *int, v string) error {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 || n > 100000 {
		return errors.New("must be a number from 0 (no limit) to 100000")
	}
	*dst = n
	return nil
}
