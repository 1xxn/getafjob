package operator

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Ways to get an account.
const (
	SignUpClosed   = "closed"
	SignUpWaitlist = "waitlist"
	SignUpOpen     = "open"
)

// Features the operator switches while the service runs.
const (
	FeatureExtension  = "extension"
	FeatureHomeRunner = "home_runner"
	FeatureNtfy       = "ntfy"
	FeatureMailbox    = "mailbox"
	FeatureEasyApply  = "easy_apply"
)

// Features and Sources are the switches there are, in the order the console shows them.
var (
	Features = []string{FeatureExtension, FeatureHomeRunner, FeatureNtfy, FeatureMailbox, FeatureEasyApply}
	Sources  = []string{"linkedin", "xing", "stepstone"}
)

// From where applications to a system go out: from the server, from the user's own computer while there is one, or only
// from there.
const (
	DeviceAny       = "any"
	DevicePreferred = "preferred"
	DeviceOnly      = "only"
)

// DeviceRules are the choices per system, Systems the application systems that have one.
var (
	DeviceRules = []string{DeviceAny, DevicePreferred, DeviceOnly}
	Systems     = []string{"greenhouse", "lever", "ashby", "workday", "smartrecruiters", "successfactors", "personio", "workable", "recruitee", "teamtailor",
		"icims", "softgarden", "join", "rexx", "dvinci", "onlyfy", "umantis", "concludis", "coveto", "heyrecruit"}
)

// Settings are what the operator changes while the service runs. The environment gives the defaults, a stored value wins.
type Settings struct {
	SignUp        string // closed, waitlist or open
	MaxAccounts   int    // from this many accounts on, sign-ups go to the waitlist; 0: no cap
	SignUpsPerDay int    // from this many new accounts in 24 hours on, the same; 0: no cap
	FreePerMonth  int    // applications in 30 days without a plan; 0: no limit
	FirstMonth    int    // the same in the first 30 days of an account; 0: as in every month
	ContractYears int    // how long the record of the contracts of a deleted account stays
	Features      map[string]bool
	Sources       map[string]bool   // job portals that are searched
	Devices       map[string]string // per system one of DeviceRules; nothing: DeviceAny
	Operator      Texts
}

// Texts name the operator in the imprint, the terms and the mails. Several lines are separated by semicolons.
type Texts struct {
	Name, Address, Email, Phone, Details, Processors string
}

// Known reports whether strangers can see whom they give their data to.
func (t Texts) Known() bool { return t.Name != "" && t.Address != "" && t.Email != "" }

// Stored is a setting the operator changed.
type Stored struct {
	Key    string
	Value  json.RawMessage // nil: gone, the default holds again
	At     time.Time
	By     *uuid.UUID
	ByName string
}

// Setting is one row of the settings page: where its value comes from.
type Setting struct {
	Key     string // sign_up, max_accounts, feature.extension, source.xing, operator.name ...
	Value   any
	Default any
	Env     string // name of the environment variable behind the default; empty: none
	Changed *Change
}

// Change says who changed a setting last; nil: the default holds.
type Change struct {
	At   time.Time
	By   *uuid.UUID
	Name string
}

// ServerSetting is what only the server can change.
type ServerSetting struct {
	Name string // of the environment variable
	Set  bool
}

// Current are the settings in force with where each comes from.
type Current struct {
	Settings
	Rows   []Setting
	Server []ServerSetting
}

// On reports whether a feature is switched on; when the settings cannot be read, as they were last.
func (s *Service) On(feature string) func(context.Context) bool {
	return func(ctx context.Context) bool {
		c, _ := s.Settings(ctx)
		return c.Features[feature]
	}
}

// Searched are the job portals switched on.
func (s *Service) Searched(ctx context.Context) []string {
	c, _ := s.Settings(ctx)
	return slices.DeleteFunc(slices.Clone(Sources), func(n string) bool { return !c.Sources[n] })
}

// settingsFor is how long a read holds; a change on another process shows within that time.
const settingsFor = 10 * time.Second

// Settings returns what is in force, at most 30 seconds old. When the database does not answer it returns the last known
// settings (the defaults before the first read) with the error.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	c, err := s.Current(ctx)
	return c.Settings, err
}

// Current returns the settings with where each value comes from.
func (s *Service) Current(ctx context.Context) (Current, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.read.IsZero() && s.now().Sub(s.read) < settingsFor {
		return s.cached.clone(), nil
	}
	rows, err := s.store.Settings(ctx)
	if err != nil {
		if s.read.IsZero() {
			return s.current(nil), err
		}
		return s.cached.clone(), err
	}
	s.cached, s.read = s.current(rows), s.now()
	return s.cached.clone(), nil
}

func (s *Service) current(rows []Stored) Current {
	c := Current{Settings: s.apply(rows), Server: s.o.Server}
	stored := map[string]Stored{}
	for _, r := range rows {
		stored[r.Key] = r
	}
	d := s.o.Defaults.clone()
	for _, f := range fields {
		x := Setting{Key: f.key, Value: f.get(&c.Settings), Default: f.get(&d), Env: s.o.Names[f.key]}
		if r, ok := stored[f.key]; ok {
			x.Changed = &Change{At: r.At, By: r.By, Name: r.ByName}
		}
		c.Rows = append(c.Rows, x)
	}
	return c
}

func (c Current) clone() Current { c.Settings = c.Settings.clone(); return c }

// clone copies the maps and fills in the switches that are missing, so that every one has a value.
func (x Settings) clone() Settings {
	full := func(m map[string]bool, names []string) map[string]bool {
		out := make(map[string]bool, len(names))
		for _, n := range names {
			out[n] = m[n]
		}
		return out
	}
	x.Features, x.Sources = full(x.Features, Features), full(x.Sources, Sources)
	devices := make(map[string]string, len(Systems))
	for _, n := range Systems {
		devices[n] = cmp.Or(x.Devices[n], DeviceAny)
	}
	x.Devices = devices
	return x
}

// apply puts the stored values over the defaults. A value of an earlier version that no longer fits is left out.
func (s *Service) apply(rows []Stored) Settings {
	out := s.o.Defaults.clone()
	for _, r := range rows {
		if f, ok := fieldByKey(r.Key); ok {
			_ = f.set(&out, r.Value)
		}
	}
	return out
}

// field is one setting: how it is read from and written to Settings.
type field struct {
	key string
	get func(*Settings) any
	set func(*Settings, json.RawMessage) error
}

func value[T comparable](key string, at func(*Settings) *T) field {
	return field{key: key, get: func(x *Settings) any { return *at(x) }, set: func(x *Settings, v json.RawMessage) error {
		var t T
		if err := json.Unmarshal(v, &t); err != nil {
			return err
		}
		*at(x) = t
		return nil
	}}
}

func flag(key, name string, of func(*Settings) map[string]bool) field {
	return field{key: key, get: func(x *Settings) any { return of(x)[name] }, set: func(x *Settings, v json.RawMessage) error {
		var on bool
		if err := json.Unmarshal(v, &on); err != nil {
			return err
		}
		of(x)[name] = on
		return nil
	}}
}

// fields are all settings in the order of the page.
var fields = func() []field {
	out := []field{
		value("sign_up", func(x *Settings) *string { return &x.SignUp }),
		value("max_accounts", func(x *Settings) *int { return &x.MaxAccounts }),
		value("sign_ups_per_day", func(x *Settings) *int { return &x.SignUpsPerDay }),
		value("free_per_month", func(x *Settings) *int { return &x.FreePerMonth }),
		value("first_month", func(x *Settings) *int { return &x.FirstMonth }),
		value("contract_years", func(x *Settings) *int { return &x.ContractYears }),
	}
	for _, n := range Features {
		out = append(out, flag("feature."+n, n, func(x *Settings) map[string]bool { return x.Features }))
	}
	for _, n := range Sources {
		out = append(out, flag("source."+n, n, func(x *Settings) map[string]bool { return x.Sources }))
	}
	for _, n := range Systems {
		out = append(out, field{key: "device." + n, get: func(x *Settings) any { return x.Devices[n] }, set: func(x *Settings, v json.RawMessage) error {
			var rule string
			if err := json.Unmarshal(v, &rule); err != nil {
				return err
			}
			if !slices.Contains(DeviceRules, rule) {
				return &InvalidError{"device." + n, ReasonUnknown}
			}
			x.Devices[n] = rule
			return nil
		}})
	}
	return append(out,
		value("operator.name", func(x *Settings) *string { return &x.Operator.Name }),
		value("operator.address", func(x *Settings) *string { return &x.Operator.Address }),
		value("operator.email", func(x *Settings) *string { return &x.Operator.Email }),
		value("operator.phone", func(x *Settings) *string { return &x.Operator.Phone }),
		value("operator.details", func(x *Settings) *string { return &x.Operator.Details }),
		value("operator.processors", func(x *Settings) *string { return &x.Operator.Processors }))
}()

func fieldByKey(key string) (field, bool) {
	i := slices.IndexFunc(fields, func(f field) bool { return f.key == key })
	if i < 0 {
		return field{}, false
	}
	return fields[i], true
}

// Bounds of the settings.
const (
	maxAccounts = 1_000_000
	maxPerMonth = 100_000
	maxText     = 1000
	// A claim from a contract runs out after three years; nothing in the law asks for more than ten.
	minYears, maxYears = 3, 10
)

// check refuses what the service could not work with.
func (s *Service) check(x Settings) error {
	if !slices.Contains([]string{SignUpClosed, SignUpWaitlist, SignUpOpen}, x.SignUp) {
		return &InvalidError{"sign_up", ReasonUnknown}
	}
	for _, n := range []struct {
		key      string
		n, limit int
	}{{"max_accounts", x.MaxAccounts, maxAccounts}, {"sign_ups_per_day", x.SignUpsPerDay, maxAccounts},
		{"free_per_month", x.FreePerMonth, maxPerMonth}, {"first_month", x.FirstMonth, maxPerMonth}} {
		if n.n < 0 || n.n > n.limit {
			return &InvalidError{n.key, ReasonRange}
		}
	}
	if x.ContractYears < minYears || x.ContractYears > maxYears {
		return &InvalidError{"contract_years", ReasonRange}
	}
	for _, m := range []struct {
		key   string
		have  map[string]bool
		known []string
	}{{"feature.", x.Features, Features}, {"source.", x.Sources, Sources}} {
		for n := range m.have {
			if !slices.Contains(m.known, n) {
				return &InvalidError{m.key + n, ReasonUnknown}
			}
		}
	}
	for n, rule := range x.Devices {
		if !slices.Contains(Systems, n) || !slices.Contains(DeviceRules, rule) {
			return &InvalidError{"device." + n, ReasonUnknown}
		}
	}
	for _, f := range fields {
		if t, ok := f.get(&x).(string); ok && len(t) > maxText {
			return &InvalidError{f.key, ReasonRange}
		}
	}
	if x.Operator.Email != "" && !strings.Contains(x.Operator.Email, "@") {
		return &InvalidError{"operator.email", ReasonUnknown}
	}
	// Strangers must see whom they give their data to, and get in by a link in a mail. Whoever pays needs a partner.
	if (x.SignUp != SignUpClosed || s.o.Billing) && !x.Operator.Known() {
		return &InvalidError{"sign_up", ReasonOperator}
	}
	if x.SignUp == SignUpOpen && !s.o.Mail {
		return &InvalidError{"sign_up", ReasonMail}
	}
	return nil
}

// CodeSettings is the entry of a change; its details hold the old and the new value of each setting.
const CodeSettings = "admin.settings_changed"

// Change saves what change makes different and writes the log. actor is uuid.Nil on the command line.
func (s *Service) Change(ctx context.Context, actor uuid.UUID, change func(*Settings) error) error {
	return s.save(ctx, actor, func(rows []Stored) ([]Stored, map[string]any, error) {
		before := s.apply(rows)
		after := before.clone()
		if err := change(&after); err != nil {
			return nil, nil, err
		}
		// A switch nobody knows would vanish without a word.
		if err := s.check(after); err != nil {
			return nil, nil, err
		}
		var out []Stored
		details := map[string]any{}
		for _, f := range fields {
			a, b := f.get(&before), f.get(&after)
			if a == b {
				continue
			}
			v, err := json.Marshal(b)
			if err != nil {
				return nil, nil, err
			}
			out, details[f.key] = append(out, Stored{Key: f.key, Value: v}), logged(f.key, a, b)
		}
		return out, details, nil
	})
}

// Reset gives a setting back to its default.
func (s *Service) Reset(ctx context.Context, actor uuid.UUID, key string) error {
	f, ok := fieldByKey(key)
	if !ok {
		return &InvalidError{key, ReasonUnknown}
	}
	return s.save(ctx, actor, func(rows []Stored) ([]Stored, map[string]any, error) {
		i := slices.IndexFunc(rows, func(r Stored) bool { return r.Key == key })
		if i < 0 {
			return nil, nil, nil
		}
		before := s.apply(rows)
		after := s.apply(slices.Delete(slices.Clone(rows), i, i+1))
		if err := s.check(after); err != nil {
			return nil, nil, err
		}
		return []Stored{{Key: key}}, map[string]any{key: logged(key, f.get(&before), f.get(&after)), "default": true}, nil
	})
}

// logged is what the log says about a changed value. Texts of the operator hold an address, so only that they changed.
func logged(key string, from, to any) any {
	if strings.HasPrefix(key, "operator.") {
		return "changed"
	}
	return map[string]any{"from": from, "to": to}
}

func (s *Service) save(ctx context.Context, actor uuid.UUID, change func([]Stored) ([]Stored, map[string]any, error)) error {
	now := s.now()
	err := s.store.ChangeSettings(ctx, known(actor), now, func(rows []Stored) ([]Stored, Entry, error) {
		out, details, err := change(rows)
		return out, s.entry(Entry{Actor: known(actor), Code: CodeSettings, Details: details}), err
	})
	s.mu.Lock()
	s.read = time.Time{} // the next read sees it
	s.mu.Unlock()
	return err
}

// dayWindow is the span of SignUpsPerDay.
const dayWindow = 24 * time.Hour

// SignUpNow is what a visitor can do right now: the setting, and the waitlist once a cap is reached. When the caps
// cannot be checked nobody is turned away for good: the waitlist takes them.
func (s *Service) SignUpNow(ctx context.Context) (string, error) {
	c, err := s.Settings(ctx)
	if c.SignUp != SignUpOpen || c.MaxAccounts == 0 && c.SignUpsPerDay == 0 {
		return c.SignUp, err
	}
	full, ferr := s.full(ctx, c)
	if full || ferr != nil {
		return SignUpWaitlist, errors.Join(err, ferr)
	}
	return c.SignUp, err
}

// full reports whether a cap on accounts is reached.
func (s *Service) full(ctx context.Context, c Settings) (bool, error) {
	now := s.now()
	all, fresh, err := s.store.Accounts(ctx, now.Add(-dayWindow), now)
	return c.MaxAccounts > 0 && all >= c.MaxAccounts || c.SignUpsPerDay > 0 && fresh >= c.SignUpsPerDay, err
}
