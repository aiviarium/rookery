package serverfacet_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/state/statetest"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

func webArchive(t *testing.T) ([]byte, string) {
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

// Server.status carries the web build the hub serves and how its last
// follow of the source went.
func TestStatusCarriesTheWebBuild(t *testing.T) {
	e := testenv.New(t)
	archive, sum := webArchive(t)
	st := &webbuild.Store{Dir: t.TempDir()}
	g, err := st.Stage(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.Install(g, "user:ada", "http://127.0.0.1:1/web.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Use(v.ID); err != nil {
		t.Fatal(err)
	}
	follow := &facet.WebFollow{}
	follow.Set(facet.WebFollowResult{Digest: sum, By: "user:ada", At: time.Now().UTC(), Err: "the source did not answer"})
	f, err := serverfacet.Build(facet.Deps{State: statetest.New(t), Web: st, WebFollow: follow,
		Release: release.New("2.0.0", "", t.TempDir()), ReleaseSource: release.Source{URL: "https://example.test"}})
	if err != nil {
		t.Fatal(err)
	}
	n := e.Direct(f)
	info, err := call(t, e, n, "Server.status", nil)
	if err != nil {
		t.Fatal(err)
	}
	wf, err := testenv.Types(n, serverfacet.Name).Fields("ServerWeb", info["web"])
	if err != nil {
		t.Fatal(err)
	}
	if wf["serving"] != sum {
		t.Fatalf("serving: %v, not %s", wf["serving"], sum)
	}
	if wf["followError"] != "the source did not answer" {
		t.Fatalf("follow error: %v", wf["followError"])
	}
	if _, ok := wf["followedAt"]; !ok {
		t.Fatalf("no followedAt in %v", wf)
	}
}
