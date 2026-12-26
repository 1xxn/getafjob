package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/application"
)

type manifest struct {
	Permissions  []string `json:"permissions"`
	Hosts        []string `json:"host_permissions"`
	Optional     []string `json:"optional_host_permissions"`
	Scripts      []any    `json:"content_scripts"`
	Connectable  any      `json:"externally_connectable"`
	Policy       any      `json:"content_security_policy"`
	OptionalMore []string `json:"optional_permissions"`
}

// The build asks for one site and the systems the server sends to it, nothing else.
func TestBuild(t *testing.T) {
	out := t.TempDir()
	if err := build("https://jobs.example.org", "../../../extension", out, filepath.Join(out, "x.zip")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://jobs.example.org/*"}
	for _, s := range application.Systems {
		if s.Extension {
			for _, h := range s.Hosts {
				want = append(want, "https://*."+h+"/*")
			}
		}
	}
	if !slices.Equal(m.Optional, want) || len(m.Hosts)+len(m.Scripts)+len(m.OptionalMore) > 0 || m.Connectable != nil || m.Policy != nil {
		t.Errorf("manifest: %+v, want the sites %v", m, want)
	}
	if !slices.Equal(m.Permissions, []string{"storage", "activeTab", "scripting", "contextMenus", "alarms", "notifications"}) {
		t.Errorf("permissions: %v", m.Permissions)
	}
	sites, err := os.ReadFile(filepath.Join(out, "sites.js"))
	if err != nil || !strings.Contains(string(sites), "SITE = 'https://jobs.example.org'") {
		t.Errorf("sites.js: %s, %v", sites, err)
	}
	for _, h := range want[1:] {
		if !strings.Contains(string(sites), "'"+h+"'") {
			t.Errorf("sites.js does not know %s", h)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "store")); err == nil {
		t.Error("the texts of the store are in the build")
	}
	for _, bad := range []string{"", "http://example.org", "example.org"} {
		if build(bad, "../../../extension", t.TempDir(), "") == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
