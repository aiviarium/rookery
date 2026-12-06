package webfacet

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

// build makes a tar.gz web build and its SHA-256.
func build(t *testing.T) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	body := []byte("<html>web</html>")
	if err := tw.WriteHeader(&tar.Header{Name: "index.html", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

// world is a web facet's dependencies with a fake web source.
type world struct {
	d       facet.Deps
	srv     *httptest.Server
	archive []byte
	sum     string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{}
	w.archive, w.sum = build(t)
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write(w.archive)
	}))
	t.Cleanup(w.srv.Close)
	w.d = facet.Deps{State: statetest.New(t), Web: &webbuild.Store{Dir: t.TempDir()}, WebClient: w.srv.Client()}
	return w
}

func (w *world) setSource(t *testing.T, sum string) {
	t.Helper()
	if _, err := w.d.State.Storage().Set(context.Background(), sourceKey,
		rk.Values{"url": w.srv.URL + "/web.tar.gz", "sha256": sum, "sha256Url": ""}, nil); err != nil {
		t.Fatal(err)
	}
}

// The web build follows an upgrade: a source whose checksum matches is
// fetched and switched to in one step.
func TestFollowSourceSwitchesToAMatchingBuild(t *testing.T) {
	w := newWorld(t)
	w.setSource(t, w.sum)
	ctx := context.Background()

	digest, err := FollowSource(ctx, w.d, "user:ada")
	if err != nil {
		t.Fatal(err)
	}
	if digest != w.sum {
		t.Fatalf("digest: %s, not %s", digest, w.sum)
	}
	cur, err := w.d.Web.Current()
	if err != nil {
		t.Fatal(err)
	}
	if cur != w.sum[:12] {
		t.Fatalf("the hub serves %q, not the build's id %s", cur, w.sum[:12])
	}
	last, err := LastFollow(w.d)
	if err != nil {
		t.Fatal(err)
	}
	if last == nil || last.Digest != w.sum || last.Error != "" || last.By != "user:ada" || last.At.IsZero() {
		t.Fatalf("the follow: %+v", last)
	}
	status, err := Status(ctx, w.d)
	if err != nil {
		t.Fatal(err)
	}
	if status["serving"] != w.sum || status["source"] != w.srv.URL+"/web.tar.gz" {
		t.Fatalf("status: %v", status)
	}
}

// A source whose checksum does not match changes nothing, and status says
// why the follow failed.
func TestFollowSourceRefusesAnotherBuild(t *testing.T) {
	w := newWorld(t)
	w.setSource(t, strings.Repeat("0", 64))
	ctx := context.Background()

	if _, err := FollowSource(ctx, w.d, "user:ada"); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("follow: %v", err)
	}
	if cur, err := w.d.Web.Current(); err != nil || cur != "" {
		t.Fatalf("the hub serves %q (%v) after a mismatched source", cur, err)
	}
	last, err := LastFollow(w.d)
	if err != nil {
		t.Fatal(err)
	}
	if last == nil || last.Error == "" || !strings.Contains(last.Error, "SHA-256") {
		t.Fatalf("the follow: %+v", last)
	}
	status, err := Status(ctx, w.d)
	if err != nil {
		t.Fatal(err)
	}
	if status["followError"] == "" || status["serving"] != nil {
		t.Fatalf("status: %v", status)
	}
}

// An upgrade leaves the marker only with a web source, and not when the
// request says web is false.
func TestMarkAfterUpgrade(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if marked, err := MarkAfterUpgrade(ctx, w.d, "2.1.0", "user:ada", true); err != nil || marked {
		t.Fatalf("marked without a source: %v %v", marked, err)
	}
	if _, err := os.Stat(FollowMarkerPath(w.d.StateDir)); !os.IsNotExist(err) {
		t.Fatalf("a marker without a source: %v", err)
	}
	w.d.StateDir = t.TempDir()
	w.setSource(t, w.sum)
	if marked, err := MarkAfterUpgrade(ctx, w.d, "2.1.0", "user:ada", false); err != nil || marked {
		t.Fatalf("marked with web false: %v %v", marked, err)
	}
	if _, err := os.Stat(FollowMarkerPath(w.d.StateDir)); !os.IsNotExist(err) {
		t.Fatalf("a marker with web false: %v", err)
	}
	if marked, err := MarkAfterUpgrade(ctx, w.d, "2.1.0", "user:ada", true); err != nil || !marked {
		t.Fatalf("not marked: %v %v", marked, err)
	}
	m, err := ReadFollowMarker(w.d.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil || m.Version != "2.1.0" || m.By != "user:ada" || m.At.IsZero() {
		t.Fatalf("the marker: %+v", m)
	}
	if err := RemoveFollowMarker(w.d.StateDir); err != nil {
		t.Fatal(err)
	}
	if m, err := ReadFollowMarker(w.d.StateDir); err != nil || m != nil {
		t.Fatalf("after removal: %+v %v", m, err)
	}
}
