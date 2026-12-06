package webbuild

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type ent struct {
	name string
	body string
	typ  byte
	link string
}

func archive(t *testing.T, es ...ent) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range es {
		if e.typ == 0 {
			e.typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: 0o644, Linkname: e.link}
		if e.typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func install(t *testing.T, s Store, es ...ent) (Version, error) {
	g, err := s.Stage(archive(t, es...))
	if err != nil {
		t.Fatal(err)
	}
	return s.Install(g, "ada", "upload")
}

func TestInstallAndSwitch(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "web")}
	v1, err := install(t, s, ent{name: "index.html", body: "one"}, ent{name: "assets/", typ: tar.TypeDir}, ent{name: "assets/app.js", body: "js1"})
	if err != nil {
		t.Fatal(err)
	}
	if v1.Files != 2 || v1.Bytes != 6 || len(v1.ID) != 12 || v1.By != "ada" {
		t.Fatalf("%+v", v1)
	}
	if id, err := s.Current(); err != nil || id != "" {
		t.Fatalf("before a switch: %q %v", id, err)
	}
	if err := s.Use(v1.ID); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(s.ServeDir(), "assets", "app.js")); got != "js1" {
		t.Fatalf("serves %q", got)
	}
	v2, err := install(t, s, ent{name: "dist/", typ: tar.TypeDir}, ent{name: "dist/index.html", body: "two"})
	if err != nil {
		t.Fatal(err)
	}
	// Not served until switched to.
	if got := read(t, filepath.Join(s.ServeDir(), "index.html")); got != "one" {
		t.Fatalf("serves %q before the switch", got)
	}
	if err := s.Use(v2.ID); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(s.ServeDir(), "index.html")); got != "two" {
		t.Fatalf("the folder around the build is kept: %q", got)
	}
	if id, _ := s.Current(); id != v2.ID {
		t.Fatalf("current %q", id)
	}
	// Back to the first, by id.
	if err := s.Use(v1.ID); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(s.ServeDir(), "index.html")); got != "one" {
		t.Fatalf("rolled back to %q", got)
	}
	vs, _ := s.Versions()
	if len(vs) != 2 {
		t.Fatalf("%+v", vs)
	}
	if err := s.Use("0123456789ab"); err == nil {
		t.Fatal("switched to a version that is not kept")
	}
	if err := s.Use("../../etc"); err == nil {
		t.Fatal("switched to a path")
	}
	// The same archive again changes nothing.
	again, err := install(t, s, ent{name: "index.html", body: "one"}, ent{name: "assets/", typ: tar.TypeDir}, ent{name: "assets/app.js", body: "js1"})
	if err != nil || again.ID != v1.ID || !again.At.Equal(v1.At) {
		t.Fatalf("%+v %v", again, err)
	}
	if es, _ := os.ReadDir(filepath.Join(s.Dir, "staging")); len(es) != 0 {
		t.Fatalf("staging holds %d entries", len(es))
	}
}

func TestPruneKeepsTheCurrentAndTheNewest(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	var first Version
	for i := range Keep + 3 {
		v, err := install(t, s, ent{name: "index.html", body: strings.Repeat("x", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = v
			if err := s.Use(v.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	vs, _ := s.Versions()
	if len(vs) != Keep+1 {
		t.Fatalf("%d versions", len(vs))
	}
	if _, err := s.Version(first.ID); err != nil {
		t.Fatal("the current version was pruned")
	}
}

func TestArchivesThatAreRefused(t *testing.T) {
	for name, es := range map[string][]ent{
		"a symbolic link":     {{name: "index.html", body: "x"}, {name: "evil", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"a hard link":         {{name: "index.html", body: "x"}, {name: "evil", typ: tar.TypeLink, link: "index.html"}},
		"a name with ..":      {{name: "index.html", body: "x"}, {name: "../escape", body: "x"}},
		"a name inside ..":    {{name: "index.html", body: "x"}, {name: "a/../../escape", body: "x"}},
		"an absolute name":    {{name: "index.html", body: "x"}, {name: "/etc/escape", body: "x"}},
		"a backslash":         {{name: "index.html", body: "x"}, {name: `a\..\b`, body: "x"}},
		"no index.html":       {{name: "app.js", body: "x"}},
		"index.html below":    {{name: "a/index.html", body: "x"}, {name: "b/app.js", body: "x"}},
		"a device":            {{name: "index.html", body: "x"}, {name: "dev", typ: tar.TypeChar}},
		"a file twice":        {{name: "index.html", body: "x"}, {name: "index.html", body: "y"}},
		"a file as a folder":  {{name: "index.html", body: "x"}, {name: "a", body: "x"}, {name: "a/b", body: "x"}},
		"a file over limit":   {{name: "index.html", body: strings.Repeat("x", 101)}},
		"too many entries":    {{name: "index.html", body: "x"}, {name: "a", body: "x"}, {name: "b", body: "x"}, {name: "c", body: "x"}},
		"too much altogether": {{name: "index.html", body: strings.Repeat("x", 90)}, {name: "a", body: strings.Repeat("x", 90)}, {name: "b", body: strings.Repeat("x", 90)}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := Store{Dir: filepath.Join(dir, "web"), Limits: Limits{Archive: 1 << 20, Unpacked: 200, File: 100, Entries: 3}}
			if _, err := install(t, s, es...); err == nil {
				t.Fatal("installed")
			}
			if vs, _ := s.Versions(); len(vs) != 0 {
				t.Fatalf("kept %+v", vs)
			}
			if _, err := os.Stat(filepath.Join(dir, "escape")); err == nil {
				t.Fatal("wrote outside the build")
			}
			if es, _ := os.ReadDir(filepath.Join(s.Dir, "staging")); len(es) != 0 {
				t.Fatalf("staging holds %d entries", len(es))
			}
		})
	}
}

func TestNotAnArchive(t *testing.T) {
	s := Store{Dir: t.TempDir(), Limits: Limits{Archive: 10, Unpacked: 100, File: 100, Entries: 10}}
	g, err := s.Stage(strings.NewReader("this is not an archive"))
	if err == nil || g.Path != "" {
		t.Fatalf("staged %+v, %v", g, err)
	}
	s.Limits.Archive = 1 << 10
	g, err = s.Stage(strings.NewReader("this is not an archive"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Install(g, "ada", "upload"); err == nil || !strings.Contains(err.Error(), "gzip") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(g.Path); err == nil {
		t.Fatal("the staged file stayed")
	}
}

func TestCurrentRefusesAForeignLink(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := os.Symlink("/etc", filepath.Join(s.Dir, CurrentLink)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Current(); err == nil {
		t.Fatal("a link outside the store is current")
	}
}

// UnpackAny takes an archive that is not a web build: it wants no
// index.html, and refuses the same links and names Unpack does.
func TestUnpackAny(t *testing.T) {
	dir := t.TempDir()
	archivePath := filepath.Join(dir, "source.tgz")
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, archive(t, ent{name: "notes/plugin.json", body: `{"id":"notes"}`})); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := UnpackAny(archivePath, out, Limits{Archive: 1 << 20, Unpacked: 1 << 20, File: 1 << 20, Entries: 10}); err != nil {
		t.Fatalf("a folder with no index.html: %v", err)
	}
	if got := read(t, filepath.Join(out, "plugin.json")); got != `{"id":"notes"}` {
		t.Fatalf("the file: %q", got)
	}
	link := filepath.Join(dir, "link.tgz")
	buf.Reset()
	if _, err := io.Copy(&buf, archive(t, ent{name: "notes/link", typ: tar.TypeSymlink, link: "/etc/passwd"})); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := UnpackAny(link, filepath.Join(dir, "linked"), Limits{Archive: 1 << 20, Unpacked: 1 << 20, File: 1 << 20, Entries: 10}); err == nil {
		t.Fatal("a symbolic link unpacked")
	}
}
