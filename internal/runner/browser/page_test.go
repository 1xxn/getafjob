package browser

import (
	"os"
	"strings"
	"testing"
)

// The extension ships the same functions as the engine calls.
func TestExtensionHasThePageFunctions(t *testing.T) {
	b, err := os.ReadFile("../../../extension/content/page.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(b), "\r\n", "\n") != PageScript() {
		t.Error("extension/content/page.js is old: go generate ./internal/runner/browser")
	}
}
