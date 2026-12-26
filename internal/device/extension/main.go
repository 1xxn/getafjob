// Command extension builds the browser extension for one site: it may talk to this site and to the application systems it
// knows, and to no others.
//
//	go run ./internal/device/extension -site https://example.org [-out FOLDER] [-zip FILE]
package main

import (
	"archive/zip"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	site := flag.String("site", "", "address of the site, https (http only for localhost)")
	src := flag.String("src", "extension", "folder of the extension")
	out := flag.String("out", filepath.Join(os.TempDir(), "getafjob-extension"), "folder to load in the browser")
	file := flag.String("zip", "", "also write a zip for the store")
	flag.Parse()
	if err := build(*site, *src, *out, *file); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_, _ = fmt.Fprintln(os.Stdout, *out)
}

const (
	noSite   = "export const SITE = '';"
	devSites = "    \"http://localhost/*\",\n    \"http://127.0.0.1/*\",\n"
)

func build(site, src, out, file string) error {
	u, err := url.Parse(site)
	if err != nil || u.Host == "" || u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
		return errors.New("-site needs an https address")
	}
	files := map[string]string{}
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name == "store" { // texts and pictures of the store entry
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(path) //nolint:gosec // a file of the repository
		files[filepath.ToSlash(name)] = strings.ReplaceAll(string(b), "\r\n", "\n")
		if filepath.Ext(name) == ".png" {
			files[filepath.ToSlash(name)] = string(b)
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, x := range []struct{ file, old, next string }{
		{"sites.js", noSite, "export const SITE = '" + u.Scheme + "://" + u.Host + "';"},
		{"manifest.json", devSites, "    \"" + u.Scheme + "://" + u.Hostname() + "/*\",\n"},
	} {
		if !strings.Contains(files[x.file], x.old) {
			return fmt.Errorf("%s has changed: %q is not in it", x.file, x.old)
		}
		files[x.file] = strings.Replace(files[x.file], x.old, x.next, 1)
	}
	if err := os.RemoveAll(filepath.Join(out, "content")); err != nil { // left over from a build of before
		return err
	}
	for name, b := range files {
		path := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(b), 0o600); err != nil {
			return err
		}
	}
	if file == "" {
		return nil
	}
	f, err := os.Create(file) //nolint:gosec // named by whoever runs this
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	for name, b := range files {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write([]byte(b))
		}
		if err != nil {
			return errors.Join(err, f.Close())
		}
	}
	return errors.Join(z.Close(), f.Close())
}
