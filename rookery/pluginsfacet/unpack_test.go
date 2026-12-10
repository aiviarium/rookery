package pluginsfacet

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

type tarEntry struct {
	name string
	body string
	typ  byte
	link string
}

func writeArchive(t *testing.T, es ...tarEntry) string {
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
	p := filepath.Join(t.TempDir(), "source.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUnpackStripsTheFolderAroundASource(t *testing.T) {
	for name, tc := range map[string]struct {
		es   []tarEntry
		want map[string]string
	}{
		"one folder around": {
			[]tarEntry{{name: "notes/plugin.heron", body: "a"}, {name: "notes/tasks/x.yml", body: "b"}},
			map[string]string{"plugin.heron": "a", "tasks/x.yml": "b"},
		},
		"a folder tarEntry too": {
			[]tarEntry{{name: "notes/", typ: tar.TypeDir}, {name: "notes/plugin.heron", body: "a"}},
			map[string]string{"plugin.heron": "a"},
		},
		"files at the top": {
			[]tarEntry{{name: "plugin.heron", body: "a"}, {name: "tasks/x.yml", body: "b"}},
			map[string]string{"plugin.heron": "a", "tasks/x.yml": "b"},
		},
		"one file alone": {
			[]tarEntry{{name: "plugin.heron", body: "a"}},
			map[string]string{"plugin.heron": "a"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := unpack(writeArchive(t, tc.es...), dir); err != nil {
				t.Fatal(err)
			}
			for rel, want := range tc.want {
				b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
				if err != nil || string(b) != want {
					t.Fatalf("%s: %q %v, want %q", rel, b, err, want)
				}
			}
		})
	}
}

func TestUnpackRefusesWhatLeavesTheFolder(t *testing.T) {
	for name, es := range map[string][]tarEntry{
		"a symbolic link":    {{name: "plugin.heron", body: "x"}, {name: "evil", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"a hard link":        {{name: "plugin.heron", body: "x"}, {name: "evil", typ: tar.TypeLink, link: "plugin.heron"}},
		"a name with ..":     {{name: "plugin.heron", body: "x"}, {name: "../escape", body: "x"}},
		"a name inside ..":   {{name: "plugin.heron", body: "x"}, {name: "a/../../escape", body: "x"}},
		"an absolute name":   {{name: "plugin.heron", body: "x"}, {name: "/etc/escape", body: "x"}},
		"a backslash":        {{name: "plugin.heron", body: "x"}, {name: `a\..\b`, body: "x"}},
		"a device":           {{name: "plugin.heron", body: "x"}, {name: "dev", typ: tar.TypeChar}},
		"a file twice":       {{name: "plugin.heron", body: "x"}, {name: "plugin.heron", body: "y"}},
		"a file as a folder": {{name: "plugin.heron", body: "x"}, {name: "a", body: "x"}, {name: "a/b", body: "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "content")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := unpack(writeArchive(t, es...), dir); err == nil {
				t.Fatal("unpacked")
			}
			if _, err := os.Stat(filepath.Join(root, "escape")); err == nil {
				t.Fatal("wrote outside the folder")
			}
		})
	}
}

func TestUnpackRefusesWhatIsNoArchive(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.tar.gz")
	if err := os.WriteFile(p, []byte("this is not an archive"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unpack(p, t.TempDir()); err == nil {
		t.Fatal("unpacked")
	}
}

func TestValidDigest(t *testing.T) {
	good := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for s, want := range map[string]bool{good: true, good[1:]: false, good + "0": false, "G" + good[1:]: false, "A" + good[1:]: false, "": false} {
		if got := ValidDigest(s); got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
}
