//go:build linux

package hostd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/filesiface"
)

func TestHostFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	home := t.TempDir()
	other := t.TempDir()
	f := hostFiles{&actor{d: &Daemon{layout: Layout{Single: true}}, a: &Account{}, roots: []root{{path: home, writable: true}, {path: other}}}}
	if st, err := f.Stat(ctx, "/"); err != nil || !st.Dir || !st.ReadOnly {
		t.Fatalf("top: %+v %v", st, err)
	}
	if es, err := f.List(ctx, filepath.Dir(home)); err != nil || len(es) != 2 {
		t.Fatalf("virtual folder: %v %v", es, err)
	}
	for _, p := range []string{other + "/no", filepath.Dir(home) + "/no"} {
		if err := f.MakeDirectory(ctx, p); !errors.Is(err, filesiface.ErrDenied) {
			t.Fatalf("mkdir %s: %v", p, err)
		}
	}
	if err := os.Symlink(other, home+"/link"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat(ctx, home+"/link"); !errors.Is(err, filesiface.ErrDenied) {
		t.Fatalf("link: %v", err)
	}
	watch, err := f.Watch(ctx, home, true)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	p := home + "/note"
	if _, err := f.Write(ctx, p, strings.NewReader("one"), true, false); err != nil {
		t.Fatal(err)
	}
	if change, err := watch.Next(ctx); err != nil || change.Path != p {
		t.Fatalf("watch: %+v %v", change, err)
	}
	if err := os.Chmod(p, 0750); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(ctx, p, strings.NewReader("two"), false, true); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0750 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	r, err := f.Read(ctx, p, 1, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if b, err := io.ReadAll(r); err != nil || string(b) != "wo" {
		t.Fatalf("read: %q %v", b, err)
	}
}
