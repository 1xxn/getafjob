package alerts

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestFiring(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/alerts" || r.URL.Query().Get("silenced") != "false" {
			t.Errorf("asked %s", r.URL)
		}
		_, _ = io.WriteString(w, `[
			{"labels":{"alertname":"BackupOld","severity":"ticket"},"annotations":{"summary":"No backup"},"startsAt":"2026-12-24T08:00:00Z"},
			{"labels":{"alertname":"MailFails","severity":"page"},"annotations":{"summary":"No mail","description":"Look"},"startsAt":"2026-12-24T09:00:00Z"}]`)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	got, err := New(u).Firing(t.Context())
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	if got[0].Name != "MailFails" || !got[0].Urgent || got[0].Help != "Look" || got[1].Summary != "No backup" || got[1].Since.Hour() != 8 {
		t.Errorf("%+v", got)
	}
	srv.Close()
	if _, err := New(u).Firing(t.Context()); err == nil {
		t.Error("no error although nobody answers")
	}
	if got, err := New(nil).Firing(t.Context()); err != nil || got != nil {
		t.Errorf("without an address: %v, %v", got, err)
	}
}
