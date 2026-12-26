package pgstore_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/application/adapters/pgstore"
)

func pairing(t *testing.T, svc *application.Service, st *pgstore.Store, u uuid.UUID) (application.Device, string, error) {
	t.Helper()
	d := application.NewDevices(svc, st)
	code, _, err := d.Code(t.Context(), u)
	if err != nil {
		return application.Device{}, "", err
	}
	return d.Pair(t.Context(), code, application.Device{Name: "Laptop", System: "windows", Version: "1.0.0"})
}

func pair(t *testing.T, svc *application.Service, st *pgstore.Store, u uuid.UUID) application.Device {
	t.Helper()
	d, _, err := pairing(t, svc, st, u)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDeviceCodes(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	d := application.NewDevices(svc, st)
	u, other := user(t, pool, "max@example.org"), user(t, pool, "erika@example.org")
	laptop := application.Device{Name: "  Max'\n Laptop ", System: "windows", Version: "1.0.0"}

	first, until, err := d.Code(ctx, u)
	if err != nil || len(first) != 9 || !until.Equal(now.Add(application.DeviceCodeFor)) {
		t.Fatalf("code %q until %v, %v", first, until, err)
	}
	code, _, _ := d.Code(ctx, u)
	for what, c := range map[string]string{"replaced": first, "wrong": "AAAA-AAAA", "empty": ""} {
		if _, _, err := d.Pair(ctx, c, laptop); !errors.Is(err, application.ErrDeviceCode) {
			t.Errorf("%s code: %v", what, err)
		}
	}
	x, token, err := d.Pair(ctx, strings.ToLower(strings.ReplaceAll(code, "-", " ")), laptop) // as people type it
	if err != nil || x.UserID != u || x.Name != "Max' Laptop" {
		t.Fatalf("pair: %+v, %v", x, err)
	}
	if _, _, err := d.Pair(ctx, code, laptop); !errors.Is(err, application.ErrDeviceCode) {
		t.Fatalf("a code opened twice: %v", err)
	}
	code, _, _ = d.Code(ctx, u)
	*now = now.Add(application.DeviceCodeFor)
	if _, _, err := d.Pair(ctx, code, laptop); !errors.Is(err, application.ErrDeviceCode) {
		t.Fatalf("an old code opened: %v", err)
	}

	if got, err := d.ByToken(ctx, token); err != nil || got.ID != x.ID || got.UserID != u {
		t.Fatalf("token: %+v, %v", got, err)
	}
	if err := d.Remove(ctx, other, x.ID); !errors.Is(err, application.ErrNoDevice) {
		t.Fatalf("somebody else disconnected it: %v", err)
	}
	if list, err := d.List(ctx, other); err != nil || len(list) != 0 {
		t.Fatalf("somebody else sees it: %v, %v", list, err)
	}
	if err := d.Remove(ctx, u, x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ByToken(ctx, token); !errors.Is(err, application.ErrNoDevice) {
		t.Fatalf("a disconnected computer still gets in: %v", err)
	}

	for range application.MaxDevices {
		pair(t, svc, st, u)
	}
	if _, _, err := d.Code(ctx, u); !errors.Is(err, application.ErrDeviceLimit) {
		t.Fatalf("one computer too many: %v", err)
	}
}

// Where an application goes out from, by the rule of its system and whether the user's computer is there.
func TestDeviceRules(t *testing.T) {
	const server, device, nobody = "server", "device", "nobody"
	for name, c := range map[string]struct {
		rule   application.DeviceRule
		choice application.RunnerChoice
		paired bool
		paused bool
		away   time.Duration
		want   string
	}{
		"any system":                       {rule: application.DeviceAny, paired: true, want: server},
		"preferred, a computer":            {rule: application.DevicePreferred, paired: true, want: device},
		"preferred, back within a day":     {rule: application.DevicePreferred, paired: true, away: 23 * time.Hour, want: device},
		"preferred, gone for a day":        {rule: application.DevicePreferred, paired: true, away: 25 * time.Hour, want: server},
		"preferred, paused":                {rule: application.DevicePreferred, paired: true, paused: true, want: server},
		"preferred, no computer":           {rule: application.DevicePreferred, want: server},
		"only, a computer":                 {rule: application.DeviceOnly, paired: true, want: device},
		"only, no computer":                {rule: application.DeviceOnly, want: nobody},
		"everything from the own computer": {rule: application.DeviceAny, choice: application.RunnerHomeRunner, paired: true, want: device},
	} {
		t.Run(name, func(t *testing.T) {
			pool, st, svc, now := setup(t)
			ctx := t.Context()
			svc.WithDevices(func(context.Context) map[string]application.DeviceRule {
				return map[string]application.DeviceRule{"greenhouse": c.rule}
			})
			d, runs := application.NewDevices(svc, st), application.NewRuns(svc, st)
			u := user(t, pool, "max@example.org")
			if err := svc.SaveSettings(ctx, u, application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 5, RunnerChoice: c.choice}); err != nil {
				t.Fatal(err)
			}
			var dev *application.Device
			if c.paired {
				x := pair(t, svc, st, u)
				if _, err := d.Report(ctx, x, "1.0.1", c.paused); err != nil {
					t.Fatal(err)
				}
				dev = &x
			}
			*now = now.Add(c.away)
			app := queued(t, svc, u, jobAt(t, pool, "https://job-boards.greenhouse.io/firma/jobs/1", "Firma", "firma|1"))
			queue, err := svc.QueueItems(ctx, u)
			if err != nil {
				t.Fatal(err)
			}
			waits, err := d.Waits(ctx, u, c.choice, queue)
			if err != nil || waits.Apps[app] != (c.want == device && c.away > 0) {
				t.Fatalf("waits: %+v, %v", waits, err)
			}
			if offer, err := d.Offer(ctx, u, queue); err != nil || (offer != "") != (!c.paired) {
				t.Fatalf("offer %q, %v", offer, err)
			}

			parked, err := d.LeaveToUser(ctx)
			if err != nil || (parked == 1) != (c.want == nobody) {
				t.Fatalf("left to the user: %d, %v", parked, err)
			}
			got := nobody
			if _, ok, err := runs.Lease(ctx, "server", nil); err != nil {
				t.Fatal(err)
			} else if ok {
				got = server
			}
			if dev != nil && !c.paused { // the program asks for nothing while it is paused
				l, ok, err := runs.Lease(ctx, "device", dev)
				if err != nil {
					t.Fatal(err)
				}
				if ok {
					got = device
					if _, err := runs.Authorize(ctx, l.Token); err != nil {
						t.Fatal(err)
					}
					if err := d.Remove(ctx, u, dev.ID); err != nil {
						t.Fatal(err)
					}
					if _, err := runs.Authorize(ctx, l.Token); !errors.Is(err, application.ErrNoRun) {
						t.Fatalf("the run of a disconnected computer goes on: %v", err)
					}
				}
			}
			if got != c.want {
				t.Fatalf("went out from %s, want %s", got, c.want)
			}
			if c.want != nobody {
				return
			}
			_, reasons, err := svc.List(ctx, u)
			if err != nil || application.StopOf(reasons[app]) != application.StopDevice {
				t.Fatalf("reason %q, %v", reasons[app], err)
			}
			x := pair(t, svc, st, u) // a computer comes: it goes on
			if l, ok, err := runs.Lease(ctx, "device", &x); err != nil || !ok || l.AppID != app {
				t.Fatalf("after the computer was connected: %+v, %v, %v", l, ok, err)
			}
		})
	}
}

func TestDeviceOfferedOnce(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	svc.WithDevices(func(context.Context) map[string]application.DeviceRule {
		return map[string]application.DeviceRule{"ashby": application.DevicePreferred}
	})
	d, u := application.NewDevices(svc, st), user(t, pool, "max@example.org")
	autopilot(t, svc, u)
	if system, err := d.Offer(ctx, u, nil); err != nil || system != "" {
		t.Fatalf("offered without a reason: %q, %v", system, err)
	}
	queued(t, svc, u, jobAt(t, pool, "https://jobs.ashbyhq.com/firma/1", "Firma", "firma|1"))
	l, ok, err := application.NewRuns(svc, st).Lease(ctx, "r1", nil)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	exec(t, pool, "UPDATE runs SET outcome = 'submitted', finished_at = leased_at WHERE id = $1", l.RunID)
	if system, err := d.Offer(ctx, u, nil); err != nil || system != "ashby" {
		t.Fatalf("offer after one went out from the server: %q, %v", system, err)
	}
	if err := d.Offered(ctx, u); err != nil {
		t.Fatal(err)
	}
	if system, err := d.Offer(ctx, u, nil); err != nil || system != "" {
		t.Fatalf("offered again: %q, %v", system, err)
	}
}
