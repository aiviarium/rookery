// Command gen builds the host assets in ../../generated from their sources in ../../src and the npm packages
// they use, and with -check says which of the generated files differ from what a build makes, for the gen lane
// of scripts/check.
//
//	go run ./hostassets/cmd/gen            # build and write
//	go run ./hostassets/cmd/gen -check     # fail where the generated files are not what a build makes
//
// It needs the network the first time, for the pinned tarballs, which it keeps in the user's cache folder and
// checks again each time, and a Sparrow checkout (-sparrow, or SPARROW_DIR) for its client helper. Rookery's
// toolchain stays Go's: esbuild is a Go library, and no Node or Bun runs.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/aiviarium/rookery/rookery/hostassets/internal/bundle"
)

// The packages the assets are made of. They are pinned to exact versions and their tarballs' integrity so that
// the generated files are the same wherever and whenever they are built, which `-check` relies on: they are
// committed, and a registry that serves another file under a version fails the build rather than changes them.
// To move one, take the version's `dist.integrity` from `npm view <name>@<version> dist.integrity`, run the
// generator, and review the diff of the generated files.
var packages = []bundle.Package{
	{
		Name: "@novnc/novnc", Version: "1.7.0", License: "MPL-2.0",
		Integrity: "sha512-ucEJOx4T2avIRCleodk7YobZj5O2Ga2AeLfQ69A/yjG9HHba2+PDgwSkN3FttrmG+70ZGx21sElNFouK13RzyA==",
		Source:    "https://github.com/novnc/noVNC/tree/v1.7.0",
		Licenses:  []string{"LICENSE.txt", "docs/LICENSE.MPL-2.0", "vendor/pako/LICENSE"},
	},
	{
		Name: "@xterm/xterm", Version: "6.0.0", License: "MIT",
		Integrity: "sha512-TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg==",
		Source:    "https://github.com/xtermjs/xterm.js/tree/6.0.0",
		Licenses:  []string{"LICENSE"},
	},
	{
		Name: "@xterm/addon-fit", Version: "0.11.0", License: "MIT",
		Integrity: "sha512-jYcgT6xtVYhnhgxh3QgYDnnNMYTcf8ElbxxFzX0IZo+vabQqSPAjC3c1wJrKB5E19VwQei89QCiZZP86DCPF7g==",
		Source:    "https://github.com/xtermjs/xterm.js/tree/0.11.0/addons/addon-fit",
		Licenses:  []string{"LICENSE"},
	},
}

// The assets: the two documents a host's facet brings for its views and the module `rookery.hosts` brings for
// VS Code. The names are the generated files'.
var assets = []bundle.Asset{
	{Name: "desktop.html", Entry: "src/desktop.entry.ts", Page: "src/desktop.html", Use: []string{"@novnc/novnc"}},
	{
		Name: "terminal.html", Entry: "src/terminal.entry.ts", Page: "src/terminal.html",
		Styles: []bundle.Style{{Package: "@xterm/xterm", File: "css/xterm.css"}},
		Use:    []string{"@xterm/xterm", "@xterm/addon-fit"},
	},
	{Name: "host.js", Entry: "src/module.ts"},
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run() error {
	check := flag.Bool("check", false, "fail where the generated files differ from what a build makes")
	sparrow := flag.String("sparrow", os.Getenv("SPARROW_DIR"), "a Sparrow checkout, for its client helper (default $SPARROW_DIR)")
	cache, _ := os.UserCacheDir()
	cacheDir := flag.String("cache", filepath.Join(cache, "rookery-hostassets"), "where the pinned tarballs are kept")
	registry := flag.String("registry", "", "the npm registry (default https://registry.npmjs.org)")
	flag.Parse()
	if *sparrow == "" {
		return fmt.Errorf("set SPARROW_DIR or -sparrow to a Sparrow checkout")
	}

	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	if wd, err := os.Getwd(); err == nil {
		// `go run` builds in a temp folder; the source tree is where the command ran, or the file's own.
		for _, cand := range []string{filepath.Join(wd, "hostassets"), wd} {
			if _, err := os.Stat(filepath.Join(cand, "src", "module.ts")); err == nil {
				root = cand
				break
			}
		}
	}

	ctx := context.Background()
	f := &bundle.Fetcher{Registry: *registry, Cache: *cacheDir}
	trees := map[string]*bundle.Tree{}
	for _, p := range packages {
		t, err := f.Fetch(ctx, p)
		if err != nil {
			return err
		}
		trees[p.Name] = t
	}
	built, err := bundle.Build(ctx, bundle.Config{
		Root:   root,
		Helper: filepath.Join(*sparrow, "packages", "client", "src", "code.ts"),
		Trees:  trees,
		Assets: assets,
	})
	if err != nil {
		return err
	}
	out := filepath.Join(root, "generated")
	if *check {
		drift, err := bundle.Check(out, built)
		if err != nil {
			return err
		}
		if len(drift) > 0 {
			return fmt.Errorf("%v differ from what the sources and pins build: run `go run ./hostassets/cmd/gen` in rookery/ and commit the result", drift)
		}
		return nil
	}
	return bundle.Write(out, built)
}
