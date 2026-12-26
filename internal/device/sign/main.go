// Command sign makes and uses the key the device program checks its updates with.
//
//	go run ./internal/device/sign key                       a new pair: the public line belongs into internal/device/update.pub
//	go run ./internal/device/sign file VERSION FILE         writes FILE.minisig; the secret line is in DEVICE_SIGN_KEY
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/1xxn/getafjob/internal/device"
	"github.com/1xxn/getafjob/internal/device/minisign"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "key":
		pub, sec, err := minisign.NewKey()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(os.Stdout, "public (internal/device/update.pub):\n%s\n\nsecret (DEVICE_SIGN_KEY, keep a copy offline):\n%s\n", pub, sec.Encode())
		return err
	case len(args) == 3 && args[0] == "file":
		key, err := minisign.ParseSecretKey(os.Getenv("DEVICE_SIGN_KEY"))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(args[2]) //nolint:gosec // the file the caller wants signed
		if err != nil {
			return err
		}
		sig, err := key.Sign(data, device.VersionComment+strings.TrimPrefix(args[1], "v"))
		if err != nil {
			return err
		}
		return os.WriteFile(args[2]+".minisig", sig, 0o644) //nolint:gosec // published
	}
	return errors.New("usage: sign key | sign file VERSION FILE")
}
