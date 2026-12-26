package device

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// OpenBrowser opens a link in the browser of the user.
func OpenBrowser(ctx context.Context, url string) error {
	ctx = context.WithoutCancel(ctx) // the browser stays when the program ends
	switch runtime.GOOS {
	case "windows":
		return exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", url).Start() //nolint:gosec // the link of the page
	case "darwin":
		return exec.CommandContext(ctx, "/usr/bin/open", url).Start() //nolint:gosec // the link of the page
	default:
		return exec.CommandContext(ctx, "xdg-open", url).Start() //nolint:gosec // the link of the page
	}
}

const maxLog = 1 << 20

// OpenLog opens the log in dir; one of the time before is kept beside it.
func OpenLog(dir string) (*os.File, error) {
	path := filepath.Join(dir, "device.log")
	if s, err := os.Stat(path); err == nil && s.Size() > maxLog {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the directory of the program
}
