//go:build !windows

package device

import (
	"encoding/xml"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// startFile is a file the system reads when the user signs in: a launch agent on macOS, an autostart entry of the desktop
// on Linux.
type startFile struct{ path, dir string }

// NewAutostart returns how this system starts programs.
func NewAutostart(dir string) Autostart {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	if runtime.GOOS == "darwin" {
		return startFile{filepath.Join(home, "Library", "LaunchAgents", "getafjob.device.plist"), dir}
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return nil
	}
	return startFile{filepath.Join(config, "autostart", "getafjob-device.desktop"), dir}
}

func (f startFile) On() (bool, error) {
	_, err := os.Stat(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (f startFile) Set(on bool) error {
	if !on {
		if err := os.Remove(f.path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := install(f.dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil { //nolint:gosec // a directory of the desktop
		return err
	}
	return os.WriteFile(f.path, []byte(startEntry(runtime.GOOS, exe)), 0o644) //nolint:gosec // the desktop reads it
}

func startEntry(goos, exe string) string {
	if goos == "darwin" {
		var name strings.Builder
		_ = xml.EscapeText(&name, []byte(exe))
		return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>getafjob.device</string>
<key>ProgramArguments</key><array><string>` + name.String() + `</string><string>-background</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
`
	}
	return "[Desktop Entry]\nType=Application\nName=getafjob\nExec=\"" + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`, "%", "%%").Replace(exe) + "\" -background\n"
}
