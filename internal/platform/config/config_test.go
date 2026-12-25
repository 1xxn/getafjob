package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// fakeSource builds an environment with files for tests.
func fakeSource(env map[string]string, files map[string]string) Source {
	return Source{
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		Environ: func() []string {
			out := make([]string, 0, len(env))
			for k, v := range env {
				out = append(out, k+"="+v)
			}
			return out
		},
		Open: func(name string) (io.ReadCloser, error) {
			v, ok := files[name]
			if !ok {
				return nil, fs.ErrNotExist
			}
			return io.NopCloser(strings.NewReader(v)), nil
		},
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(fakeSource(nil, nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HTTPAddr != ":8080" || c.HealthAddr != ":8081" {
		t.Errorf("addrs = %q %q", c.HTTPAddr, c.HealthAddr)
	}
	if c.PublicURL.String() != "https://localhost:8443" {
		t.Errorf("public url = %v", c.PublicURL)
	}
	if c.LogLevel != slog.LevelInfo || c.LogFormat != "json" || c.ShutdownTimeout != 20*time.Second {
		t.Errorf("log/shutdown defaults wrong: %v %q %v", c.LogLevel, c.LogFormat, c.ShutdownTimeout)
	}
	if c.DatabaseURL != "" || c.EgressProxy != nil {
		t.Errorf("optional values set without env")
	}
	if c.EasyApplyEnabled || c.ExtensionEnabled || c.HomeRunnerEnabled || c.NtfyEnabled || c.MailboxEnabled {
		t.Errorf("an operator switch is on by default")
	}
	if c.TimeZone == nil || c.TimeZone.String() != "Europe/Berlin" {
		t.Errorf("TimeZone default = %v, want Europe/Berlin", c.TimeZone)
	}
}

func TestLoadValuesAndFiles(t *testing.T) {
	env := map[string]string{
		"GETAFJOB_HTTP_ADDR":              "127.0.0.1:9000",
		"GETAFJOB_DATABASE_URL":           "postgres://getafjob@postgres:5432/getafjob?sslmode=disable",
		"GETAFJOB_DATABASE_PASSWORD_FILE": "/run/secrets/db_password",
		"GETAFJOB_LOG_LEVEL":              "debug",
		"GETAFJOB_LOG_FORMAT":             "text",
		"GETAFJOB_EGRESS_PROXY":           "http://egress:4750",
		"GETAFJOB_EASY_APPLY_ENABLED":     "true",
		"GETAFJOB_EXTENSION_ENABLED":      "true",
		"GETAFJOB_HOME_RUNNER_ENABLED":    "true",
		"GETAFJOB_NTFY_ENABLED":           "true",
		"GETAFJOB_MAILBOX_ENABLED":        "true",
		"GETAFJOB_SHUTDOWN_TIMEOUT":       "5s",
		"GETAFJOB_HTTP_ADRR":              "typo",
		"OTHER":                           "ignored",
	}
	files := map[string]string{"/run/secrets/db_password": "s3cr3t\r\n"}
	c, err := Load(fakeSource(env, files))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HTTPAddr != "127.0.0.1:9000" {
		t.Errorf("HTTPAddr = %q", c.HTTPAddr)
	}
	if c.DatabasePassword.Reveal() != "s3cr3t" {
		t.Errorf("password from file not trimmed: %q", c.DatabasePassword.Reveal())
	}
	if c.LogLevel != slog.LevelDebug || c.LogFormat != "text" || c.ShutdownTimeout != 5*time.Second {
		t.Errorf("parsed values wrong")
	}
	if c.EgressProxy.Host != "egress:4750" {
		t.Errorf("EgressProxy = %v", c.EgressProxy)
	}
	if !c.EasyApplyEnabled || !c.ExtensionEnabled || !c.HomeRunnerEnabled || !c.NtfyEnabled || !c.MailboxEnabled {
		t.Errorf("an operator switch stayed off")
	}
	if len(c.Unknown) != 1 || c.Unknown[0] != "GETAFJOB_HTTP_ADRR" {
		t.Errorf("Unknown = %v", c.Unknown)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		files map[string]string
		want  string
	}{
		{"both value and file", map[string]string{"GETAFJOB_DATABASE_PASSWORD": "a", "GETAFJOB_DATABASE_PASSWORD_FILE": "/x"}, map[string]string{"/x": "b"}, "both set"},
		{"missing file", map[string]string{"GETAFJOB_DATABASE_PASSWORD_FILE": "/nope"}, nil, "does not exist"},
		{"empty file path", map[string]string{"GETAFJOB_DATABASE_PASSWORD_FILE": ""}, nil, "_FILE is empty"},
		{"huge file", map[string]string{"GETAFJOB_DATABASE_PASSWORD_FILE": "/big"}, map[string]string{"/big": strings.Repeat("x", maxFileSize+1)}, "larger than"},
		{"sign-up without an operator", map[string]string{"GETAFJOB_SIGNUP": "open"}, nil, "GETAFJOB_OPERATOR_NAME"},
		{"plans without the rest", map[string]string{"GETAFJOB_STRIPE_KEY": "sk_x"}, nil, "GETAFJOB_STRIPE_WEBHOOK_SECRET"},
		{"Google without its secret", map[string]string{"GETAFJOB_GOOGLE_CLIENT_ID": "x"}, nil, "belong together"},
		{"a stand-in on a public instance", map[string]string{"GETAFJOB_PUBLIC_URL": "https://jobs.example.org", "GETAFJOB_STRIPE_URL": "http://partners:8070"}, nil, "must be https"},
		{"unknown sign-up", map[string]string{"GETAFJOB_SIGNUP": "yes"}, nil, "closed, waitlist or open"},
		{"bad addr", map[string]string{"GETAFJOB_HTTP_ADDR": "8080"}, nil, "host:port"},
		{"bad public url", map[string]string{"GETAFJOB_PUBLIC_URL": "ftp://x"}, nil, "http(s) URL"},
		{"public url with credentials", map[string]string{"GETAFJOB_PUBLIC_URL": "https://a:b@x"}, nil, "credentials"},
		{"bad db url", map[string]string{"GETAFJOB_DATABASE_URL": "mysql://u:p@h/db"}, nil, "postgres://"},
		{"bad level", map[string]string{"GETAFJOB_LOG_LEVEL": "loud"}, nil, "GETAFJOB_LOG_LEVEL"},
		{"bad format", map[string]string{"GETAFJOB_LOG_FORMAT": "xml"}, nil, "json or text"},
		{"bad proxy", map[string]string{"GETAFJOB_EGRESS_PROXY": "socks5://x:1"}, nil, "http(s) URL"},
		{"bad runner parallel", map[string]string{"GETAFJOB_RUNNER_PARALLEL": "0"}, nil, "1 to 16"},
		{"bad question hold", map[string]string{"GETAFJOB_QUESTION_HOLD": "1h"}, nil, "between 30s and 15m"},
		{"bad timeout", map[string]string{"GETAFJOB_SHUTDOWN_TIMEOUT": "10m"}, nil, "between 1s and 5m"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(fakeSource(tc.env, tc.files))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestErrorsNeverContainSecrets(t *testing.T) {
	// A broken port makes url.Parse fail with the complete URL (including the password).
	env := map[string]string{"GETAFJOB_DATABASE_URL": "postgres://u:hunter2@host:99999999999/db\x7f"}
	_, err := Load(fakeSource(env, nil))
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("error leaks the password: %v", err)
	}
}

func TestSecretIsRedactedEverywhere(t *testing.T) {
	s := Secret("hunter2")
	for _, out := range []string{
		fmt.Sprint(s), fmt.Sprintf("%v %s %#v %q", s, s, s, s), slog.AnyValue(s).Resolve().String(),
	} {
		if strings.Contains(out, "hunter2") {
			t.Errorf("secret leaked: %q", out)
		}
	}
	b, _ := s.MarshalText()
	if string(b) != redacted {
		t.Errorf("MarshalText = %q", b)
	}
	if s.Reveal() != "hunter2" {
		t.Errorf("Reveal = %q", s.Reveal())
	}
	c := Config{DatabaseURL: "postgres://u:hunter2@h/db", DatabasePassword: s}
	var sb strings.Builder
	slog.New(slog.NewTextHandler(&sb, nil)).Info("cfg", "config", c)
	if strings.Contains(sb.String(), "hunter2") {
		t.Errorf("config log leaks secret: %s", sb.String())
	}
}

func TestOpenErrorDoesNotLeakPath(t *testing.T) {
	src := fakeSource(map[string]string{"GETAFJOB_DATABASE_PASSWORD_FILE": "/secret/path"}, nil)
	src.Open = func(string) (io.ReadCloser, error) { return nil, errors.New("open /secret/path: permission denied") }
	_, err := Load(src)
	if err == nil || strings.Contains(err.Error(), "/secret/path") {
		t.Fatalf("err = %v", err)
	}
}

func TestNames(t *testing.T) {
	n := Names()
	if len(n) != len(specs) || n[0] != "GETAFJOB_HTTP_ADDR" {
		t.Fatalf("Names = %v", n)
	}
}

func TestCrawlSettings(t *testing.T) {
	c, err := Load(fakeSource(map[string]string{"GETAFJOB_CRAWL_INTERVAL": "2h"}, nil))
	if err != nil || c.CrawlInterval != 2*time.Hour {
		t.Fatalf("config = %v, %v", c.CrawlInterval, err)
	}
	if d, _ := Load(fakeSource(nil, nil)); d.CrawlInterval != 6*time.Hour {
		t.Fatalf("default = %v", d.CrawlInterval)
	}
	if c, err := Load(fakeSource(map[string]string{"GETAFJOB_CRAWL_INTERVAL": "0"}, nil)); err != nil || c.CrawlInterval != 0 {
		t.Errorf("0 (no scheduled crawl): %v, %v", c.CrawlInterval, err)
	}
	if _, err := Load(fakeSource(map[string]string{"GETAFJOB_CRAWL_INTERVAL": "5m"}, nil)); err == nil ||
		!strings.Contains(err.Error(), "GETAFJOB_CRAWL_INTERVAL") {
		t.Errorf("5m: err = %v", err)
	}
}

func TestWatchSettings(t *testing.T) {
	if d, _ := Load(fakeSource(nil, nil)); d.WatchInterval != 10*time.Minute {
		t.Fatalf("default = %v", d.WatchInterval)
	}
	for v, want := range map[string]time.Duration{"0": 0, "5m": 5 * time.Minute, "1h": time.Hour} {
		if c, err := Load(fakeSource(map[string]string{"GETAFJOB_WATCH_INTERVAL": v}, nil)); err != nil || c.WatchInterval != want {
			t.Errorf("%s: %v, %v", v, c.WatchInterval, err)
		}
	}
	for _, v := range []string{"1m", "7h", "often"} {
		if _, err := Load(fakeSource(map[string]string{"GETAFJOB_WATCH_INTERVAL": v}, nil)); err == nil ||
			!strings.Contains(err.Error(), "GETAFJOB_WATCH_INTERVAL") {
			t.Errorf("%s: err = %v", v, err)
		}
	}
}

func TestMasterKeys(t *testing.T) {
	good := "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	c, err := Load(fakeSource(map[string]string{"GETAFJOB_MASTER_KEY": good + "\n", "GETAFJOB_MASTER_KEY_OLD": good + "="}, nil))
	if err != nil || c.MasterKey.Reveal() != good || c.MasterKeyOld.Reveal() != good {
		t.Fatalf("keys = %v, %v", c.MasterKey, err)
	}
	_, err = Load(fakeSource(map[string]string{"GETAFJOB_MASTER_KEY": "hunter2-too-short"}, nil))
	if err == nil || !strings.Contains(err.Error(), "GETAFJOB_MASTER_KEY") || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunnerSecret(t *testing.T) {
	if _, err := Load(fakeSource(map[string]string{"GETAFJOB_RUNNER_SECRET": "short"}, nil)); err == nil ||
		!strings.Contains(err.Error(), "GETAFJOB_RUNNER_SECRET") {
		t.Fatalf("short secret: %v", err)
	}
	c, err := Load(fakeSource(map[string]string{"GETAFJOB_RUNNER_SECRET": strings.Repeat("s", 43)}, nil))
	if err != nil || c.RunnerSecret.Reveal() != strings.Repeat("s", 43) || c.GatewayAddr != ":8090" {
		t.Fatalf("secret: %v %q", err, c.GatewayAddr)
	}
}

func TestTimeZone(t *testing.T) {
	if c, err := Load(fakeSource(map[string]string{"GETAFJOB_TIMEZONE": "America/New_York"}, nil)); err != nil || c.TimeZone.String() != "America/New_York" {
		t.Fatalf("TimeZone = %v, err %v", c.TimeZone, err)
	}
	if _, err := Load(fakeSource(map[string]string{"GETAFJOB_TIMEZONE": "Mars/Base"}, nil)); err == nil ||
		!strings.Contains(err.Error(), "GETAFJOB_TIMEZONE") {
		t.Fatalf("invalid time zone: err %v", err)
	}
}

// TestConfigDocNamesEveryVariable: docs/configuration.md lists every variable the code reads and none it does not.
func TestConfigDocNamesEveryVariable(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	inDoc := map[string]bool{}
	for _, n := range regexp.MustCompile(`GETAFJOB_[A-Z0-9_]+`).FindAllString(string(doc), -1) {
		inDoc[n] = true
	}
	known := map[string]bool{}
	for _, n := range Names() {
		known[n] = true
		if !inDoc[n] {
			t.Errorf("%s is not in docs/configuration.md", n)
		}
	}
	for n := range inDoc {
		// The GETAFJOB_DEV_ intervals are read by compose.dev.yaml, not by the code.
		if !known[n] && !strings.HasSuffix(n, "_FILE") && n != "GETAFJOB_DEV_CRAWL_INTERVAL" && n != "GETAFJOB_DEV_WATCH_INTERVAL" {
			t.Errorf("docs/configuration.md names %s, which the code does not read", n)
		}
	}
}

func TestPortalSearches(t *testing.T) {
	if d, _ := Load(fakeSource(nil, nil)); strings.Join(d.PortalSearches, ",") != "linkedin,xing,stepstone" {
		t.Errorf("default = %v", d.PortalSearches)
	}
	for v, want := range map[string]string{"linkedin, Indeed,linkedin": "linkedin,indeed", "none": "", "": "", "glassdoor": "glassdoor"} {
		c, err := Load(fakeSource(map[string]string{"GETAFJOB_PORTAL_SEARCHES": v}, nil))
		if err != nil || strings.Join(c.PortalSearches, ",") != want {
			t.Errorf("%q: %v, %v; want %q", v, c.PortalSearches, err, want)
		}
	}
	if _, err := Load(fakeSource(map[string]string{"GETAFJOB_PORTAL_SEARCHES": "monster"}, nil)); err == nil {
		t.Error("unknown portal accepted")
	}
}

func TestAnswerModel(t *testing.T) {
	load := func(kv ...string) (Config, error) {
		env := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			env[Prefix+kv[i]] = kv[i+1]
		}
		return Load(Source{LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	}
	c, err := load()
	if err != nil || c.AnthropicKey != "" || c.AnswerModel != "claude-opus-5-6" || c.AnswerEffort != "medium" || !c.AnswerFallbacks {
		t.Errorf("defaults: %q %q %v, %v", c.AnswerModel, c.AnswerEffort, c.AnswerFallbacks, err)
	}
	c, err = load("ANTHROPIC_API_KEY", " key-1 ", "ANSWER_MODEL", "claude-sonnet-5-6", "ANSWER_EFFORT", "High", "ANSWER_FALLBACKS", "off")
	if err != nil || c.AnthropicKey.Reveal() != "key-1" || c.AnswerModel != "claude-sonnet-5-6" || c.AnswerEffort != "high" || c.AnswerFallbacks {
		t.Errorf("set: %+v, %v", c, err)
	}
	for _, bad := range [][2]string{{"ANTHROPIC_API_KEY", "a secret b"}, {"ANSWER_MODEL", "gpt"}, {"ANSWER_MODEL", ""}, {"ANSWER_EFFORT", "ultra"}, {"ANSWER_FALLBACKS", "maybe"}} {
		if _, err := load(bad[0], bad[1]); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s=%q: %v", bad[0], bad[1], err)
		}
	}
}
