// Command getafjob-device sends a user's applications from their own computer (internal/device). A double click starts it
// and opens its page; a second one opens the page of the one that runs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/1xxn/getafjob/internal/device"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
)

// address is the server the program offers to connect with (-ldflags "-X main.address=…"); the user can type another.
var address = ""

const usage = `usage: getafjob-device [flags]                 start and open the page of the program
       getafjob-device [flags] pair ADDRESS CODE   connect without a page, e.g. on a computer without a screen
       getafjob-device version
flags:`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "getafjob-device:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("getafjob-device", flag.ContinueOnError)
	fs.Usage = func() { _, _ = fmt.Fprintln(fs.Output(), usage); fs.PrintDefaults() }
	dir := fs.String("dir", defaultDir(), "directory for settings, token and log")
	bin := fs.String("browser", "", "the browser to use; empty: the installed Chrome, Edge or Chromium")
	background := fs.Bool("background", false, "do not open the page")
	after := fs.Bool("after-update", false, "wait for the version before to end")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.Arg(0) == "version" {
		_, err := fmt.Fprintln(os.Stdout, buildinfo.Version)
		return err
	}
	if fs.NArg() != 0 && (fs.Arg(0) != "pair" || fs.NArg() != 3) {
		fs.Usage()
		return errors.New("unknown arguments")
	}

	wait := time.Duration(0)
	if *after {
		wait = 40 * time.Second
	}
	release, err := device.LockSoon(*dir, wait)
	if errors.Is(err, device.ErrRunning) && !*background && fs.NArg() == 0 {
		link, err := device.RunningPage(*dir)
		if err != nil {
			return errors.Join(device.ErrRunning, err)
		}
		return device.OpenBrowser(ctx, link)
	}
	if err != nil {
		return err
	}
	defer release()

	out, err := device.OpenLog(*dir)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	logger := slog.New(slog.NewTextHandler(io.MultiWriter(out, os.Stderr), nil))
	var again []string
	if *dir != defaultDir() {
		again = append(again, "-dir", *dir)
	}
	if *bin != "" {
		again = append(again, "-browser", *bin)
	}
	p, err := device.New(device.Options{Dir: *dir, Address: address, Vault: device.NewVault(*dir), Auto: device.NewAutostart(*dir),
		Update: device.NewUpdater(again), Browser: *bin, Logger: logger})
	if err != nil {
		return err
	}
	if fs.Arg(0) == "pair" {
		if err := p.Pair(ctx, fs.Arg(1), fs.Arg(2)); err != nil {
			return err
		}
		_, err := fmt.Fprintln(os.Stdout, "connected; start it without arguments now")
		return err
	}
	restart, err := serve(ctx, p, !*background, logger)
	if err != nil || restart == nil {
		return err
	}
	release()
	return restart()
}

func serve(ctx context.Context, p *device.Program, open bool, logger *slog.Logger) (restart func() error, err error) {
	ctx, stop := context.WithCancel(ctx)
	page, err := device.OpenPage(ctx, p)
	if err != nil {
		stop()
		return nil, err
	}
	served := make(chan error, 1)
	go func() { served <- page.Serve(ctx) }()
	logger.Info("started", "version", buildinfo.Version, "system", runtime.GOOS)
	if open {
		if err := device.OpenBrowser(ctx, page.Link()); err != nil {
			logger.Warn("the page does not open by itself", "err", err, "page", "in the file page of "+filepath.Base(defaultDir()))
		}
	}
	restart, err = p.Run(ctx)
	stop()
	return restart, errors.Join(err, <-served)
}

func defaultDir() string {
	base, err := os.UserConfigDir()
	if runtime.GOOS == "windows" {
		base, err = os.UserCacheDir() // stays on this computer; the other one follows the user to every computer of a company
	}
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "getafjob-device")
}
