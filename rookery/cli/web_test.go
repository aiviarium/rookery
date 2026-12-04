package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

func buildArchive(t *testing.T, files map[string]string, extra ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range extra {
		h := h
		if err := tw.WriteHeader(&h); err != nil {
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

func digestOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// A web mirror: the archive, and its checksum file when there is one.
type webMirror struct {
	mu      sync.Mutex
	archive []byte
	sum     string // what the .sha256 file says; "" has none
	srv     *httptest.Server
}

func newWebMirror(t *testing.T) *webMirror {
	m := &webMirror{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch r.URL.Path {
		case "/web.tar.gz":
			_, _ = w.Write(m.archive)
		case "/web.tar.gz.sha256":
			if m.sum == "" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, "%s  web.tar.gz\n", m.sum)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *webMirror) set(archive []byte, sum string) {
	m.mu.Lock()
	m.archive, m.sum = archive, sum
	m.mu.Unlock()
}

func served(t *testing.T, st *webbuild.Store, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(st.ServeDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// An admin sets up the hub's web build from nothing but calls: a source,
// a check, an accept, an upload, and a switch back.
func TestWebBuildThroughTheHub(t *testing.T) {
	st := &webbuild.Store{Dir: filepath.Join(t.TempDir(), "web")}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) { o.Web = st })
	m := newWebMirror(t)
	v1 := buildArchive(t, map[string]string{"index.html": "one", "app.js": "js1"})
	m.set(v1, digestOf(v1))

	if code, out, errOut := run(t, e, "web", "status"); code != 0 || !strings.Contains(out, "serves no web build yet") || !strings.Contains(out, "source: none") {
		t.Fatalf("status: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := run(t, e, "web", "check"); code == 0 || !strings.Contains(errOut, "no web source is set") {
		t.Fatalf("check without a source: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "web", "source", "set", "ftp://example.test/web.tar.gz"); code == 0 || !strings.Contains(errOut, "https") {
		t.Fatalf("a source that is not http(s): %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "web", "source", "set", "http://web.example.test/web.tar.gz"); code == 0 || !strings.Contains(errOut, "needs a checksum") {
		t.Fatalf("http without a checksum: %d %s", code, errOut)
	}
	if code, out, errOut := run(t, e, "web", "source", "set", m.srv.URL+"/web.tar.gz"); code != 0 || !strings.Contains(out, "source: "+m.srv.URL) {
		t.Fatalf("source set: %d %q %s", code, out, errOut)
	}

	// The check fetches and verifies, and serves nothing yet.
	code, out, errOut := run(t, e, "web", "check")
	if code != 0 || !strings.Contains(out, "candidate: "+digestOf(v1)) || !strings.Contains(out, "matches the source's checksum") || !strings.Contains(out, "serves no web build yet") {
		t.Fatalf("check: %d %q %s", code, out, errOut)
	}
	if id, _ := st.Current(); id != "" {
		t.Fatalf("serving %s before accept", id)
	}
	if code, _, errOut = run(t, e, "web", "accept", strings.Repeat("0", 64)); code == 0 || !strings.Contains(errOut, "may have changed") {
		t.Fatalf("accept of another digest: %d %s", code, errOut)
	}
	code, out, errOut = run(t, e, "web", "accept", digestOf(v1))
	id1 := digestOf(v1)[:12]
	if code != 0 || !strings.Contains(out, "serves version "+id1) || strings.Contains(out, "candidate:") {
		t.Fatalf("accept: %d %q %s", code, out, errOut)
	}
	if served(t, st, "index.html") != "one" {
		t.Fatal("not served")
	}
	if code, _, errOut = run(t, e, "web", "accept", "--yes"); code == 0 || !strings.Contains(errOut, "nothing is waiting") {
		t.Fatalf("accept with nothing waiting: %d %s", code, errOut)
	}

	// A checksum the archive does not match is refused whole.
	v2 := buildArchive(t, map[string]string{"web/index.html": "two"})
	m.set(v2, strings.Repeat("a", 64))
	if code, _, errOut = run(t, e, "web", "check"); code == 0 || !strings.Contains(errOut, "not the "+strings.Repeat("a", 64)) {
		t.Fatalf("check against a wrong checksum: %d %s", code, errOut)
	}
	if code, out, _ = run(t, e, "web", "status"); code != 0 || strings.Contains(out, "candidate:") {
		t.Fatalf("a refused archive is kept as a candidate: %q", out)
	}
	// With no checksum file the candidate says it is not verified, and a
	// folder around the build is dropped.
	m.set(v2, "")
	if code, out, errOut = run(t, e, "web", "check"); code != 0 || !strings.Contains(out, "NOT verified") {
		t.Fatalf("check without a checksum: %d %q %s", code, out, errOut)
	}
	if code, out, errOut = run(t, e, "web", "accept", "--yes"); code != 0 || !strings.Contains(out, "serves version "+digestOf(v2)[:12]) {
		t.Fatalf("accept --yes: %d %q %s", code, out, errOut)
	}
	if served(t, st, "index.html") != "two" {
		t.Fatal("the second build is not served")
	}

	// A build with a symbolic link is refused, and the hub keeps serving.
	bad := buildArchive(t, map[string]string{"index.html": "x"}, tar.Header{Name: "evil", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"})
	m.set(bad, digestOf(bad))
	if code, _, errOut = run(t, e, "web", "check"); code != 0 {
		t.Fatalf("check of a bad archive: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "web", "accept", "--yes"); code == 0 || !strings.Contains(errOut, "link") {
		t.Fatalf("accept of a bad archive: %d %s", code, errOut)
	}
	if served(t, st, "index.html") != "two" {
		t.Fatal("a refused build changed what is served")
	}

	// An upload is a build without a source.
	dir := t.TempDir()
	v3 := buildArchive(t, map[string]string{"index.html": "three"})
	file := filepath.Join(dir, "web.tar.gz")
	if err := os.WriteFile(file, v3, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = run(t, e, "web", "upload", file, "--sha256", strings.Repeat("b", 64)); code == 0 || !strings.Contains(errOut, "SHA-256") {
		t.Fatalf("upload with a wrong checksum: %d %s", code, errOut)
	}
	if code, out, errOut = run(t, e, "web", "upload", file, "--sha256", digestOf(v3)); code != 0 || !strings.Contains(out, "serves version "+digestOf(v3)[:12]) || !strings.Contains(out, "upload") {
		t.Fatalf("upload: %d %q %s", code, out, errOut)
	}
	if served(t, st, "index.html") != "three" {
		t.Fatal("the upload is not served")
	}

	// Back to the first, and to one that is not kept.
	if code, out, errOut = run(t, e, "web", "use", id1); code != 0 || !strings.Contains(out, "serves version "+id1) {
		t.Fatalf("use: %d %q %s", code, out, errOut)
	}
	if served(t, st, "app.js") != "js1" {
		t.Fatal("not back on the first build")
	}
	if code, _, errOut = run(t, e, "web", "use", "000000000000"); code == 0 || !strings.Contains(errOut, "keeps no version") {
		t.Fatalf("use of an unknown version: %d %s", code, errOut)
	}

	// A source change drops what was fetched from the old one; removing
	// it keeps the versions.
	m.set(v1, digestOf(v1))
	if code, _, _ = run(t, e, "web", "check"); code != 0 {
		t.Fatal("check")
	}
	if code, out, _ = run(t, e, "web", "source", "set", m.srv.URL+"/web.tar.gz", "--sha256", digestOf(v1)); code != 0 || strings.Contains(out, "candidate:") || !strings.Contains(out, "checksum: "+digestOf(v1)) {
		t.Fatalf("source set again: %q", out)
	}
	if code, out, _ = run(t, e, "web", "source", "remove"); code != 0 || !strings.Contains(out, "source: none") || !strings.Contains(out, id1+" *") {
		t.Fatalf("source remove: %q", out)
	}
}

func TestWebBuildNeedsAdmin(t *testing.T) {
	st := &webbuild.Store{Dir: t.TempDir()}
	_, e := hubEnvWith(t, testenv.MemberToken, func(o *serve.Options) { o.Web = st })
	if code, _, _ := run(t, e, "web", "source", "set", "https://web.example.test/web.tar.gz"); code == 0 {
		t.Fatal("a member set a web source")
	}
	file := filepath.Join(t.TempDir(), "web.tar.gz")
	if err := os.WriteFile(file, buildArchive(t, map[string]string{"index.html": "x"}), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := run(t, e, "web", "upload", file); code == 0 {
		t.Fatal("a member uploaded a web build")
	}
	if id, _ := st.Current(); id != "" {
		t.Fatalf("serving %s", id)
	}
}

func TestWebDirStaysInForce(t *testing.T) {
	folder := t.TempDir()
	st := &webbuild.Store{Dir: t.TempDir()}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) { o.Web, o.WebDir = st, folder })
	if code, out, _ := run(t, e, "web", "status"); code != 0 || !strings.Contains(out, "the hub serves "+folder+", which hub.webDir") {
		t.Fatalf("%q", out)
	}
}
