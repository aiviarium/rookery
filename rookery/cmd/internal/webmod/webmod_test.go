package webmod_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/websign"

	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/cmd/internal/webmod"
	"github.com/aiviarium/rookery/rookery/console"
)

// The console's module is signed by the web root itself, which a client
// accepts with no certificate in web.keys, and its file is written where
// the hub serves /sparrow/mods/.
func TestPublishSignsWithTheRoot(t *testing.T) {
	key, err := seal.ParseKey(seal.Generate())
	if err != nil {
		t.Fatal(err)
	}
	s, err := plugins.NewSigner(context.Background(), plugins.NewMemoryStore(), key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m := console.WebModule()
	raw, err := (&webmod.Publisher{Signer: s, Dir: dir}).Publish(m)
	if err != nil {
		t.Fatal(err)
	}
	e, err := web.DecodeEntry(raw)
	if err != nil {
		t.Fatal(err)
	}
	if e.ID() != console.ModuleID || e.Load != "eager" {
		t.Fatalf("entry: %s %s", e.ID(), e.Load)
	}
	// The browser fetches url as it is, so it is the path the hub serves.
	if url, _ := cbor.NewDecoder(e.Module.Fields["url"]).Text(); url != web.FileName(e.Module.Hash, "js") {
		t.Fatalf("url %q", url)
	}
	v := &websign.Verifier{Roots: [][]byte{s.RootPublic()}, Now: time.Now().Unix()}
	if r := v.Verify(e.Module); r != websign.ReasonOK {
		t.Fatalf("verify: %s", r)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	got, err := os.ReadFile(files[0])
	if err != nil || !e.Module.VerifyFile(got) {
		t.Fatalf("the written file does not match the signed hash: %v", err)
	}
	if _, err := s.SignOwn(plugins.OwnModule{ID: "x.web", Version: "1.0.0"}); err == nil {
		t.Fatal("signed a module with no file")
	}
}
