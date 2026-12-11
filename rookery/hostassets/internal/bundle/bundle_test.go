package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pinned(name, version string, tgz []byte) Package {
	sum := sha512.Sum512(tgz)
	return Package{Name: name, Version: version, Integrity: "sha512-" + base64.StdEncoding.EncodeToString(sum[:]), License: "MIT", Source: "https://example.test/" + name}
}

// registry serves tarballs by the path an npm registry gives them, and counts the requests.
func registry(t *testing.T, tarballs map[string][]byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		b, ok := tarballs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

var libFiles = map[string]string{
	"package/package.json": `{"name": "@acme/lib", "version": "1.2.3", "module": "lib/index.mjs"}`,
	"package/LICENSE":      "Acme licence.\nNo warranty, as in /* any */ comment.\n",
	"package/lib/index.mjs": `/*
 * Acme lib. Copyright (c) Acme.
 */
import { twice } from './util.js';
export const hello = (n) => "<script>" + twice(n) + "</script> <!-- x -->";
`,
	"package/lib/util.js": "export const twice = (n) => n * 2;\n",
	"package/css/lib.css": "body { color: red }\n",
}

// A fetched tarball is used only where it is the one that was pinned.
func TestFetchRefusesWhatWasNotPinned(t *testing.T) {
	good := tarball(t, libFiles)
	p := pinned("@acme/lib", "1.2.3", good)
	other := tarball(t, map[string]string{"package/package.json": `{"name": "@acme/lib", "version": "1.2.3"}`, "package/evil.js": "steal()"})

	srv, _ := registry(t, map[string][]byte{"/@acme/lib/-/lib-1.2.3.tgz": good})
	f := &Fetcher{Registry: srv.URL}
	tree, err := f.Fetch(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if string(tree.Files["lib/util.js"]) != libFiles["package/lib/util.js"] || tree.Files["package.json"] == nil {
		t.Errorf("the files are %v, without the leading package/", keys(tree.Files))
	}

	bad, _ := registry(t, map[string][]byte{"/@acme/lib/-/lib-1.2.3.tgz": other})
	if _, err := (&Fetcher{Registry: bad.URL}).Fetch(context.Background(), p); err == nil || !strings.Contains(err.Error(), "not what was pinned") {
		t.Errorf("a tarball of other bytes was taken: %v", err)
	}
	missing, _ := registry(t, nil)
	if _, err := (&Fetcher{Registry: missing.URL}).Fetch(context.Background(), p); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a missing tarball gave %v", err)
	}
	p.Integrity = "sha1-abc"
	if _, err := f.Fetch(context.Background(), p); err == nil || !strings.Contains(err.Error(), "sha512") {
		t.Errorf("an integrity that is not sha512 gave %v", err)
	}
}

// A kept tarball is checked at each use, and one that was changed is fetched again.
func TestFetchCacheIsVerifiedEachTime(t *testing.T) {
	good := tarball(t, libFiles)
	p := pinned("@acme/lib", "1.2.3", good)
	srv, hits := registry(t, map[string][]byte{"/@acme/lib/-/lib-1.2.3.tgz": good})
	cache := t.TempDir()
	f := &Fetcher{Registry: srv.URL, Cache: cache}
	for i := 0; i < 2; i++ {
		if _, err := f.Fetch(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("the registry was asked %d times for a tarball that was kept", hits.Load())
	}
	kept := filepath.Join(cache, "lib-1.2.3.tgz")
	if err := os.WriteFile(kept, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Fetch(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(kept); !bytes.Equal(b, good) || hits.Load() != 2 {
		t.Errorf("the changed tarball was not replaced: %d requests", hits.Load())
	}
}

func TestUnpackRefusesPathsThatLeave(t *testing.T) {
	for _, name := range []string{"package/../../etc/passwd", "../x", "/abs/x"} {
		tgz := tarball(t, map[string]string{name: "x"})
		if _, err := unpack(pinned("p", "1", tgz), tgz); err == nil {
			t.Errorf("%q was unpacked", name)
		}
	}
}

// project is a folder of sources and a pinned package, with the helper a source imports.
func project(t *testing.T) Config {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/entry.ts", "import { hello } from '@acme/lib'\nimport { shout } from 'sparrow-code'\nconst x: string = shout(hello(21))\ndocument.title = x\n")
	write("src/mod.ts", "import * as net from 'node:net'\nimport { shout } from 'sparrow-code'\nexport const run = () => net.isIP(shout('1.2.3.4'))\n")
	write("src/bad.ts", "import 'left-pad'\n")
	write("src/page.html", "<html><style>\n<!--styles-->\n</style><body><!--script--></body></html>\n")
	helper := filepath.Join(t.TempDir(), "code.ts")
	if err := os.WriteFile(helper, []byte("export const shout = (s: string): string => s.toUpperCase()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tgz := tarball(t, libFiles)
	tree, err := unpack(Package{Name: "@acme/lib", Version: "1.2.3", License: "MIT", Source: "https://example.test/lib", Licenses: []string{"LICENSE"}}, tgz)
	if err != nil {
		t.Fatal(err)
	}
	return Config{Root: root, Helper: helper, Trees: map[string]*Tree{"@acme/lib": tree}}
}

func TestBuildPutsTheScriptAndStylesInThePageWithTheLicences(t *testing.T) {
	c := project(t)
	c.Assets = []Asset{{Name: "entry.html", Entry: "src/entry.ts", Page: "src/page.html", Styles: []Style{{"@acme/lib", "css/lib.css"}}, Use: []string{"@acme/lib"}}}
	out, err := Build(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	html := string(out["entry.html"])
	for _, want := range []string{
		"<style>\nbody { color: red }\n</style>",
		`<script type="module">`,
		"@acme/lib 1.2.3 (MIT), bundled as published and unmodified.",
		"Source: https://example.test/lib",
		"Acme licence.",
		"as in /* any *\\/ comment",     // a licence cannot end the comment it is in
		"Acme lib. Copyright (c) Acme.", // the file's own notice stays
		`"<\/script> <\!-- x -->"`,      // the page does not end or change at the library's strings
		"toUpperCase",                   // sparrow-code is the helper, bundled
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page has no %q", want)
		}
	}
	if strings.Count(html, "</script>") != 1 {
		t.Errorf("the page has %d script ends", strings.Count(html, "</script>"))
	}
	if strings.Contains(html, c.Root) || strings.Contains(html, filepath.Dir(c.Helper)) {
		t.Error("the page names the folders it was built in")
	}
	again, err := Build(context.Background(), c)
	if err != nil || !bytes.Equal(again["entry.html"], out["entry.html"]) {
		t.Errorf("a second build differs: %v", err)
	}
}

func TestBuildMakesAModuleThatImportsOnlyNodesOwn(t *testing.T) {
	c := project(t)
	c.Assets = []Asset{{Name: "mod.js", Entry: "src/mod.ts"}}
	out, err := Build(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	js := string(out["mod.js"])
	if !strings.Contains(js, `from "node:net"`) || !strings.Contains(js, "export {") || strings.Contains(js, "<html") {
		t.Errorf("the module is %s", js)
	}
}

func TestBuildSaysWhatIsMissing(t *testing.T) {
	c := project(t)
	c.Assets = []Asset{{Name: "bad.js", Entry: "src/bad.ts"}}
	if _, err := Build(context.Background(), c); err == nil || !strings.Contains(err.Error(), "left-pad") || !strings.Contains(err.Error(), "not a pinned package") {
		t.Errorf("an import of an unpinned package gave %v", err)
	}
	c.Assets = []Asset{{Name: "mod.js", Entry: "src/mod.ts"}}
	c.Helper = filepath.Join(t.TempDir(), "none.ts")
	if _, err := Build(context.Background(), c); err == nil || !strings.Contains(err.Error(), "SPARROW_DIR") {
		t.Errorf("a missing helper gave %v", err)
	}
}

func TestCheckNamesWhatDiffers(t *testing.T) {
	dir := t.TempDir()
	built := map[string][]byte{"a.html": []byte("a"), "b.js": []byte("b")}
	if err := Write(dir, built); err != nil {
		t.Fatal(err)
	}
	if drift, err := Check(dir, built); err != nil || len(drift) != 0 {
		t.Fatalf("drift = %v, %v", drift, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.html"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "b.js")); err != nil {
		t.Fatal(err)
	}
	drift, err := Check(dir, built)
	if err != nil || strings.Join(drift, ",") != "a.html,b.js" {
		t.Errorf("drift = %v, %v", drift, err)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
