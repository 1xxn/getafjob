// Command pagescript writes the page functions of the engine into the extension.
package main

import (
	"log"
	"os"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

func main() {
	if err := os.WriteFile("../../../extension/content/page.js", []byte(browser.PageScript()), 0o644); err != nil { //nolint:gosec // a file of the repository
		log.Fatal(err)
	}
}
