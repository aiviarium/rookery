package vcsgit_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/vcstest"
	"github.com/aiviarium/rookery/rookery/vcsgit"
)

// gitEnv keeps the person's own git configuration out of the tests.
func gitEnv(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo makes an empty working copy, studio, under a root of its own.
func newRepo(t *testing.T) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, "studio")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "Ada Example")
	git(t, dir, "config", "user.email", "ada@example.com")
	return root, dir
}

func write(t *testing.T, dir, p string, data []byte) {
	t.Helper()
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

type harness struct {
	t    *testing.T
	ty   *sval.Types
	call func(string, any) (any, error)
	dir  string
}

func serve(t *testing.T, root, dir string) *harness {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	f, err := vcsgit.Facet("host.0a.vcs", vcsgit.Options{Host: vcsgit.Local{Root: root}})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Vcs)
	return &harness{t: t, ty: sval.New(conform.Facet(interfaces.Vcs, "host.0a.vcs")), call: vcstest.Serve(t, ctx, "host.0a", f, "user:ada"), dir: dir}
}

func (h *harness) must(method, typ string, in map[string]any) map[string]any {
	h.t.Helper()
	in["repo"] = h.dir
	out, err := h.call(method, h.ty.MustStruct(typ, in))
	if err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
	if out == nil {
		return nil
	}
	if _, ok := out.([]any); ok {
		return map[string]any{"list": out}
	}
	return h.fields(method, out)
}

// answers are the type each method answers, where it answers a struct.
var answers = map[string]string{"Repository.info": "RepoInfo", "Repository.revision": "Revision", "Repository.log": "LogPage",
	"Repository.checkpoint": "CheckpointRef",
	"WorkingCopy.status":    "WorkingState", "WorkingCopy.stage": "WorkingState", "WorkingCopy.unstage": "WorkingState",
	"WorkingCopy.discard": "WorkingState", "WorkingCopy.apply": "WorkingState",
	"Repository.restoreCheckpoint": "WorkingState",
	"WorkingCopy.switchBranch":     "WorkingState", "WorkingCopy.commit": "Revision", "WorkingCopy.amend": "Revision",
	"WorkingCopy.merge": "Revision", "WorkingCopy.createBranch": "Branch", "WorkingCopy.setSparse": "RepoInfo",
	"WorkingCopy.addWorktree": "Worktree"}

func (h *harness) fields(method string, v any) map[string]any {
	h.t.Helper()
	m, err := h.ty.Fields(answers[method], v)
	if err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
	return m
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}

func TestGitKeepsTheContract(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	h := serve(t, root, dir)
	vcstest.Contract(t, vcstest.Harness{Ctx: context.Background(), Call: h.call, Repo: dir,
		Write:   func(p string, data []byte) { write(t, dir, p, data) },
		WriteAt: func(repo, p string, data []byte) { write(t, repo, p, data) }})
}

func TestGit(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	h := serve(t, root, dir)
	commit := func(msg string) map[string]any {
		h.must("WorkingCopy.stage", "Paths", map[string]any{"paths": []any{}})
		return h.must("WorkingCopy.commit", "Commit", map[string]any{"message": msg, "paths": []any{}})
	}

	// Not a repository, or not the top of one, or outside the root.
	for what, loc := range map[string]string{"a folder": root, "a subfolder": filepath.Join(dir, "levels"), "outside": "/etc"} {
		_, err := h.call("Repository.info", h.ty.MustStruct("Repo", map[string]any{"repo": loc}))
		if code(err) != status.NotFound {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// Nothing staged.
	_, err := h.call("WorkingCopy.commit", h.ty.MustStruct("Commit", map[string]any{"repo": dir, "message": "Nothing", "paths": []any{}}))
	if code(err) != status.FailedPrecondition {
		t.Fatalf("committing nothing: %v", err)
	}

	write(t, dir, "levels/one.map", []byte("####\n#..#\n####\n"))
	write(t, dir, "README", []byte("A game\n"))
	first := commit("Start")
	if a, _ := h.ty.Fields("Signature", first["author"]); a["name"] != "Ada Example" || a["email"] != "ada@example.com" || first["draft"] != true {
		t.Fatalf("the first commit: %v", first)
	}

	// Staged and unstaged, apart.
	write(t, dir, "README", []byte("A game\nwith levels\n"))
	h.must("WorkingCopy.stage", "Paths", map[string]any{"paths": []any{"README"}})
	write(t, dir, "levels/one.map", []byte("####\n#.@#\n####\n"))
	st := h.must("WorkingCopy.status", "Repo", map[string]any{})
	groups := map[string]string{}
	for _, x := range sval.List(st, "changes") {
		c, _ := h.ty.Fields("PathChange", x)
		groups[c["path"].(string)] = c["group"].(string)
	}
	if groups["README"] != "staged" || groups["levels/one.map"] != "unstaged" || st["branch"] != "main" {
		t.Fatalf("the status: %v", st)
	}
	diff := func(q map[string]any) []string {
		q["paths"] = []any{}
		var out []string
		for _, x := range h.must("Repository.diff", "DiffQuery", q)["list"].([]any) {
			d, _ := h.ty.Fields("FileDiff", x)
			out = append(out, d["path"].(string))
		}
		return out
	}
	if got := diff(map[string]any{"group": "staged"}); len(got) != 1 || got[0] != "README" {
		t.Fatalf("the staged diff: %v", got)
	}
	if got := diff(map[string]any{"group": "unstaged"}); len(got) != 1 || got[0] != "levels/one.map" {
		t.Fatalf("the unstaged diff: %v", got)
	}
	h.must("WorkingCopy.unstage", "Paths", map[string]any{"paths": []any{}})
	if got := diff(map[string]any{"group": "staged"}); len(got) != 0 {
		t.Fatalf("staged after unstaging: %v", got)
	}
	second := commit("More")

	// A rename shows as one.
	git(t, dir, "mv", "levels/one.map", "levels/first.map")
	third := commit("Rename the first level")
	rev := h.must("Repository.revision", "RevisionRef", map[string]any{"revision": third["id"]})
	c, _ := h.ty.Fields("PathChange", sval.List(rev, "changes")[0])
	if len(sval.List(rev, "changes")) != 1 || c["from"] != "levels/one.map" || h.ty.EnumName(c["kind"]) != "renamed" {
		t.Fatalf("the rename: %v", rev)
	}

	// A merge onto a branch the working copy isn't on leaves it alone.
	h.must("WorkingCopy.createBranch", "NewBranch", map[string]any{"name": "release", "from": second["id"], "switch": false})
	m := h.must("WorkingCopy.merge", "Merge", map[string]any{"source": "main", "target": "release"})
	if m["id"] != third["id"] {
		t.Fatalf("a fast-forward: %v", m)
	}
	h.must("WorkingCopy.createBranch", "NewBranch", map[string]any{"name": "hotfix", "from": second["id"], "switch": true})
	write(t, dir, "NOTES", []byte("Fixed\n"))
	fix := commit("Fix")
	h.must("WorkingCopy.switchBranch", "BranchRef", map[string]any{"branch": "main"})
	write(t, dir, "CREDITS", []byte("Ada\n"))
	ahead := commit("Credits")
	m = h.must("WorkingCopy.merge", "Merge", map[string]any{"source": "hotfix", "target": "release", "message": "Take the fix"})
	if p := sval.List(m, "parents"); len(p) != 2 || p[0] != third["id"] || p[1] != fix["id"] || m["message"] != "Take the fix" {
		t.Fatalf("a merge commit: %v", m)
	}
	if st := h.must("WorkingCopy.status", "Repo", map[string]any{}); st["head"] != ahead["id"] || len(sval.List(st, "changes")) != 0 {
		t.Fatalf("the working copy after merging elsewhere: %v", st)
	}

	// Conflicts abort, whether the working copy is on the target or not.
	h.must("WorkingCopy.createBranch", "NewBranch", map[string]any{"name": "rival", "from": ahead["id"], "switch": true})
	write(t, dir, "CREDITS", []byte("Mo\n"))
	commit("Other credits")
	h.must("WorkingCopy.switchBranch", "BranchRef", map[string]any{"branch": "main"})
	write(t, dir, "CREDITS", []byte("Kit\n"))
	commit("More credits")
	for _, target := range []string{"main", "release"} {
		if target == "release" {
			h.must("WorkingCopy.merge", "Merge", map[string]any{"source": "main", "target": "release"})
		}
		_, err := h.call("WorkingCopy.merge", h.ty.MustStruct("Merge", map[string]any{"repo": dir, "source": "rival", "target": target}))
		if code(err) != status.Aborted {
			t.Fatalf("a conflict onto %s: %v", target, err)
		}
	}
	if st := h.must("WorkingCopy.status", "Repo", map[string]any{}); len(sval.List(st, "changes")) != 0 {
		t.Fatalf("a conflict left changes: %v", st)
	}

	// Pushed commits are drafts no more.
	remote := filepath.Join(root, "remote.git")
	git(t, root, "init", "-q", "--bare", remote)
	git(t, dir, "remote", "add", "origin", remote)
	if !h.must("Repository.revision", "RevisionRef", map[string]any{"revision": "main"})["draft"].(bool) {
		t.Fatal("an unpushed commit isn't a draft")
	}
	h.must("WorkingCopy.push", "Push", map[string]any{})
	if h.must("Repository.revision", "RevisionRef", map[string]any{"revision": "main"})["draft"].(bool) {
		t.Fatal("a pushed commit is a draft")
	}
	for _, x := range h.must("Repository.branches", "Repo", map[string]any{})["list"].([]any) {
		b, _ := h.ty.Fields("Branch", x)
		if b["name"] == "main" && (b["upstream"] != "origin/main" || b["ahead"] != uint64(0)) {
			t.Fatalf("main after pushing: %v", b)
		}
	}
	git(t, dir, "remote", "set-url", "origin", "git@git.example.com:studio/game.git")
	if info := h.must("Repository.info", "Repo", map[string]any{}); info["webUrl"] != "https://git.example.com/studio/game" {
		t.Fatalf("the web address: %v", info)
	}

	// Tags, light and annotated.
	git(t, dir, "tag", "v1", first["id"].(string))
	git(t, dir, "tag", "-a", "v2", "-m", "Second release", second["id"].(string))
	tags := map[string]map[string]any{}
	for _, x := range h.must("Repository.tags", "Repo", map[string]any{})["list"].([]any) {
		tg, _ := h.ty.Fields("Tag", x)
		tags[tg["name"].(string)] = tg
	}
	if tags["v1"]["revision"] != first["id"] || tags["v2"]["revision"] != second["id"] || tags["v2"]["message"] != "Second release" {
		t.Fatalf("tags: %v", tags)
	}

	// Amending replaces the commit.
	write(t, dir, "CREDITS", []byte("Kit and Mo\n"))
	h.must("WorkingCopy.stage", "Paths", map[string]any{"paths": []any{}})
	am := h.must("WorkingCopy.amend", "Commit", map[string]any{"message": "Credits for all", "paths": []any{}})
	if am["message"] != "Credits for all" {
		t.Fatalf("the amended commit: %v", am)
	}

	// A sparse working copy.
	info := h.must("WorkingCopy.setSparse", "Sparse", map[string]any{"paths": []any{"levels"}})
	if l := sval.List(info, "sparse"); len(l) != 1 || l[0] != "levels" {
		t.Fatalf("sparse: %v", info)
	}
	if _, err := os.Stat(filepath.Join(dir, "levels", "first.map")); err != nil {
		t.Fatalf("the sparse path is gone: %v", err)
	}
	info = h.must("WorkingCopy.setSparse", "Sparse", map[string]any{"paths": []any{}})
	if l := sval.List(info, "sparse"); len(l) != 0 {
		t.Fatalf("sparse after disabling: %v", info)
	}

	// Linked working copies: commit inside one, refuse dirty removal, refuse escapes.
	wtDir := filepath.Join(root, "wt-work")
	wt := h.must("WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": wtDir, "branch": "wt-branch", "create": true})
	if wt["path"] != wtDir || wt["branch"] != "wt-branch" || wt["main"] != false {
		t.Fatalf("addWorktree: %v", wt)
	}
	write(t, wtDir, "WT", []byte("from worktree\n"))
	if _, err := h.call("WorkingCopy.stage", h.ty.MustStruct("Paths", map[string]any{"repo": wtDir, "paths": []any{}})); err != nil {
		t.Fatalf("stage in worktree: %v", err)
	}
	if _, err := h.call("WorkingCopy.commit", h.ty.MustStruct("Commit", map[string]any{"repo": wtDir, "message": "In worktree", "paths": []any{}})); err != nil {
		t.Fatalf("commit in worktree: %v", err)
	}
	// Dirty by modification and by untracked file are both refused without force.
	write(t, wtDir, "WT", []byte("edited\n"))
	if _, err := h.call("WorkingCopy.removeWorktree", h.ty.MustStruct("RemoveWorktree", map[string]any{"repo": dir, "path": wtDir, "force": false})); code(err) != status.FailedPrecondition {
		t.Fatalf("remove modified worktree: %v", err)
	}
	h.must("WorkingCopy.removeWorktree", "RemoveWorktree", map[string]any{"path": wtDir, "force": true})

	wt2Dir := filepath.Join(root, "wt-untracked")
	h.must("WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": wt2Dir, "branch": "wt-branch", "create": false})
	write(t, wt2Dir, "UNTRACKED", []byte("untracked\n"))
	if _, err := h.call("WorkingCopy.removeWorktree", h.ty.MustStruct("RemoveWorktree", map[string]any{"repo": dir, "path": wt2Dir, "force": false})); code(err) != status.FailedPrecondition {
		t.Fatalf("remove untracked worktree: %v", err)
	}
	// Branch already checked out in wt2Dir cannot be checked out again elsewhere.
	if _, err := h.call("WorkingCopy.addWorktree", h.ty.MustStruct("NewWorktree", map[string]any{"repo": dir, "path": filepath.Join(root, "wt-dup-branch"), "branch": "wt-branch", "create": false})); code(err) != status.FailedPrecondition {
		t.Fatalf("duplicate branch checkout: %v", err)
	}
	h.must("WorkingCopy.removeWorktree", "RemoveWorktree", map[string]any{"path": wt2Dir, "force": true})

	// What it refuses.
	for what, in := range map[string]struct {
		method, typ string
		m           map[string]any
	}{
		"a path out":               {"Repository.read", "ReadFile", map[string]any{"path": "../secret"}},
		"a bad branch":             {"WorkingCopy.createBranch", "NewBranch", map[string]any{"name": "-f", "switch": false}},
		"an unknown group":         {"Repository.diff", "DiffQuery", map[string]any{"paths": []any{}, "group": "shelved"}},
		"an absolute path":         {"Repository.tree", "TreeQuery", map[string]any{"path": "/etc"}},
		"a branch twice":           {"WorkingCopy.createBranch", "NewBranch", map[string]any{"name": "hotfix", "switch": false}},
		"an unknown branch":        {"WorkingCopy.switchBranch", "BranchRef", map[string]any{"branch": "nowhere"}},
		"worktree relative path":   {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": "wt-rel", "branch": "wt-rel", "create": true}},
		"worktree dotdot rel":      {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": "../escape", "branch": "wt-rel", "create": true}},
		"worktree outside root":    {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": "/etc/wt", "branch": "wt-out", "create": true}},
		"worktree escape via ..":   {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(dir, "..", "..", "escape"), "branch": "wt-esc", "create": true}},
		"worktree nul path":        {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(root, "wt\x00bad"), "branch": "wt-nul", "create": true}},
		"worktree bad branch":      {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(root, "wt-badb"), "branch": "-f", "create": true}},
		"worktree from no create":  {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(root, "wt-from"), "branch": "main", "create": false, "from": "main"}},
		"worktree branch exists":   {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(root, "wt-ex"), "branch": "hotfix", "create": true}},
		"worktree path exists":     {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": dir, "branch": "wt-dup-path", "create": true}},
		"worktree missing branch":  {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(root, "wt-miss"), "branch": "nowhere", "create": false}},
		"remove missing worktree":  {"WorkingCopy.removeWorktree", "RemoveWorktree", map[string]any{"path": filepath.Join(root, "wt-missing"), "force": false}},
		"remove outside root":      {"WorkingCopy.removeWorktree", "RemoveWorktree", map[string]any{"path": "/etc/wt", "force": false}},
		"remove escape via ..":     {"WorkingCopy.removeWorktree", "RemoveWorktree", map[string]any{"path": filepath.Join(dir, "..", "..", "escape"), "force": false}},
		"remove relative worktree": {"WorkingCopy.removeWorktree", "RemoveWorktree", map[string]any{"path": "../escape", "force": false}},
	} {
		in.m["repo"] = dir
		_, err := h.call(in.method, h.ty.MustStruct(in.typ, in.m))
		want := map[string]status.Code{
			"a branch twice":          status.AlreadyExists,
			"worktree branch exists":  status.AlreadyExists,
			"worktree path exists":    status.AlreadyExists,
			"an unknown branch":       status.NotFound,
			"worktree outside root":   status.NotFound,
			"worktree escape via ..":  status.NotFound,
			"worktree missing branch": status.NotFound,
			"remove missing worktree": status.NotFound,
			"remove outside root":     status.NotFound,
			"remove escape via ..":    status.NotFound,
		}[what]
		if want == 0 {
			want = status.InvalidArgument
		}
		if code(err) != want {
			t.Fatalf("%s: %v, want %s", what, err, want)
		}
	}
}

// TestCheckpointIdentity holds that a checkpoint works without the
// person's git identity and leaves no temporary index behind.
func TestCheckpointIdentity(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	git(t, dir, "config", "--unset", "user.name")
	git(t, dir, "config", "--unset", "user.email")
	h := serve(t, root, dir)
	write(t, dir, "a.txt", []byte("one\n"))
	cp := h.must("Repository.checkpoint", "Checkpoint", map[string]any{"name": "turn/one"})
	if who := git(t, dir, "show", "-s", "--format=%an <%ae>", cp["commit"].(string)); who != "Rookery <rookery@localhost>" {
		t.Fatalf("the checkpoint's author: %s", who)
	}
	gitDir := git(t, dir, "rev-parse", "--absolute-git-dir")
	entries, err := os.ReadDir(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "rookery-checkpoint-index-") {
			t.Fatalf("a temporary index is left at %s", e.Name())
		}
	}
}

func TestWebURL(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	h := serve(t, root, dir)
	for url, want := range map[string]string{
		"https://git.example.com/studio/game.git":             "https://git.example.com/studio/game",
		"https://ada:hunter2@git.example.com/studio/game.git": "https://git.example.com/studio/game",
		"ssh://git@git.example.com:2222/studio/game.git":      "https://git.example.com/studio/game",
		"/srv/git/game.git":                                   "",
	} {
		git(t, dir, "config", "remote.origin.url", url)
		info := h.must("Repository.info", "Repo", map[string]any{})
		if got, _ := info["webUrl"].(string); got != want {
			t.Fatalf("%s: %q, want %q", url, got, want)
		}
	}
}

// TestSearchBadRegexp holds that a regular expression git can't read is the
// caller's mistake.
func TestSearchBadRegexp(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	h := serve(t, root, dir)
	write(t, dir, "a.txt", []byte("one\n"))
	_, err := h.call("Repository.search", h.ty.MustStruct("SearchQuery", map[string]any{"repo": dir, "text": "(", "regexp": true,
		"paths": []any{}}))
	if code(err) != status.InvalidArgument {
		t.Fatalf("a bad regular expression: %v", err)
	}
}

// TestDiscardStagedNewFile holds that discarding a staged new file removes
// it from the index and the working copy, rather than leaving it untracked.
func TestDiscardStagedNewFile(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	h := serve(t, root, dir)
	write(t, dir, "a.txt", []byte("one\n"))
	h.must("WorkingCopy.stage", "Paths", map[string]any{"paths": []any{}})
	h.must("WorkingCopy.commit", "Commit", map[string]any{"message": "First", "paths": []any{}})
	write(t, dir, "new.txt", []byte("new\n"))
	h.must("WorkingCopy.stage", "Paths", map[string]any{"paths": []any{"new.txt"}})
	st := h.must("WorkingCopy.discard", "Paths", map[string]any{"paths": []any{"new.txt"}})
	if changes := sval.List(st, "changes"); len(changes) != 0 {
		t.Fatalf("changes after discarding a staged new file: %v", changes)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new.txt after discarding: %v", err)
	}
}

// TestSearchStopsAtMax holds that a search stops reading git's output at
// its cap instead of reading every match first. A long line, over the
// scanner's first buffer, is part of the output it reads.
func TestSearchStopsAtMax(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	h := serve(t, root, dir)
	var b strings.Builder
	for i := range 25 {
		fmt.Fprintf(&b, "needle %d\n", i)
	}
	b.WriteString("needle ")
	b.WriteString(strings.Repeat("x", 200<<10))
	b.WriteString("\n")
	write(t, dir, "a.txt", []byte(b.String()))

	out, err := h.call("Repository.search", h.ty.MustStruct("SearchQuery", map[string]any{"repo": dir, "text": "needle",
		"max": uint64(5), "paths": []any{}}))
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	res, err := h.ty.Fields("SearchResult", out)
	if err != nil {
		t.Fatal(err)
	}
	matches, _ := res["matches"].([]any)
	if len(matches) != 5 {
		t.Fatalf("got %d matches, want 5", len(matches))
	}
	if res["truncated"] != true {
		t.Fatalf("truncated = %v, want true", res["truncated"])
	}
}

// TestRefusesOptions holds that nothing a caller sends reaches git as an
// option: not a made-up log cursor, nor a revision or branch that starts
// with -.
func TestRefusesOptions(t *testing.T) {
	gitEnv(t)
	root, dir := newRepo(t)
	h := serve(t, root, dir)
	write(t, dir, "README", []byte("A game\n"))
	h.must("WorkingCopy.stage", "Paths", map[string]any{"paths": []any{}})
	h.must("WorkingCopy.commit", "Commit", map[string]any{"message": "Start", "paths": []any{}})
	h.must("WorkingCopy.createBranch", "NewBranch", map[string]any{"name": "feature", "switch": false})

	target := filepath.Join(root, "written")
	for _, cursor := range []string{"--output=" + target + " 0", "HEAD 0", "0123 0", strings.Repeat("a", 40) + " 0"} {
		_, err := h.call("Repository.log", h.ty.MustStruct("LogQuery", map[string]any{"repo": dir,
			"after": []byte(base64.RawURLEncoding.EncodeToString([]byte(cursor)))}))
		want := status.InvalidArgument
		if strings.HasPrefix(cursor, "aaaa") {
			want = status.NotFound // a full id, of no commit here
		}
		if code(err) != want {
			t.Fatalf("the cursor %q: %v, want %s", cursor, err, want)
		}
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("a cursor made git write %s: %v", target, err)
	}

	opt := "--output=" + target
	for what, in := range map[string]struct {
		method, typ string
		m           map[string]any
	}{
		"log from":             {"Repository.log", "LogQuery", map[string]any{"from": opt}},
		"revision":             {"Repository.revision", "RevisionRef", map[string]any{"revision": opt}},
		"diff from":            {"Repository.diff", "DiffQuery", map[string]any{"from": opt, "paths": []any{}}},
		"diff to":              {"Repository.diff", "DiffQuery", map[string]any{"to": opt, "paths": []any{}}},
		"tree revision":        {"Repository.tree", "TreeQuery", map[string]any{"revision": opt}},
		"read revision":        {"Repository.read", "ReadFile", map[string]any{"revision": opt, "path": "README"}},
		"push branch":          {"WorkingCopy.push", "Push", map[string]any{"branch": opt}},
		"switch branch":        {"WorkingCopy.switchBranch", "BranchRef", map[string]any{"branch": opt}},
		"create branch name":   {"WorkingCopy.createBranch", "NewBranch", map[string]any{"name": opt, "switch": false}},
		"create branch from":   {"WorkingCopy.createBranch", "NewBranch", map[string]any{"name": "other", "from": opt, "switch": false}},
		"delete branch":        {"WorkingCopy.deleteBranch", "BranchRef", map[string]any{"branch": opt}},
		"merge source":         {"WorkingCopy.merge", "Merge", map[string]any{"source": opt, "target": "feature"}},
		"merge target":         {"WorkingCopy.merge", "Merge", map[string]any{"source": "main", "target": opt}},
		"add worktree path":    {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": opt, "branch": "wt", "create": true}},
		"add worktree branch":  {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(root, "wt-opt"), "branch": opt, "create": true}},
		"add worktree from":    {"WorkingCopy.addWorktree", "NewWorktree", map[string]any{"path": filepath.Join(root, "wt-opt"), "branch": "wt-opt", "create": true, "from": opt}},
		"remove worktree path": {"WorkingCopy.removeWorktree", "RemoveWorktree", map[string]any{"path": opt, "force": false}},
		"a path":               {"Repository.read", "ReadFile", map[string]any{"path": "-p"}},
	} {
		in.m["repo"] = dir
		_, err := h.call(in.method, h.ty.MustStruct(in.typ, in.m))
		want := status.InvalidArgument
		if what == "a path" {
			want = status.NotFound // a file named -p, which isn't there
		}
		if code(err) != want {
			t.Fatalf("%s: %v, want %s", what, err, want)
		}
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("an option reached git and wrote %s: %v", target, err)
	}
}
