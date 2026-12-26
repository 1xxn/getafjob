package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The user's own browser: the extension that sends from there, or the program, and what waits for one.

// downloads are the programs of the newest release (.goreleaser.yaml).
const downloadBase = "https://github.com/1xxn/getafjob/releases/latest/download/getafjob-device_"

var downloads = []views.Download{
	{System: "windows", URL: downloadBase + "windows_amd64.exe"},
	{System: "macos", URL: downloadBase + "macos_arm64.zip"},
	{System: "macos", Kind: "_intel", URL: downloadBase + "macos_amd64.zip"},
	{System: "linux", URL: downloadBase + "linux_amd64.tar.gz"},
	{System: "linux", Kind: "_arm", URL: downloadBase + "linux_arm64.tar.gz"},
}

// systemOf is the system of a browser the program runs on, "" for phones and unknown ones.
func systemOf(agent string) string {
	for _, x := range [][2]string{{"iPhone", ""}, {"iPad", ""}, {"Android", ""}, {"CrOS", ""}, {"Windows", "windows"}, {"Macintosh", "macos"}, {"Linux", "linux"}} {
		if strings.Contains(agent, x[0]) {
			return x[1]
		}
	}
	return ""
}

func (s *Server) hasDevices(ctx context.Context) bool {
	return s.Devices != nil && s.features(ctx).HomeRunner
}

// connects reports whether there is something to connect: the extension also saves jobs and fills in forms.
func (s *Server) connects(ctx context.Context) bool {
	return s.hasDevices(ctx) || s.Devices != nil && s.features(ctx).Extension
}

func (s *Server) computerData(r *http.Request, u *identity.User) (views.ComputerData, error) {
	ctx := r.Context()
	if !s.connects(ctx) {
		return views.ComputerData{}, nil
	}
	d := views.ComputerData{On: true, Sends: s.hasDevices(ctx), Others: downloads, Phone: systemOf(r.UserAgent()) == ""}
	if s.ExtensionURL != nil {
		d.Store = s.ExtensionURL.String()
	}
	system := systemOf(r.UserAgent())
	for _, x := range downloads {
		if x.System == system {
			d.Yours = x
			break
		}
	}
	if s.Public.Base != nil {
		d.Address = s.Public.Base.Host
	}
	for _, k := range s.Devices.Systems(ctx) {
		d.Systems = append(d.Systems, application.SystemName(k))
	}
	list, err := s.Devices.List(ctx, u.ID)
	d.Computers, d.Most = computerRows(list), len(list) >= application.MaxDevices
	return d, err
}

func computerRows(list []application.Device) []views.ComputerRow {
	out := make([]views.ComputerRow, 0, len(list))
	for _, x := range list {
		out = append(out, views.ComputerRow{ID: x.ID.String(), Name: x.Name, Kind: string(x.Kind), System: x.System, Version: x.Version, Seen: x.SeenAt,
			Online: x.Online(time.Now()), Paused: x.Paused})
	}
	return out
}

// computerCode shows a new code in the answer itself, never in a URL.
func (s *Server) computerCode(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || !s.connects(r.Context()) {
		s.notFound(w, r, u)
		return
	}
	code, until, err := s.Devices.Code(r.Context(), u.ID)
	if errors.Is(err, application.ErrDeviceLimit) {
		s.flash(w, "flash.computer.limit")
		http.Redirect(w, r, "/settings/computer", http.StatusSeeOther)
		return
	}
	if err == nil {
		err = s.Devices.Offered(r.Context(), u.ID)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if r.Header.Get("Accept") == "application/json" { // the extension, after a click on it (extension/connect.js)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code})
		return
	}
	s.renderSettings(w, r, u, http.StatusOK, "computer", func(d *views.SettingsData) { d.Computer.Code, d.Computer.Until = code, until })
}

// computerList is the list alone, while a code is open; once a computer is connected the page starts over without the code.
func (s *Server) computerList(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || !s.connects(r.Context()) {
		s.notFound(w, r, u)
		return
	}
	list, err := s.Devices.List(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if n := r.URL.Query().Get("n"); len(n) == 1 && len(list) > int(n[0]-'0') {
		s.flash(w, "flash.computer.connected")
		w.Header().Set("HX-Redirect", "/settings/computer")
	}
	s.render(w, r, http.StatusOK, views.Computers(computerRows(list)))
}

func (s *Server) computerRemove(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if u == nil || s.Devices == nil || err != nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.Devices.Remove(r.Context(), u.ID, id); err != nil && !errors.Is(err, application.ErrNoDevice) {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, "flash.computer.removed")
	http.Redirect(w, r, "/settings/computer", http.StatusSeeOther)
}

// computerSave keeps from where the user's applications go out.
func (s *Server) computerSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	ctx := r.Context()
	st, err := s.settings(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	st.RunnerChoice = application.RunnerChoice(posted(r)("runner_choice"))
	if !slices.Contains(s.features(ctx).Runners(), string(st.RunnerChoice)) {
		s.settingsInvalid(w, r, u, "computer", map[string]string{"runner_choice": T(ctx, "profile.error.invalid")})
		return
	}
	if err := s.Apps.SaveSettings(ctx, u.ID, st); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsSaved(w, r, "computer")
}

// computerLater puts the offer of the program away for good.
func (s *Server) computerLater(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil || s.Devices == nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.Devices.Offered(r.Context(), u.ID); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// deviceWaits says which of the queued applications wait for the user's computer; a page does without it when that
// cannot be read.
func (s *Server) deviceWaits(ctx context.Context, u *identity.User, queue []application.QueueItem) application.DeviceWait {
	if !s.hasDevices(ctx) || len(queue) == 0 {
		return application.DeviceWait{}
	}
	st, err := s.settings(ctx, u)
	if err == nil {
		var w application.DeviceWait
		if w, err = s.Devices.Waits(ctx, u.ID, st.RunnerChoice, queue); err == nil {
			return w
		}
	}
	s.Logger.WarnContext(ctx, "what waits for a computer", "err", err)
	return application.DeviceWait{}
}

// computerOffer names the system because of which the program is offered, "" for none.
func (s *Server) computerOffer(ctx context.Context, u *identity.User, queue []application.QueueItem) string {
	if !s.hasDevices(ctx) {
		return ""
	}
	key, err := s.Devices.Offer(ctx, u.ID, queue)
	if err != nil {
		s.Logger.WarnContext(ctx, "offer of the program", "err", err)
	}
	if key == "" {
		return ""
	}
	return application.SystemName(key)
}
