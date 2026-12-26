//go:build !windows

package device

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartFile(t *testing.T) {
	dir := t.TempDir()
	f := startFile{filepath.Join(dir, "autostart", "entry"), filepath.Join(dir, "home")}
	if on, err := f.On(); on || err != nil {
		t.Fatalf("before: %v, %v", on, err)
	}
	if err := f.Set(true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.path)
	exe := filepath.Join(dir, "home", "bin", "getafjob-device")
	if err != nil || !strings.Contains(string(b), exe) || !strings.Contains(string(b), "-background") {
		t.Fatalf("%s, %v", b, err)
	}
	if s, err := os.Stat(exe + filepath.Ext(os.Args[0])); err != nil || s.Mode()&0o100 == 0 {
		t.Fatalf("the installed program: %v, %v", s, err)
	}
	if on, _ := f.On(); !on {
		t.Fatal("not on")
	}
	if err := f.Set(false); err != nil {
		t.Fatal(err)
	}
	if on, _ := f.On(); on {
		t.Fatal("still on")
	}
}

func TestStartEntries(t *testing.T) {
	if got := startEntry("linux", `/home/max/a b/"x"%/getafjob-device`); !strings.Contains(got, `Exec="/home/max/a b/\\"x\\"%%/getafjob-device" -background`) {
		t.Error(got)
	}
	if got := startEntry("darwin", "/Users/max/a & b/getafjob-device"); !strings.Contains(got, "<string>/Users/max/a &amp; b/getafjob-device</string><string>-background</string>") {
		t.Error(got)
	}
}
