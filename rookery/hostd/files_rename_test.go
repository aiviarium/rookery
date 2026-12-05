package hostd_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
)

func TestFilesRename(t *testing.T) {
	h := start(t)
	rename := func(from, to string) (any, error) {
		return h.call("Files.rename", h.t.MustStruct("RenameRequest", map[string]any{"from": from, "to": to}))
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string {
		b, _ := os.ReadFile(p)
		return string(b)
	}
	in := func(n string) string { return filepath.Join(h.root, n) }

	// A file, answering its info at the new path.
	write(in("a.txt"), "alpha")
	out, err := rename(in("a.txt"), in("b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if f := h.fields(t, "FileInfo", out); f["path"] != in("b.txt") || f["size"] != uint64(5) {
		t.Fatalf("renamed file: %v", f)
	}
	if _, err := os.Lstat(in("a.txt")); !os.IsNotExist(err) || read(in("b.txt")) != "alpha" {
		t.Fatalf("after the rename: %v %q", err, read(in("b.txt")))
	}

	// A folder with what it holds, into another folder.
	write(in("dir/inner/c.txt"), "gamma")
	if err := os.Mkdir(in("other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := rename(in("dir"), in("other/dir2")); err != nil {
		t.Fatal(err)
	}
	if read(in("other/dir2/inner/c.txt")) != "gamma" {
		t.Fatal("the folder's content did not move")
	}

	// A taken target is refused and left alone, a folder too.
	write(in("x.txt"), "x")
	write(in("y.txt"), "y")
	if _, err := rename(in("x.txt"), in("y.txt")); session.Code(err) != status.AlreadyExists {
		t.Fatalf("onto a file: %v", err)
	}
	if read(in("y.txt")) != "y" || read(in("x.txt")) != "x" {
		t.Fatal("a refused rename changed a file")
	}
	if _, err := rename(in("x.txt"), in("other")); session.Code(err) != status.AlreadyExists {
		t.Fatalf("onto a folder: %v", err)
	}

	// Nothing at the source, no folder for the target, a folder into itself.
	if _, err := rename(in("none"), in("none2")); session.Code(err) != status.NotFound {
		t.Fatalf("a missing source: %v", err)
	}
	if _, err := rename(in("x.txt"), in("missing/x.txt")); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a missing folder: %v", err)
	}
	if _, err := os.Stat(in("missing")); !os.IsNotExist(err) {
		t.Fatal("a folder was made")
	}
	if _, err := rename(in("other"), in("other/dir2/inside")); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a folder into itself: %v", err)
	}

	// A root itself.
	if _, err := rename(h.root, in("x2")); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a root: %v", err)
	}

	// A link is renamed itself, and what it points to stays.
	write(in("target.txt"), "t")
	if err := os.Symlink("target.txt", in("ln")); err != nil {
		t.Fatal(err)
	}
	out, err = rename(in("ln"), in("ln2"))
	if err != nil {
		t.Fatal(err)
	}
	if f := h.fields(t, "FileInfo", out); h.t.EnumName(f["kind"]) != "symlink" || f["target"] != "target.txt" {
		t.Fatalf("renamed link: %v", f)
	}
	if got, err := os.Readlink(in("ln2")); err != nil || got != "target.txt" || read(in("target.txt")) != "t" {
		t.Fatalf("the link after: %q %v", got, err)
	}
}

// A browse folder is another root, and read only for the agent.
func TestFilesRenameRoots(t *testing.T) {
	var browse string
	h := startWith(t, func(o *hostd.Options) {
		browse = filepath.Dir(o.Layout.Home)
		o.Layout.Browse = browse
	})
	rename := func(from, to string) error {
		_, err := h.call("Files.rename", h.t.MustStruct("RenameRequest", map[string]any{"from": from, "to": to}))
		return err
	}
	for _, p := range []string{filepath.Join(h.root, "x.txt"), filepath.Join(browse, "notes.txt")} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := rename(filepath.Join(h.root, "x.txt"), filepath.Join(browse, "x.txt")); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("across roots: %v", err)
	}
	if err := rename(filepath.Join(browse, "notes.txt"), filepath.Join(browse, "n2.txt")); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a read only root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "x.txt")); err != nil {
		t.Fatal("a refused rename moved the file")
	}
}

func TestFilesRenameAs(t *testing.T) {
	var browse string
	h := startWith(t, func(o *hostd.Options) {
		browse = filepath.Dir(o.Layout.Home)
		o.Layout.Browse = browse
	})
	from, to := filepath.Join(browse, "etc", "old"), filepath.Join(browse, "etc", "new")
	if err := os.MkdirAll(filepath.Dir(from), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(from, []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(from)
	if err != nil {
		t.Fatal(err)
	}
	in := func(f, to string) any {
		return h.t.MustStruct("RenameAs", map[string]any{"account": "root", "from": f, "to": to})
	}
	// root may rename where the agent may not.
	if _, err := h.call("Files.rename", h.t.MustStruct("RenameRequest", map[string]any{"from": from, "to": to})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("the agent renaming outside its home: %v", err)
	}
	out := h.must(t, "Files.renameAs", in(from, to))
	if f := h.fields(t, "FileInfo", out); f["path"] != to {
		t.Fatalf("renamed as root: %v", f)
	}
	after, err := os.Stat(to)
	if err != nil {
		t.Fatal(err)
	}
	if b, s := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t); b.Uid != s.Uid || b.Ino != s.Ino {
		t.Fatalf("the owner or the file changed: %d %d", b.Uid, s.Uid)
	}
	if _, err := h.call("Files.renameAs", in(to, to)); session.Code(err) != status.AlreadyExists {
		t.Fatalf("onto itself: %v", err)
	}
	if _, err := h.call("Files.renameAs", in(browse, filepath.Join(browse, "z"))); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a root: %v", err)
	}
}
