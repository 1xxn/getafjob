package backup

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/platform/config"
)

func TestDue(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, zone) }
	for name, c := range map[string]struct {
		kind             Kind
		last, tried, now time.Time
		want             bool
	}{
		"never made":              {Base, time.Time{}, time.Time{}, at(10, 12, 0), true},
		"made last night":         {Base, at(10, 2, 35), at(10, 2, 30), at(10, 23, 0), false},
		"before the next night":   {Base, at(10, 2, 35), at(10, 2, 30), at(11, 2, 29), false},
		"the next night":          {Base, at(10, 2, 35), at(10, 2, 30), at(11, 2, 30), true},
		"by day after a new one":  {Dump, at(10, 14, 0), at(10, 14, 0), at(11, 2, 31), true},
		"missed while it was off": {Check, at(7, 3, 0), time.Time{}, at(10, 9, 0), true},
		"failed a moment ago":     {Base, at(9, 2, 35), at(10, 2, 30), at(10, 2, 40), false},
		"failed some time ago":    {Base, at(9, 2, 35), at(10, 2, 30), at(10, 2, 46), true},
		"files within the hour":   {Files, at(10, 8, 0), at(10, 8, 0), at(10, 8, 59), false},
		"files after an hour":     {Files, at(10, 8, 0), at(10, 7, 59), at(10, 9, 0), true},
	} {
		if got := due(c.kind, c.last, c.tried, c.now); got != c.want {
			t.Errorf("%s: due = %v", name, got)
		}
	}
}

func TestPick(t *testing.T) {
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) }
	snap := func(id string, end time.Time) Snapshot {
		s := Snapshot{ID: id, Time: end}
		s.Sum.End = end
		return s
	}
	bases := []Snapshot{snap("b1", at(1, 3)), snap("b2", at(2, 3)), snap("b3", at(3, 3))}
	logs := []Snapshot{snap("l1", at(1, 23)), snap("l2", at(2, 12)), snap("l3", at(3, 12))}
	for name, c := range map[string]struct {
		at        time.Time
		base, log string
	}{
		"newest":                   {time.Time{}, "b3", "l3"},
		"in the middle":            {at(2, 10), "b2", "l2"},
		"before that night's copy": {at(2, 2), "b1", "l2"},
		"later than everything":    {at(9, 0), "b3", "l3"},
		"older than everything":    {at(1, 0), "", ""},
	} {
		b, l, err := pick(bases, logs, c.at)
		if (err != nil) != (c.base == "") || err == nil && (b.ID != c.base || l.ID != c.log) {
			t.Errorf("%s: %s %s %v, want %s %s", name, b.ID, l.ID, err, c.base, c.log)
		}
	}
	// The server was lost between the last copy and its log: the copy before has the log up to the same change.
	for name, when := range map[string]time.Time{"newest": {}, "after the last copy": at(3, 5)} {
		if b, l, err := pick(bases, logs[:2], when); err != nil || b.ID != "b2" || l.ID != "l2" {
			t.Errorf("last copy without its log, %s: %s %s %v, want b2 l2", name, b.ID, l.ID, err)
		}
	}
	for name, logs := range map[string][]Snapshot{"no log": nil, "a log older than every copy": {snap("l0", at(1, 1))}} {
		if _, _, err := pick(bases, logs, time.Time{}); err == nil {
			t.Errorf("%s: a copy without its log was taken", name)
		}
	}
}

func TestDropBefore(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"000000010000000000000004", "000000010000000000000005", "000000020000000000000005",
		"000000020000000000000006.partial", "00000002.history"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := dropBefore(dir, "000000020000000000000005"); err != nil {
		t.Fatal(err)
	}
	if err := finish(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{"000000010000000000000005", "00000002.history", "000000020000000000000005", "000000020000000000000006"}
	if len(got) != len(want) {
		t.Fatalf("left %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("left %v, want %v", got, want)
			break
		}
	}
	if dropBefore(dir, "") == nil {
		t.Error("an empty name removes files")
	}
}

func TestNear(t *testing.T) {
	want := []int64{50, 4000, 90000, 2000, 92}
	if err := near([]int64{49, 3990, 89000, 1990, 92}, want); err != nil {
		t.Error(err)
	}
	if near([]int64{50, 4000, 20000, 2000, 92}, want) == nil {
		t.Error("most events are missing")
	}
	if near([]int64{0, 4000, 90000, 2000, 92}, want) == nil {
		t.Error("no accounts at all")
	}
}

// Without it a dump that waits for a lock begins with "repo already locked, waiting ...", and the archive is broken.
func TestResticIsQuiet(t *testing.T) {
	s, err := New(Settings{Backup: config.Backup{Repository: "/backups", Password: "x"}, Dir: t.TempDir()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.restic, "--quiet") {
		t.Errorf("options of restic: %v", s.restic)
	}
}
