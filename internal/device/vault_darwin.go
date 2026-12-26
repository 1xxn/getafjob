package device

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// keychain keeps the token in the login keychain, through the program macOS brings along.
type keychain struct{ service string }

// NewVault returns the vault of this system; every directory has an entry of its own.
func NewVault(dir string) Vault { return keychain{"getafjob-device " + dir} }

const notThere = 44 // errSecItemNotFound, as the program reports it

func (k keychain) run(line string) ([]byte, error) {
	cmd := exec.Command("/usr/bin/security", "-i") // the commands go in as input: arguments are visible to every program
	cmd.Stdin = strings.NewReader(line + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil && strings.Contains(stderr.String(), "could not be found") {
		return nil, errNoItem
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == notThere {
		return nil, errNoItem
	}
	if err != nil {
		return nil, fmt.Errorf("keychain: %w: %s", err, stderr.String())
	}
	return out, nil
}

var errNoItem = errors.New("no such item")

func (k keychain) Load() (string, error) {
	out, err := k.run(fmt.Sprintf("find-generic-password -a getafjob -s %q -w", k.service))
	if errors.Is(err, errNoItem) {
		return "", nil
	}
	return strings.TrimSpace(string(out)), err
}

func (k keychain) Save(token string) error {
	_, err := k.run(fmt.Sprintf("add-generic-password -U -a getafjob -s %q -w %q", k.service, token))
	return err
}

func (k keychain) Clear() error {
	if _, err := k.run(fmt.Sprintf("delete-generic-password -a getafjob -s %q", k.service)); !errors.Is(err, errNoItem) {
		return err
	}
	return nil
}
