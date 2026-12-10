//go:build linux

package hostd_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/vcstest"
)

// TestVcs holds the host's git provider to the contract, called through
// the hub at host.<id>.vcs, on a working copy in the agent's home.
func TestVcs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	h := start(t)
	repo := filepath.Join(h.root, "game")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	init := exec.Command("git", "init", "-q", "-b", "main")
	init.Dir = repo
	init.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	facet := hostd.VcsFacet(h.name)
	call := func(method string, in any) (any, error) {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
		defer cancel()
		return h.ada.Call(ctx, facet, method, in)
	}
	write := func(dir, p string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if data == nil {
			if err := os.Remove(full); err != nil {
				t.Fatal(err)
			}
			return
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	vcstest.Contract(t, vcstest.Harness{Ctx: h.e.Ctx, Call: call, Repo: repo,
		Write:   func(p string, data []byte) { write(repo, p, data) },
		WriteAt: func(dir, p string, data []byte) { write(dir, p, data) }})
	// A locator outside the agent's file roots is refused.
	ty := sval.New(conform.Facet(interfaces.Vcs, facet))
	if _, err := call("Repository.info", ty.MustStruct("Repo", map[string]any{"repo": "/etc"})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a repository outside the roots: %v", err)
	}
	// A linked working copy outside the agent's file roots or relative is refused.
	for what, loc := range map[string]string{
		"outside": "/etc/wt",
		"escape":  filepath.Join(h.root, "..", "escape"),
	} {
		if _, err := call("WorkingCopy.addWorktree", ty.MustStruct("NewWorktree", map[string]any{
			"repo": repo, "path": loc, "branch": "wt-escape", "create": true,
		})); session.Code(err) != status.PermissionDenied {
			t.Fatalf("addWorktree %s: %v", what, err)
		}
		if _, err := call("WorkingCopy.removeWorktree", ty.MustStruct("RemoveWorktree", map[string]any{
			"repo": repo, "path": loc, "force": false,
		})); session.Code(err) != status.PermissionDenied {
			t.Fatalf("removeWorktree %s: %v", what, err)
		}
	}
	if _, err := call("WorkingCopy.addWorktree", ty.MustStruct("NewWorktree", map[string]any{
		"repo": repo, "path": "../escape", "branch": "wt-rel", "create": true,
	})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("addWorktree relative: %v", err)
	}
}
