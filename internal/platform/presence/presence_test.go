package presence

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestHere(t *testing.T) {
	now := time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)
	tr := &Tracker{now: func() time.Time { return now }}
	u := uuid.New()
	want := func(when string, here bool) {
		t.Helper()
		if tr.Here(u) != here {
			t.Fatalf("%s: here = %v", when, !here)
		}
	}
	want("never seen", false)
	closed := tr.Open(u)
	want("a page opened by itself", false)
	tr.Seen(u)
	want("just now", true)
	now = now.Add(5 * time.Minute)
	want("reading an open page", true)
	closed()
	closed()
	want("the page is closed", false)
	tr.Seen(u)
	defer tr.Open(u)()
	now = now.Add(11 * time.Minute)
	want("a page left open", false)
	tr.Seen(uuid.New())
	if len(tr.last) != 1 {
		t.Fatalf("old users stay: %v", tr.last)
	}
}
