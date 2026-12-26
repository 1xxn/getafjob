package device

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName = "getafjob device"
)

// runEntry is an entry in what Windows starts for the user; the Task Manager shows it and can switch it off as well.
type runEntry struct{ dir string }

// NewAutostart returns how this system starts programs.
func NewAutostart(dir string) Autostart { return runEntry{dir} }

func (r runEntry) On() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = k.Close() }()
	_, _, err = k.GetStringValue(runName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (r runEntry) Set(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	if !on {
		if err := k.DeleteValue(runName); !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := install(r.dir)
	if err != nil {
		return err
	}
	return k.SetStringValue(runName, `"`+exe+`" -background`)
}
