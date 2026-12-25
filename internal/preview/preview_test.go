package preview_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/demo"
	discoverystore "github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/preview"
	"github.com/1xxn/getafjob/internal/preview/pgstore"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == cvimport.ChildCommand { // the extractor starts this binary to read a file
		os.Exit(cvimport.RunChild(os.Args[2:], os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

// A visitor sees what fits, changes the search, and nothing is left after an hour or when they say so.
func TestPreview(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx, now := t.Context(), time.Now()
	ds := discoverystore.New(pool)
	run, err := ds.StartRun(ctx, []string{demo.Source}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range demo.Postings(600, 1, now) {
		if _, _, err := ds.Upsert(ctx, run, p, now); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	importer := cvimport.NewImporter(nil, nil, nil, cvimport.NewExtractorFor(exe, 20*time.Second))
	svc := preview.NewService(pgstore.New(pool), importer, nil).WithClock(func() time.Time { return now })
	if n := svc.OpenJobs(ctx); n != 600 {
		t.Fatalf("%d open jobs", n)
	}
	cv, err := os.ReadFile("../profile/cvimport/testdata/cvs/h01-tabelle-de.pdf")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	token, err := svc.Create(ctx, "my cv.pdf", cv)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("read and compared in %v", time.Since(start).Round(time.Millisecond))
	v, err := svc.View(ctx, token)
	if err != nil || v.Name == "" || len(v.Wish.Titles) == 0 || len(v.Skills) == 0 || v.Years == 0 {
		t.Fatalf("view %+v, %v", v, err)
	}
	if err := svc.Search(ctx, token, preview.Wish{Titles: []string{"DevOps Engineer", " devops  engineer ", strings.Repeat("x", 500)}, Remote: true}); err != nil {
		t.Fatal(err)
	}
	t.Logf("first search: %d fit %v", v.Fits, v.Wish)
	if v, err = svc.View(ctx, token); err != nil || v.Fits < 3 || len(v.Examples) != 3 || len(v.Wish.Titles) != 2 {
		t.Fatalf("after another search %+v, %v", v, err)
	}
	seen := map[string]bool{}
	for _, x := range v.Examples {
		if seen[x.Company] {
			t.Errorf("%s twice", x.Company)
		}
		seen[x.Company] = true
	}

	// Neither the file nor the name can be read in the database.
	var state, file []byte
	err = db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT state, file FROM previews").Scan(&state, &file)
	})
	if err != nil || strings.Contains(string(state), v.Name) || strings.HasPrefix(string(file), "%PDF") {
		t.Fatalf("stored open: %v", err)
	}
	f, err := svc.Take(ctx, token)
	if err != nil || f.Name != "my cv.pdf" || len(f.Data) != len(cv) || len(f.Wish.Titles) != 2 {
		t.Fatalf("taken %s %d bytes, %v", f.Name, len(f.Data), err)
	}
	other := "A" + token[1:]
	if token[0] == 'A' {
		other = "B" + token[1:]
	}
	for _, bad := range []string{"", "x", other} {
		if _, err := svc.View(ctx, bad); !errors.Is(err, preview.ErrGone) {
			t.Errorf("token %q: %v", bad, err)
		}
	}

	now = now.Add(preview.TTL)
	if _, err := svc.View(ctx, token); !errors.Is(err, preview.ErrGone) {
		t.Fatalf("after an hour: %v", err)
	}
	second, err := svc.Create(ctx, "cv.pdf", cv)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(svc.Clean(ctx), svc.Forget(ctx, second)); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM previews").Scan(&left)
	}); err != nil || left != 0 {
		t.Fatalf("%d previews left, %v", left, err)
	}

	for name, x := range map[string]struct {
		data []byte
		want error
	}{"picture": {[]byte("\x89PNG\r\n\x1a\n"), nil}, "nothing": {nil, profile.ErrFileType}, "large": {make([]byte, preview.MaxFile+1), profile.ErrFileTooLarge},
		"no CV": {[]byte("%PDF-1.4 broken"), nil}} {
		if _, err := svc.Create(ctx, "x", x.data); err == nil || x.want != nil && !errors.Is(err, x.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWrap(t *testing.T) {
	invitation, other := strings.Repeat("a", 43), strings.Repeat("b", 43)
	sealed, err := preview.Wrap("token", invitation)
	if err != nil {
		t.Fatal(err)
	}
	if got := preview.Unwrap(sealed, invitation); got != "token" {
		t.Errorf("got %q", got)
	}
	if preview.Unwrap(sealed, other) != "" || preview.Unwrap(nil, invitation) != "" {
		t.Error("opened without the invitation")
	}
}
