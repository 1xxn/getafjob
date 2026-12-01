package web

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// Vendored files stay exactly as downloaded and checked (static/vendor/<name>/README.md).
func TestVendoredFilesMatchChecksums(t *testing.T) {
	for dir, files := range map[string]int{"htmx": 3, "geist": 3} {
		sums, err := staticFiles.ReadFile("static/vendor/" + dir + "/SHA256SUMS")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, line := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
			want, name, ok := strings.Cut(line, "  ")
			if !ok {
				t.Fatalf("%s: bad line %q", dir, line)
			}
			data, err := staticFiles.ReadFile("static/vendor/" + dir + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != want {
				t.Errorf("%s/%s changed", dir, name)
			}
			n++
		}
		if n != files {
			t.Fatalf("%s: %d files listed", dir, n)
		}
	}
}
