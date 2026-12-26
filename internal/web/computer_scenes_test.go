package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// labDevices are the user's computers of a scene.
type labDevices struct {
	application.DeviceStore
	list    []application.Device
	offered bool
}

func (d *labDevices) Devices(context.Context, uuid.UUID) ([]application.Device, error) {
	return d.list, nil
}

func (d *labDevices) SaveDeviceCode(context.Context, uuid.UUID, []byte, time.Time) error { return nil }

func (d *labDevices) DeviceOffered(context.Context, uuid.UUID) (bool, error) { return d.offered, nil }

func (d *labDevices) SaveDeviceOffered(context.Context, uuid.UUID, time.Time) error {
	d.offered = true
	return nil
}

func (d *labDevices) RemoveDevice(_ context.Context, _, id uuid.UUID) (bool, error) {
	for i, x := range d.list {
		if x.ID == id {
			d.list = append(d.list[:i:i], d.list[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

// computers offers the program: "away" has a computer that was there some hours ago and one that is there but paused,
// "offer" has none yet.
func (s *Server) computers(name string, apps *labApps, uid uuid.UUID, now time.Time) {
	s.Features = views.Features{Mailbox: true, Billing: true, HomeRunner: true, Extension: true}
	s.Operator = labOperator(name, "en", nil)
	s.Public.Base = &url.URL{Scheme: "https", Host: "jobs.example.org"}
	d := &labDevices{}
	if name == "away" {
		d.list = []application.Device{{ID: labID(9001), UserID: uid, Name: "Max' Laptop", System: "windows", Version: "1.4.0", SeenAt: now.Add(-3 * time.Hour)},
			{ID: labID(9002), UserID: uid, Name: "mac-mini.local", System: "macos", Version: "1.4.0", SeenAt: now, Paused: true}}
	}
	for i := range apps.queue { // what is planned for later is not late
		apps.queue[i].FormURL = "https://job-boards.greenhouse.io/firma/jobs/" + strings.Repeat("1", i+1)
		apps.queue[i].StartAt = nil
	}
	s.Apps.WithDevices(func(context.Context) map[string]application.DeviceRule {
		return map[string]application.DeviceRule{"greenhouse": application.DevicePreferred, "ashby": application.DevicePreferred}
	})
	s.Devices = application.NewDevices(s.Apps, d)
}

func shows(t *testing.T, what, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("%s does not show %q", what, w)
		}
	}
}

func TestComputerPages(t *testing.T) {
	offer := newScenery("offer", "en")
	home := offer.get("/", false).Body.String()
	shows(t, "the first page", home, "Better from your own computer", "Greenhouse looks at the internet connection", `action="/settings/computer/later"`)
	page := offer.get("/settings/computer", false).Body.String()
	shows(t, "without a computer", page, "Greenhouse and Ashby look at", "Show a code", "getafjob-device_windows_amd64.exe")
	u := &identity.User{ID: offer.user}
	with := func(h func(http.ResponseWriter, *http.Request, *identity.User)) func(http.ResponseWriter, *http.Request, *identity.User) {
		return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
			h(w, r.WithContext(views.WithFeatures(r.Context(), offer.srv.Features)), u)
		}
	}
	rec := postForm(with(offer.srv.computerCode), u, nil, nil)
	code := regexp.MustCompile(`<code>([A-Z2-9]{4}-[A-Z2-9]{4})</code>`).FindString(rec.Body.String())
	if rec.Code != http.StatusOK || code == "" || rec.Header().Get("Location") != "" {
		t.Fatalf("code: %d %q", rec.Code, code)
	}
	shows(t, "with a code", rec.Body.String(), "<code>jobs.example.org</code>", "/settings/computer/list?n=0")
	if strings.Contains(offer.get("/", false).Body.String(), "Better from your own computer") {
		t.Error("the first page after the offer" + " still shows " + "Better from your own computer")
	}

	away := newScenery("away", "en")
	shows(t, "with computers", away.get("/settings/computer", false).Body.String(), "Max&#39; Laptop", "Last there", "Paused on the computer", "From where it works best", "Connect another computer")
	shows(t, "an application that waits", away.get("/applications/"+away.apps.byKey("next").String(), false).Body.String(), "waits for your computer.", "If it stays off, I send it from here")
	shows(t, "the list", away.get("/applications", false).Body.String(), "Waits for your computer")
	if rec := postForm(func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		r.SetPathValue("id", labID(9001).String())
		away.srv.computerRemove(w, r, u)
	}, u, nil, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("disconnect: %d", rec.Code)
	}
	if strings.Contains(away.get("/settings/computer", false).Body.String(), "Max&#39; Laptop") {
		t.Error("after it is disconnected" + " still shows " + "Max&#39; Laptop")
	}
}
