package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// DeviceRule says from where applications to a system go out.
type DeviceRule string

// Device rules. Systems that look at the address an application comes from take several people behind one for fraud.
const (
	DeviceAny       DeviceRule = "any"       // from the server
	DevicePreferred DeviceRule = "preferred" // from the user's own computer while there is one, else from the server
	DeviceOnly      DeviceRule = "only"      // from the user's own computer or by hand
)

// DeviceRules are the rules there are, in the order the console offers them.
var DeviceRules = []DeviceRule{DeviceAny, DevicePreferred, DeviceOnly}

// Limits of the devices.
const (
	DeviceAway    = 24 * time.Hour   // applications wait for a computer that was there within this time
	DeviceOnline  = 3 * time.Minute  // the program reports every half minute
	BrowserOnline = 12 * time.Minute // the extension every minute, every fifth when nothing is queued
	DeviceCodeFor = 10 * time.Minute
	MaxDevices    = 5
	offerWindow   = 30 * 24 * time.Hour
)

// Errors of the devices.
var (
	ErrDeviceCode  = errors.New("the code is wrong or no longer valid")
	ErrDeviceLimit = errors.New("too many computers are connected")
	ErrNoDevice    = errors.New("no such computer")
)

// NoDevice is the reason of an application to a system that only takes it from the user's own computer.
const NoDevice = "device: the system takes applications only from the user's own computer"

// DeviceKind says what a device is.
type DeviceKind string

// Device kinds.
const (
	DeviceProgram   DeviceKind = "program"
	DeviceExtension DeviceKind = "extension" // of the browser; it sends only to systems with Extension
)

// Device is a program on a user's computer, or the extension in their browser, that sends for them.
type Device struct {
	Kind            DeviceKind
	ID, UserID      uuid.UUID
	Name            string // of the computer
	System          string // windows, macos, linux or chromeos
	Version         string
	Created, SeenAt time.Time
	Paused          bool
}

// Online reports whether the device asked for work a moment ago.
func (d Device) Online(now time.Time) bool {
	if d.Kind == DeviceExtension {
		return now.Sub(d.SeenAt) < BrowserOnline
	}
	return now.Sub(d.SeenAt) < DeviceOnline
}

// DeviceWork is the application a device worked on last.
type DeviceWork struct {
	Title, Company string
	State          State
	At             time.Time
	Running        bool
}

// DeviceStore keeps the devices. Codes, tokens and applications without a device are looked up in the system role.
type DeviceStore interface {
	SaveDeviceCode(ctx context.Context, userID uuid.UUID, hash []byte, until time.Time) error
	// PairDevice redeems a code once. ErrDeviceCode when there is none, ErrDeviceLimit from most devices on.
	PairDevice(ctx context.Context, code []byte, d Device, token []byte, most int) (Device, error)
	// DeviceByToken returns ErrNoDevice for an unknown token and for an account that may not send.
	DeviceByToken(ctx context.Context, token []byte) (Device, error)
	SeeDevice(ctx context.Context, d Device) error
	Devices(ctx context.Context, userID uuid.UUID) ([]Device, error)
	RemoveDevice(ctx context.Context, userID, id uuid.UUID) (bool, error)
	LastOfDevice(ctx context.Context, d Device) (*DeviceWork, error)
	// WithoutDevice lists queued applications to the systems (SystemIndex) of users whose computer was not there since away.
	WithoutDevice(ctx context.Context, systems map[string]System, now, away time.Time) ([]Ref, error)
	DeviceOffered(ctx context.Context, userID uuid.UUID) (bool, error)
	SaveDeviceOffered(ctx context.Context, userID uuid.UUID, at time.Time) error
	// SentFromServer is the system the server last sent one of the user's applications to, of systems; "" for none.
	SentFromServer(ctx context.Context, userID uuid.UUID, systems []string, since time.Time) (string, error)
}

// Devices connects the users' own computers and knows what waits for them.
type Devices struct {
	apps  *Service
	store DeviceStore
}

// NewDevices returns the devices on top of the application service, which knows the rules (WithDevices).
func NewDevices(apps *Service, store DeviceStore) *Devices { return &Devices{apps: apps, store: store} }

// WithDevices sets the rule per system (System.Key); systems without one, and all while there is no fn: DeviceAny.
func (s *Service) WithDevices(fn func(ctx context.Context) map[string]DeviceRule) *Service {
	s.deviceRules = fn
	return s
}

// systems are the systems with the rules in force.
func (s *Service) systems(ctx context.Context) []System {
	if s.deviceRules == nil {
		return Systems
	}
	rules := s.deviceRules(ctx)
	out := slices.Clone(Systems)
	for i := range out {
		if r := rules[out[i].Key]; r != DeviceAny {
			out[i].Device = r
		}
	}
	return out
}

// codeLetters leaves out what looks alike.
const codeLetters = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

const codeLength = 8

func newDeviceCode() string {
	out := make([]byte, 0, codeLength)
	b := make([]byte, 1)
	for len(out) < codeLength {
		_, _ = rand.Read(b)
		if n := int(b[0]); n < 256/len(codeLetters)*len(codeLetters) { // the rest would favor the first letters
			out = append(out, codeLetters[n%len(codeLetters)])
		}
	}
	return string(out)
}

func deviceCodeHash(code string) []byte {
	code = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, code)
	h := sha256.Sum256([]byte("device code " + code))
	return h[:]
}

// Code returns a new code that connects one computer within DeviceCodeFor; an earlier one no longer works.
func (d *Devices) Code(ctx context.Context, userID uuid.UUID) (string, time.Time, error) {
	have, err := d.store.Devices(ctx, userID)
	if err != nil {
		return "", time.Time{}, err
	}
	if len(have) >= MaxDevices {
		return "", time.Time{}, ErrDeviceLimit
	}
	code, until := newDeviceCode(), d.apps.now().Add(DeviceCodeFor)
	if err := d.store.SaveDeviceCode(ctx, userID, deviceCodeHash(code), until); err != nil {
		return "", time.Time{}, err
	}
	return code[:codeLength/2] + "-" + code[codeLength/2:], until, nil
}

// Pair connects a computer with a code and returns its token, which is shown only here. What waited for a computer goes on.
func (d *Devices) Pair(ctx context.Context, code string, x Device) (Device, string, error) {
	x.Name = strings.Join(strings.Fields(strings.ToValidUTF8(x.Name, "")), " ")
	if x.Name == "" {
		x.Name = x.System
	}
	for utf8.RuneCountInString(x.Name) > 60 {
		_, n := utf8.DecodeLastRuneInString(x.Name)
		x.Name = x.Name[:len(x.Name)-n]
	}
	if !slices.Contains([]string{"windows", "macos", "linux", "chromeos"}, x.System) || len(x.Version) > 40 {
		return Device{}, "", fmt.Errorf("%w: system or version", ErrInvalidSettings)
	}
	if x.Kind == "" {
		x.Kind = DeviceProgram
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := "gaj_dev_" + hex.EncodeToString(b)
	x.Created = d.apps.now()
	x.SeenAt = x.Created
	x, err := d.store.PairDevice(ctx, deviceCodeHash(code), x, tokenHash(token), MaxDevices)
	if err != nil {
		return Device{}, "", err
	}
	return x, token, d.back(ctx, x.UserID)
}

// back queues what was left to the user because no computer was there.
func (d *Devices) back(ctx context.Context, userID uuid.UUID) error {
	_, err := d.apps.requeue(ctx, userID, StopDevice, Change{Actor: ActorSystem, Detail: map[string]any{"via": "device"}})
	return err
}

// ByToken returns the device of a token, ErrNoDevice when it was disconnected.
func (d *Devices) ByToken(ctx context.Context, token string) (Device, error) {
	if !strings.HasPrefix(token, "gaj_dev_") || len(token) > 100 {
		return Device{}, ErrNoDevice
	}
	return d.store.DeviceByToken(ctx, tokenHash(token))
}

// Report notes that a device is there and returns what it worked on last (nil: nothing yet).
func (d *Devices) Report(ctx context.Context, x Device, version string, paused bool) (*DeviceWork, error) {
	now := d.apps.now()
	away := now.Sub(x.SeenAt) > DeviceAway
	x.SeenAt, x.Paused = now, paused
	if len(version) <= 40 {
		x.Version = version
	}
	if err := d.store.SeeDevice(ctx, x); err != nil {
		return nil, err
	}
	if away {
		if err := d.back(ctx, x.UserID); err != nil {
			return nil, err
		}
	}
	return d.store.LastOfDevice(ctx, x)
}

// List returns the user's computers, the first connected first.
func (d *Devices) List(ctx context.Context, userID uuid.UUID) ([]Device, error) {
	return d.store.Devices(ctx, userID)
}

// Remove disconnects a computer at once: its token and the tokens of its runs open nothing any more.
func (d *Devices) Remove(ctx context.Context, userID, id uuid.UUID) error {
	ok, err := d.store.RemoveDevice(ctx, userID, id)
	if err == nil && !ok {
		return ErrNoDevice
	}
	return err
}

// DeviceWait says which queued applications wait for the user's computer.
type DeviceWait struct {
	Apps  map[uuid.UUID]bool
	Until time.Time // then the server sends them instead; zero: they wait until the computer is back
}

// Waits looks through the user's queue. Nothing waits while a computer is there, and what is planned for later is not late.
func (d *Devices) Waits(ctx context.Context, userID uuid.UUID, choice RunnerChoice, queue []QueueItem) (DeviceWait, error) {
	var out DeviceWait
	if len(queue) == 0 || choice == RunnerExtension {
		return out, nil
	}
	have, err := d.store.Devices(ctx, userID)
	if err != nil {
		return out, err
	}
	now := d.apps.now()
	type presence struct {
		online bool
		until  time.Time // the server waits so long for it
	}
	var program, browser presence
	for _, x := range have {
		p := &program
		if x.Kind == DeviceExtension {
			p = &browser
		}
		if x.Paused {
			continue
		}
		p.online = p.online || x.Online(now)
		if until := x.SeenAt.Add(DeviceAway); until.After(p.until) {
			p.until = until
		}
	}
	index := SystemIndex(d.apps.systems(ctx))
	for _, q := range queue {
		if q.StartAt != nil && q.StartAt.After(now) || q.NoPlace || q.Paused {
			continue
		}
		rule, there := systemOf(index, q.FormURL, q.Source).Device, program
		if rule != "" && byExtension(index, q.FormURL, q.Source) {
			there.online = there.online || browser.online
			if browser.until.After(there.until) {
				there.until = browser.until
			}
		}
		if there.online || choice != RunnerHomeRunner && (rule == "" || !there.until.After(now)) {
			continue
		}
		if out.Apps == nil {
			out.Apps = map[uuid.UUID]bool{}
		}
		out.Apps[q.ID] = true
		if choice != RunnerHomeRunner && there.until.After(out.Until) {
			out.Until = there.until
		}
	}
	return out, nil
}

// LeaveToUser hands applications to the users that only their own computer may send, where none was there within
// DeviceAway. It returns how many.
func (d *Devices) LeaveToUser(ctx context.Context) (int, error) {
	strict := slices.DeleteFunc(slices.Clone(d.apps.systems(ctx)), func(s System) bool { return s.Device != DeviceOnly })
	if len(strict) == 0 {
		return 0, nil
	}
	now := d.apps.now()
	refs, err := d.store.WithoutDevice(ctx, SystemIndex(strict), now, now.Add(-DeviceAway))
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, r := range refs {
		switch _, err := d.apps.Fire(ctx, r.UserID, r.ID, EvPark, ActorSystem, map[string]any{"reason": NoDevice}); {
		case err == nil:
			n++
		case !errors.Is(err, ErrTransition) && !errors.Is(err, ErrConflict): // it moved on meanwhile
			errs = append(errs, err)
		}
	}
	return n, errors.Join(errs...)
}

// Offer names the system because of which the program for the own computer helps the user: one of their applications to
// it waits, or went out from the server. "" when there is none, when they have a computer, or when they saw the offer.
func (d *Devices) Offer(ctx context.Context, userID uuid.UUID, queue []QueueItem) (string, error) {
	index := SystemIndex(slices.DeleteFunc(d.apps.systems(ctx), func(s System) bool { return s.Device == "" }))
	if len(index) == 0 {
		return "", nil
	}
	if seen, err := d.store.DeviceOffered(ctx, userID); err != nil || seen {
		return "", err
	}
	if have, err := d.store.Devices(ctx, userID); err != nil || len(have) > 0 {
		return "", err
	}
	for _, q := range queue {
		if s := systemOf(index, q.FormURL, q.Source); s.Key != "" {
			return s.Key, nil
		}
	}
	keys := make([]string, 0, len(index))
	for _, s := range index {
		keys = append(keys, s.Key)
	}
	return d.store.SentFromServer(ctx, userID, keys, d.apps.now().Add(-offerWindow))
}

// Offered notes that the user has seen the offer; it does not come back.
func (d *Devices) Offered(ctx context.Context, userID uuid.UUID) error {
	return d.store.SaveDeviceOffered(ctx, userID, d.apps.now())
}

// Systems are the keys of the systems that get applications from the user's own computer.
func (d *Devices) Systems(ctx context.Context) []string {
	var out []string
	for _, s := range d.apps.systems(ctx) {
		if s.Device != "" {
			out = append(out, s.Key)
		}
	}
	return out
}
