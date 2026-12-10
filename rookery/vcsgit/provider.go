package vcsgit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// Abilities are what git does: no locks, stacks or server-side commits.
var Abilities = []string{"workingCopy", "staging", "localCommits", "rewrite", "branches", "merge", "tags", "sparse", "worktrees"}

const (
	logDefault     = 50
	logMax         = 200
	readDefault    = 1 << 20
	filesDefault   = 20000
	filesMost      = 100000
	searchDefault  = 500
	searchMost     = 5000
	searchLineMost = 1000
	// diffMax bounds the patch text of one diff when the caller sets no
	// maxBytes.
	diffMax = 8 << 20
	// The groups of a working copy's changes.
	staged   = "staged"
	unstaged = "unstaged"
)

// Options are a provider's.
type Options struct {
	Host Host
	// Wire turns the Host's own errors into errors for the caller; nil
	// leaves them as they are.
	Wire func(error) error
}

type provider struct {
	o Options
	t *sval.Types
}

// Facet is the provider's rookery.vcs@1 facet, published under name.
func Facet(name string, o Options) (*node.Facet, error) {
	if o.Wire == nil {
		o.Wire = func(err error) error { return err }
	}
	p := &provider{o: o, t: sval.New(conform.Facet(interfaces.Vcs, name))}
	unable := func(typ, ability string) session.Handler {
		return p.h(typ, func(context.Context, *repo, map[string]any) (any, error) {
			return nil, session.Errorf(status.FailedPrecondition, "git has no %s", ability)
		})
	}
	return conform.Bind(interfaces.Vcs, name, map[string]session.Handler{
		"Repository.info":              p.h("Repo", p.info),
		"Repository.branches":          p.h("Repo", p.branches),
		"Repository.tags":              p.h("Repo", p.tags),
		"Repository.log":               p.h("LogQuery", p.log),
		"Repository.revision":          p.h("RevisionRef", p.revision),
		"Repository.diff":              p.h("DiffQuery", p.diff),
		"Repository.tree":              p.h("TreeQuery", p.tree),
		"Repository.read":              p.h("ReadFile", p.read),
		"Repository.files":             p.h("FilesQuery", p.files),
		"Repository.search":            p.h("SearchQuery", p.search),
		"Repository.mergeBase":         p.h("MergeBaseQuery", p.mergeBase),
		"Repository.checkpoint":        p.h("Checkpoint", p.checkpoint),
		"Repository.restoreCheckpoint": p.h("Checkpoint", p.restoreCheckpoint),
		"Repository.checkpoints":       p.h("CheckpointPrefix", p.checkpoints),
		"Repository.deleteCheckpoints": p.h("CheckpointPrefix", p.deleteCheckpoints),
		"WorkingCopy.status":           p.h("Repo", func(ctx context.Context, r *repo, _ map[string]any) (any, error) { return p.status(ctx, r) }),
		"WorkingCopy.stage":            p.h("Paths", p.stage),
		"WorkingCopy.unstage":          p.h("Paths", p.unstage),
		"WorkingCopy.commit":           p.h("Commit", func(ctx context.Context, r *repo, in map[string]any) (any, error) { return p.commit(ctx, r, in, false) }),
		"WorkingCopy.push":             p.h("Push", p.push),
		"WorkingCopy.switchBranch":     p.h("BranchRef", p.switchBranch),
		"WorkingCopy.createBranch":     p.h("NewBranch", p.createBranch),
		"WorkingCopy.deleteBranch":     p.h("BranchRef", p.deleteBranch),
		"WorkingCopy.merge":            p.h("Merge", p.merge),
		"WorkingCopy.amend":            p.h("Commit", func(ctx context.Context, r *repo, in map[string]any) (any, error) { return p.commit(ctx, r, in, true) }),
		"WorkingCopy.stack":            unable("Repo", "stacks"),
		"WorkingCopy.locks":            unable("Repo", "locks"),
		"WorkingCopy.lock":             unable("Paths", "locks"),
		"WorkingCopy.unlock":           unable("Paths", "locks"),
		"WorkingCopy.setSparse":        p.h("Sparse", p.setSparse),
		"WorkingCopy.worktrees":        p.h("Repo", p.worktrees),
		"WorkingCopy.addWorktree":      p.h("NewWorktree", p.addWorktree),
		"WorkingCopy.removeWorktree":   p.h("RemoveWorktree", p.removeWorktree),
		"WorkingCopy.discard":          p.h("Paths", p.discard),
		"WorkingCopy.apply":            p.h("ApplyPatch", p.apply),
	})
}

// repo is a working copy a call is about.
type repo struct {
	p   *provider
	dir string
}

func (p *provider) h(typ string, body func(ctx context.Context, r *repo, in map[string]any) (any, error)) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		v, err := call.Input()
		if err != nil {
			return nil, err
		}
		in, err := p.t.Fields(typ, v)
		if err != nil {
			return nil, err
		}
		r, err := p.open(ctx, sval.String(in, "repo"))
		if err != nil {
			return nil, err
		}
		out, err := body(ctx, r, in)
		return out, p.wire(err)
	})
}

// open finds the working copy a locator names, which has to be the top of
// one: a folder inside a checkout is not a repository of its own.
func (p *provider) open(ctx context.Context, locator string) (*repo, error) {
	dir, err := p.o.Host.Locate(locator)
	if err != nil {
		return nil, p.wire(err)
	}
	r := &repo{p: p, dir: dir}
	top, err := r.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil || filepath.Clean(strings.TrimSpace(string(top))) != filepath.Clean(dir) {
		return nil, p.t.NotFound("repository", locator)
	}
	return r, nil
}

func (p *provider) wire(err error) error {
	if err == nil {
		return nil
	}
	var se *session.Error
	if errors.As(err, &se) {
		return err
	}
	var ge *GitError
	if errors.As(err, &ge) {
		return session.Errorf(status.FailedPrecondition, "%s", ge.Message())
	}
	switch {
	case errors.Is(err, fs.ErrInvalid):
		return session.Errorf(status.InvalidArgument, "%v", err)
	case errors.Is(err, fs.ErrNotExist):
		return session.Errorf(status.NotFound, "%v", err)
	case errors.Is(err, fs.ErrPermission):
		return session.Errorf(status.PermissionDenied, "%v", err)
	case errors.Is(err, context.DeadlineExceeded):
		return session.Errorf(status.DeadlineExceeded, "%v", err)
	}
	return p.o.Wire(err)
}

// git runs git in the working copy. Whatever a caller sent goes after
// --end-of-options or --, never among the options: revisions as oids,
// names checked by branchName, and paths as literal pathspecs.
func (r *repo) git(ctx context.Context, args ...string) ([]byte, error) {
	return r.p.o.Host.Git(ctx, r.dir, args...)
}

func (r *repo) gitLines(ctx context.Context, fn func(line []byte) bool, args ...string) error {
	return r.p.o.Host.GitLines(ctx, r.dir, fn, args...)
}

// gitEnv runs git with extra variables in its environment, such as a
// temporary index that keeps a checkpoint off the real one.
func (r *repo) gitEnv(ctx context.Context, env map[string]string, args ...string) ([]byte, error) {
	return r.p.o.Host.GitWithEnv(ctx, r.dir, env, args...)
}

func (r *repo) line(ctx context.Context, args ...string) string {
	out, err := r.git(ctx, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ---- references

// oid is a full object id: 40 hex digits, or 64 in a SHA-256 repository.
// Only git's own answers make one, so an oid among git's arguments is
// never an option, nor a name git would look up again.
type oid string

var oidPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

func parseOID(s string) (oid, bool) {
	s = strings.TrimSpace(s)
	if !oidPattern.MatchString(s) {
		return "", false
	}
	return oid(s), true
}

func oids(ids []oid) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}

// resolve turns a revision or branch into its commit's id. A ref that
// looks like an option is refused before git sees it.
func (r *repo) resolve(ctx context.Context, ref string) (oid, error) {
	if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\x00\n") {
		return "", session.Errorf(status.InvalidArgument, "%q is not a revision", ref)
	}
	id, ok := parseOID(r.line(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}"))
	if !ok {
		return "", r.p.t.NotFound("revision", ref)
	}
	return id, nil
}

// head is the current commit, or "" on a branch with no commits yet.
func (r *repo) head(ctx context.Context) oid {
	id, _ := parseOID(r.line(ctx, "rev-parse", "--verify", "--quiet", "HEAD"))
	return id
}

func (r *repo) current(ctx context.Context) string {
	return r.line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
}

func (r *repo) isBranch(ctx context.Context, name string) bool {
	_, err := r.git(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

func (p *provider) branchName(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " ~^:?*[\\\x00\n") || strings.Contains(name, "..") ||
		strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, "/") || strings.HasPrefix(name, "/") || strings.Contains(name, "@{") {
		return session.Errorf(status.InvalidArgument, "%q is not a branch name", name)
	}
	return nil
}

// emptyTree is the id of the tree with nothing in it, in the repository's
// object format.
func (r *repo) emptyTree(ctx context.Context) oid {
	if r.line(ctx, "rev-parse", "--show-object-format") == "sha256" {
		return "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	}
	return "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
}

// relPath checks a path of the repository: relative, with / between
// parts and no way out.
func relPath(p string, empty bool) (string, error) {
	if p == "" && empty {
		return "", nil
	}
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) || path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") {
		return "", session.Errorf(status.InvalidArgument, "%q is not a path of the repository", p)
	}
	return p, nil
}

// pathspecs are paths for git, taken literally.
func pathspecs(ps []string) ([]string, error) {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		if _, err := relPath(p, false); err != nil {
			return nil, err
		}
		out = append(out, ":(literal)"+p)
	}
	return out, nil
}

func strs(l []any) []string {
	out := make([]string, 0, len(l))
	for _, v := range l {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// ---- reading

func (p *provider) info(ctx context.Context, r *repo, _ map[string]any) (any, error) {
	ab := make([]any, len(Abilities))
	for i, a := range Abilities {
		ab[i] = p.t.Enum("Ability." + a)
	}
	m := map[string]any{"label": filepath.Base(r.dir), "abilities": ab, "sparse": []any{}}
	cur := r.current(ctx)
	if cur != "" {
		m["current"] = cur
	}
	if def := r.defaultBranch(ctx, cur); def != "" {
		m["defaultBranch"] = def
	}
	if r.line(ctx, "config", "--bool", "core.sparseCheckout") == "true" {
		if out, err := r.git(ctx, "sparse-checkout", "list"); err == nil {
			m["sparse"] = anys(strings.Fields(string(out)))
		}
	}
	if u := webURL(r.line(ctx, "config", "--get", "remote.origin.url")); u != "" {
		m["webUrl"] = u
	}
	return p.t.MustStruct("RepoInfo", m), nil
}

// defaultBranch is the branch the remote's HEAD names, else main or
// master when there is one, else the current branch.
func (r *repo) defaultBranch(ctx context.Context, cur string) string {
	if s := r.line(ctx, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); s != "" {
		return strings.TrimPrefix(s, "origin/")
	}
	for _, b := range []string{"main", "master"} {
		if r.isBranch(ctx, b) {
			return b
		}
	}
	return cur
}

// webURL is where people see a remote on the web, from its URL: https as
// it is, and scp-like or ssh URLs of a host as https. Credentials in a URL
// never leave.
func webURL(u string) string {
	u = strings.TrimSuffix(strings.TrimSpace(u), ".git")
	switch {
	case strings.HasPrefix(u, "https://"):
		rest := strings.TrimPrefix(u, "https://")
		if at := strings.Index(rest, "@"); at >= 0 && at < strings.Index(rest+"/", "/") {
			rest = rest[at+1:]
		}
		return "https://" + rest
	case strings.HasPrefix(u, "ssh://"):
		rest := strings.TrimPrefix(u, "ssh://")
		if at := strings.Index(rest, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		host, p, ok := strings.Cut(rest, "/")
		if !ok {
			return ""
		}
		host, _, _ = strings.Cut(host, ":")
		return "https://" + host + "/" + p
	case strings.Contains(u, "@") && strings.Contains(u, ":") && !strings.Contains(u, "://"):
		_, rest, _ := strings.Cut(u, "@")
		host, p, _ := strings.Cut(rest, ":")
		return "https://" + host + "/" + strings.TrimPrefix(p, "/")
	}
	return ""
}

func (p *provider) branches(ctx context.Context, r *repo, _ map[string]any) (any, error) {
	list, err := r.branchList(ctx)
	if err != nil {
		return nil, err
	}
	return list, nil
}

func (r *repo) branchList(ctx context.Context) ([]any, error) {
	out, err := r.git(ctx, "for-each-ref", "--format=%(refname:short)%00%(objectname)%00%(upstream:short)%00%(upstream:track,nobracket)%00%(HEAD)",
		"refs/heads")
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(l, "\x00")
		if len(f) != 5 {
			continue
		}
		m := map[string]any{"name": f[0], "label": f[0], "head": f[1], "current": f[4] == "*"}
		if f[2] != "" {
			m["upstream"] = f[2]
			m["ahead"], m["behind"] = uint64(0), uint64(0)
			for _, part := range strings.Split(f[3], ", ") {
				k, n, _ := strings.Cut(part, " ")
				if v, err := strconv.ParseUint(n, 10, 64); err == nil && (k == "ahead" || k == "behind") {
					m[k] = v
				}
			}
		}
		list = append(list, r.p.t.MustStruct("Branch", m))
	}
	return list, nil
}

func (p *provider) tags(ctx context.Context, r *repo, _ map[string]any) (any, error) {
	out, err := r.git(ctx, "for-each-ref", "--format=%(refname:short)%00%(objecttype)%00%(objectname)%00%(*objectname)%00%(contents:subject)",
		"refs/tags")
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(l, "\x00")
		if len(f) != 5 {
			continue
		}
		m := map[string]any{"name": f[0], "revision": f[2]}
		if f[1] == "tag" {
			m["revision"] = f[3]
			if f[4] != "" {
				m["message"] = f[4]
			}
		}
		list = append(list, p.t.MustStruct("Tag", m))
	}
	return list, nil
}

// logFormat is a commit's fields, each record starting with \x1e and the
// fields apart by \x1f.
const logFormat = "--format=%x1e%H%x1f%h%x1f%P%x1f%an%x1f%ae%x1f%aI%x1f%B"

type commitInfo struct {
	id, label, name, email, message string
	parents                         []string
	at                              time.Time
}

func parseLog(out []byte) []commitInfo {
	var list []commitInfo
	for _, rec := range strings.Split(string(out), "\x1e") {
		f := strings.Split(rec, "\x1f")
		if len(f) != 7 {
			continue
		}
		at, _ := time.Parse(time.RFC3339, f[5])
		list = append(list, commitInfo{id: f[0], label: f[1], parents: strings.Fields(f[2]), name: f[3], email: f[4], at: at,
			message: strings.TrimRight(f[6], "\n")})
	}
	return list
}

// drafts are those of ids no remote-tracking branch reaches: commits not
// pushed anywhere.
func (r *repo) drafts(ctx context.Context, ids []oid) map[string]bool {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out
	}
	if r.line(ctx, "for-each-ref", "--count=1", "--format=x", "refs/remotes") == "" {
		for _, id := range ids {
			out[string(id)] = true
		}
		return out
	}
	// The second --not makes the ids that follow count again.
	list, err := r.git(ctx, append([]string{"rev-list", "--not", "--remotes", "--not", "--end-of-options"}, oids(ids)...)...)
	if err != nil {
		return out
	}
	for _, id := range strings.Fields(string(list)) {
		out[id] = true
	}
	return out
}

func (p *provider) revisionOut(c commitInfo, draft bool, changes []any) any {
	sig := map[string]any{"name": c.name}
	if c.email != "" {
		sig["email"] = c.email
	}
	m := map[string]any{"id": c.id, "label": c.label, "parents": anys(c.parents), "author": p.t.MustStruct("Signature", sig), "at": c.at,
		"message": c.message, "draft": draft}
	if changes != nil {
		m["changes"] = changes
	}
	return p.t.MustStruct("Revision", m)
}

func (p *provider) log(ctx context.Context, r *repo, in map[string]any) (any, error) {
	limit := int(sval.Uint(in, "limit"))
	if limit <= 0 || limit > logMax {
		limit = logDefault
	}
	var start oid
	skip := 0
	if after, _ := in["after"].([]byte); len(after) > 0 {
		// The cursor holds where the log started and how far it got, so
		// a branch that moves doesn't shift the pages. A caller can make
		// one up: only a commit's full id is taken from it.
		raw, err := base64.RawURLEncoding.DecodeString(string(after))
		s, n, ok := strings.Cut(string(raw), " ")
		k, kerr := strconv.Atoi(n)
		id, isID := parseOID(s)
		if err != nil || !ok || kerr != nil || k < 0 || !isID {
			return nil, session.Errorf(status.InvalidArgument, "the cursor is not one this provider gave")
		}
		if start, err = r.resolve(ctx, string(id)); err != nil {
			return nil, err
		}
		skip = k
	}
	if start == "" {
		from := sval.String(in, "from")
		if from == "" {
			if start = r.head(ctx); start == "" {
				return p.t.MustStruct("LogPage", map[string]any{"revisions": []any{}}), nil
			}
		} else {
			id, err := r.resolve(ctx, from)
			if err != nil {
				return nil, err
			}
			start = id
		}
	}
	args := []string{"log", logFormat, "--skip=" + strconv.Itoa(skip), "-n", strconv.Itoa(limit + 1), "--end-of-options", string(start), "--"}
	if ps := sval.String(in, "path"); ps != "" {
		spec, err := pathspecs([]string{ps})
		if err != nil {
			return nil, err
		}
		args = append(args, spec...)
	}
	out, err := r.git(ctx, args...)
	if err != nil {
		return nil, err
	}
	list := parseLog(out)
	page := map[string]any{}
	if len(list) > limit {
		list = list[:limit]
		page["next"] = []byte(base64.RawURLEncoding.EncodeToString([]byte(string(start) + " " + strconv.Itoa(skip+limit))))
	}
	var ids []oid
	for _, c := range list {
		if id, ok := parseOID(c.id); ok {
			ids = append(ids, id)
		}
	}
	drafts := r.drafts(ctx, ids)
	revs := make([]any, len(list))
	for i, c := range list {
		revs[i] = p.revisionOut(c, drafts[c.id], nil)
	}
	page["revisions"] = revs
	return p.t.MustStruct("LogPage", page), nil
}

func (p *provider) revision(ctx context.Context, r *repo, in map[string]any) (any, error) {
	id, err := r.resolve(ctx, sval.String(in, "revision"))
	if err != nil {
		return nil, err
	}
	out, err := r.git(ctx, "log", "-1", logFormat, "--end-of-options", string(id), "--")
	if err != nil {
		return nil, err
	}
	list := parseLog(out)
	if len(list) != 1 {
		return nil, p.t.NotFound("revision", string(id))
	}
	c := list[0]
	from := r.emptyTree(ctx)
	if len(c.parents) > 0 {
		if pid, ok := parseOID(c.parents[0]); ok {
			from = pid
		}
	}
	files, err := r.files(ctx, diffOf{revs: []oid{from, id}}, nil)
	if err != nil {
		return nil, err
	}
	changes := make([]any, len(files))
	for i, f := range files {
		changes[i] = p.changeOut(f, "")
	}
	return p.revisionOut(c, r.drafts(ctx, []oid{id})[string(id)], changes), nil
}

// fileChange is a file a diff names.
type fileChange struct {
	path, from, kind string
	binary           bool
}

var statusKinds = map[byte]string{'A': "added", 'M': "modified", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "typeChanged",
	'U': "conflicted", '?': "untracked"}

// diffOf is what a diff compares: revisions, with the index in place of
// the working copy when cached; none is the index against the working copy.
type diffOf struct {
	cached bool
	revs   []oid
}

// args are git diff's arguments for it, after flags.
func (d diffOf) args(flags ...string) []string {
	out := append([]string{"diff"}, flags...)
	if d.cached {
		out = append(out, "--cached")
	}
	return append(append(out, "--end-of-options"), oids(d.revs)...)
}

// files are the files a diff names, in git's order, with whether each is
// binary.
func (r *repo) files(ctx context.Context, d diffOf, specs []string) ([]fileChange, error) {
	names, err := r.git(ctx, append(append(d.args("--no-ext-diff", "--no-textconv", "-M", "-z", "--name-status"), "--"), specs...)...)
	if err != nil {
		return nil, err
	}
	nums, err := r.git(ctx, append(append(d.args("--no-ext-diff", "--no-textconv", "-M", "-z", "--numstat"), "--"), specs...)...)
	if err != nil {
		return nil, err
	}
	var list []fileChange
	f := strings.Split(string(names), "\x00")
	for i := 0; i < len(f) && f[i] != ""; {
		st := f[i]
		c := fileChange{kind: statusKinds[st[0]]}
		if c.kind == "" {
			c.kind = "modified"
		}
		if (st[0] == 'R' || st[0] == 'C') && i+2 < len(f) {
			c.from, c.path = f[i+1], f[i+2]
			i += 3
		} else if i+1 < len(f) {
			c.path = f[i+1]
			i += 2
		} else {
			break
		}
		list = append(list, c)
	}
	// --numstat -z: "added\tdeleted\tpath\0", or for a rename
	// "added\tdeleted\t\0from\0to\0"; a binary file counts "-".
	n := strings.Split(string(nums), "\x00")
	k := 0
	for i := 0; i < len(n) && n[i] != "" && k < len(list); k++ {
		parts := strings.SplitN(n[i], "\t", 3)
		if len(parts) == 3 {
			list[k].binary = parts[0] == "-" && parts[1] == "-"
		}
		if len(parts) == 3 && parts[2] == "" {
			i += 3
		} else {
			i++
		}
	}
	return list, nil
}

func (p *provider) changeOut(f fileChange, group string) any {
	m := map[string]any{"path": f.path, "kind": p.t.Enum("ChangeKind." + f.kind), "binary": f.binary}
	if f.from != "" {
		m["from"] = f.from
	}
	if group != "" {
		m["group"] = group
	}
	return p.t.MustStruct("PathChange", m)
}

func (p *provider) diff(ctx context.Context, r *repo, in map[string]any) (any, error) {
	specs, err := pathspecs(strs(sval.List(in, "paths")))
	if err != nil {
		return nil, err
	}
	var d diffOf
	from, to, group := sval.String(in, "from"), sval.String(in, "to"), sval.String(in, "group")
	base := func() (oid, error) {
		if from != "" {
			return r.resolve(ctx, from)
		}
		if h := r.head(ctx); h != "" {
			return h, nil
		}
		return r.emptyTree(ctx), nil
	}
	switch {
	case to != "":
		if group != "" {
			return nil, session.Errorf(status.InvalidArgument, "a group is of the working copy: leave to out")
		}
		t, err := r.resolve(ctx, to)
		if err != nil {
			return nil, err
		}
		var f oid
		if from != "" {
			if f, err = r.resolve(ctx, from); err != nil {
				return nil, err
			}
		} else if parent, ok := parseOID(r.line(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", string(t)+"^1")); ok {
			f = parent
		} else {
			f = r.emptyTree(ctx)
		}
		d.revs = []oid{f, t}
	case group == staged:
		b, err := base()
		if err != nil {
			return nil, err
		}
		d = diffOf{cached: true, revs: []oid{b}}
	case group == unstaged:
		if from != "" {
			return nil, session.Errorf(status.InvalidArgument, "unstaged changes are against the index: leave from out")
		}
	case group != "":
		return nil, session.Errorf(status.InvalidArgument, "git's groups are %s and %s", staged, unstaged)
	default:
		b, err := base()
		if err != nil {
			return nil, err
		}
		d.revs = []oid{b}
	}
	files, err := r.files(ctx, d, specs)
	if err != nil {
		return nil, err
	}
	budget := int(sval.Uint(in, "maxBytes"))
	if budget <= 0 || budget > diffMax {
		budget = diffMax
	}
	patches, err := r.patches(ctx, d, specs, len(files))
	if err != nil {
		return nil, err
	}
	out := make([]any, len(files))
	for i, f := range files {
		m := map[string]any{"path": f.path, "kind": p.t.Enum("ChangeKind." + f.kind), "binary": f.binary, "truncated": false}
		if f.from != "" {
			m["from"] = f.from
		}
		if !f.binary && patches != nil {
			switch pt := patches[i]; {
			case len(pt) > budget:
				m["truncated"] = true
				budget = 0
			case pt != "":
				m["patch"] = pt
				budget -= len(pt)
			}
		}
		out[i] = p.t.MustStruct("FileDiff", m)
	}
	return out, nil
}

// patches are the unified diffs of a diff's n files, in git's order, each
// from its first hunk: nil when git's patch doesn't split into n files.
func (r *repo) patches(ctx context.Context, d diffOf, specs []string, n int) ([]string, error) {
	if n == 0 {
		return []string{}, nil
	}
	out, err := r.git(ctx, append(append(d.args("--no-ext-diff", "--no-textconv", "--no-color", "-M", "-U3"), "--"), specs...)...)
	if err != nil {
		return nil, err
	}
	parts := bytes.Split(out, []byte("\ndiff --git "))
	if len(parts) != n || !bytes.HasPrefix(parts[0], []byte("diff --git ")) {
		return nil, nil
	}
	list := make([]string, n)
	for i, part := range parts {
		if at := bytes.Index(part, []byte("\n@@ ")); at >= 0 {
			list[i] = strings.TrimSuffix(string(part[at+1:]), "\n") + "\n"
		}
	}
	return list, nil
}

func (p *provider) tree(ctx context.Context, r *repo, in map[string]any) (any, error) {
	dir, err := relPath(sval.String(in, "path"), true)
	if err != nil {
		return nil, err
	}
	var list []Entry
	if rev := sval.String(in, "revision"); rev != "" {
		id, err := r.resolve(ctx, rev)
		if err != nil {
			return nil, err
		}
		args := []string{"ls-tree", "-z", "-l", "--end-of-options", string(id)}
		if dir != "" {
			if r.line(ctx, "cat-file", "-t", "--end-of-options", string(id)+":"+dir) != "tree" {
				return nil, p.t.NotFound("folder", dir)
			}
			args = append(args, "--", ":(literal)"+dir+"/")
		}
		out, err := r.git(ctx, args...)
		if err != nil {
			return nil, err
		}
		for _, rec := range strings.Split(string(out), "\x00") {
			meta, name, ok := strings.Cut(rec, "\t")
			f := strings.Fields(meta)
			if !ok || len(f) != 4 {
				continue
			}
			e := Entry{Name: path.Base(name), Kind: "other"}
			switch {
			case f[1] == "tree":
				e.Kind = "folder"
			case f[1] == "blob" && f[0] == "120000":
				e.Kind = "link"
			case f[1] == "blob":
				e.Kind = "file"
				e.Size, _ = strconv.ParseInt(f[3], 10, 64)
			}
			list = append(list, e)
		}
	} else {
		if list, err = p.o.Host.ReadDir(filepath.Join(r.dir, filepath.FromSlash(dir))); err != nil {
			return nil, err
		}
		if dir == "" {
			list = slices.DeleteFunc(list, func(e Entry) bool { return e.Name == ".git" })
		}
	}
	slices.SortFunc(list, func(a, b Entry) int {
		if (a.Kind == "folder") != (b.Kind == "folder") {
			if a.Kind == "folder" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	out := make([]any, len(list))
	for i, e := range list {
		m := map[string]any{"path": path.Join(dir, e.Name), "name": e.Name, "kind": p.t.Enum("EntryKind." + e.Kind)}
		if e.Kind == "file" {
			m["size"] = uint64(e.Size)
		}
		out[i] = p.t.MustStruct("TreeEntry", m)
	}
	return out, nil
}

func (p *provider) read(ctx context.Context, r *repo, in map[string]any) (any, error) {
	file, err := relPath(sval.String(in, "path"), false)
	if err != nil {
		return nil, err
	}
	off := int64(sval.Uint(in, "offset"))
	limit := int64(sval.Uint(in, "limit"))
	if limit <= 0 || limit > readDefault {
		limit = readDefault
	}
	var data []byte
	var size int64
	if rev := sval.String(in, "revision"); rev != "" {
		id, err := r.resolve(ctx, rev)
		if err != nil {
			return nil, err
		}
		obj := string(id) + ":" + file
		if r.line(ctx, "cat-file", "-t", "--end-of-options", obj) != "blob" {
			return nil, p.t.NotFound("file", file)
		}
		// -p prints a blob as it is; the type was checked above.
		blob, err := r.git(ctx, "cat-file", "-p", "--end-of-options", obj)
		if err != nil {
			return nil, err
		}
		if data, size, err = ReadAt(bytes.NewReader(blob), int64(len(blob)), off, limit); err != nil {
			return nil, err
		}
	} else if data, size, err = p.o.Host.ReadFile(filepath.Join(r.dir, filepath.FromSlash(file)), off, limit); err != nil {
		return nil, err
	}
	return p.t.MustStruct("FileContent", map[string]any{"path": file, "size": uint64(size), "data": data,
		"binary": bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0, "truncated": off+int64(len(data)) < size}), nil
}

func (p *provider) files(ctx context.Context, r *repo, in map[string]any) (any, error) {
	max := int(sval.Uint(in, "max"))
	if max <= 0 {
		max = filesDefault
	}
	if max > filesMost {
		max = filesMost
	}
	var out []byte
	var err error
	if rev := sval.String(in, "revision"); rev != "" {
		var id oid
		if id, err = r.resolve(ctx, rev); err != nil {
			return nil, err
		}
		out, err = r.git(ctx, "ls-tree", "-r", "-z", "--name-only", "--end-of-options", string(id))
	} else {
		out, err = r.git(ctx, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, s := range strings.Split(string(out), "\x00") {
		if s != "" {
			paths = append(paths, s)
		}
	}
	slices.Sort(paths)
	// ls-files lists a path twice in a conflict.
	paths = slices.Compact(paths)
	truncated := len(paths) > max
	if truncated {
		paths = paths[:max]
	}
	return p.t.MustStruct("FileList", map[string]any{"paths": anys(paths), "truncated": truncated}), nil
}

func (p *provider) search(ctx context.Context, r *repo, in map[string]any) (any, error) {
	text := sval.String(in, "text")
	if text == "" {
		return nil, session.Errorf(status.InvalidArgument, "search needs a text")
	}
	max := int(sval.Uint(in, "max"))
	if max <= 0 {
		max = searchDefault
	}
	if max > searchMost {
		max = searchMost
	}
	specs, err := pathspecs(strs(sval.List(in, "paths")))
	if err != nil {
		return nil, err
	}
	args := []string{"grep", "-z", "-n", "--column", "-I", "--no-color", "--untracked", "--max-count", "50"}
	if caseSensitive, _ := in["caseSensitive"].(bool); !caseSensitive {
		args = append(args, "-i")
	}
	if asRegexp, _ := in["regexp"].(bool); asRegexp {
		args = append(args, "-E")
	} else {
		args = append(args, "-F")
	}
	args = append(args, "-e", text, "--")
	args = append(args, specs...)
	matches := []any{}
	truncated := false
	err = r.gitLines(ctx, func(line []byte) bool {
		rec := string(line)
		if rec == "" {
			return true
		}
		parts := strings.SplitN(rec, "\x00", 4)
		if len(parts) != 4 {
			return true
		}
		nline, lerr := strconv.ParseUint(parts[1], 10, 32)
		col, cerr := strconv.ParseUint(parts[2], 10, 32)
		if lerr != nil || cerr != nil {
			return true
		}
		if len(matches) == max {
			truncated = true
			return false
		}
		txt := parts[3]
		if len(txt) > searchLineMost {
			n := searchLineMost
			for n > 0 && !utf8.RuneStart(txt[n]) {
				n--
			}
			txt = txt[:n]
		}
		matches = append(matches, p.t.MustStruct("SearchMatch", map[string]any{"path": parts[0], "line": uint32(nline),
			"column": uint32(col), "text": txt}))
		return true
	}, args...)
	if err != nil {
		var ge *GitError
		if errors.As(err, &ge) && ge.Code == 1 {
			// grep exits 1 when nothing matches.
			return p.t.MustStruct("SearchResult", map[string]any{"matches": []any{}, "truncated": false}), nil
		}
		if errors.As(err, &ge) && (ge.Code == 128 || ge.Code == 2) {
			// A regular expression grep can't read.
			return nil, session.Errorf(status.InvalidArgument, "%s", ge.Message())
		}
		return nil, err
	}
	return p.t.MustStruct("SearchResult", map[string]any{"matches": matches, "truncated": truncated}), nil
}

func (p *provider) mergeBase(ctx context.Context, r *repo, in map[string]any) (any, error) {
	a, b := sval.String(in, "a"), sval.String(in, "b")
	if a == "" || b == "" {
		return nil, session.Errorf(status.InvalidArgument, "merge base needs two revisions")
	}
	ra, err := r.resolve(ctx, a)
	if err != nil {
		return nil, err
	}
	rb, err := r.resolve(ctx, b)
	if err != nil {
		return nil, err
	}
	out := r.line(ctx, "merge-base", "--end-of-options", string(ra), string(rb))
	id, ok := parseOID(out)
	if !ok {
		return nil, session.Errorf(status.NotFound, "%s and %s share no ancestor", a, b)
	}
	return string(id), nil
}

// ---- checkpoints

var checkpointNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)

// checkpointName is what a caller may name a checkpoint: one or more
// parts without a way out of the ref's folder.
func checkpointName(name string) error {
	if name == "" || len(name) > 200 || !checkpointNamePattern.MatchString(name) || strings.Contains(name, "..") {
		return session.Errorf(status.InvalidArgument, "%q is not a checkpoint name", name)
	}
	return nil
}

func checkpointRef(name string) string { return "refs/checkpoints/" + name }

func (p *provider) checkpoint(ctx context.Context, r *repo, in map[string]any) (any, error) {
	name := sval.String(in, "name")
	if err := checkpointName(name); err != nil {
		return nil, err
	}
	gitDir := r.line(ctx, "rev-parse", "--absolute-git-dir")
	if gitDir == "" {
		return nil, fmt.Errorf("git gave no directory for the repository")
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	index := filepath.Join(gitDir, "rookery-checkpoint-index-"+fmt.Sprintf("%x", nonce))
	defer func() { _ = r.p.o.Host.Remove(index) }()
	env := map[string]string{"GIT_INDEX_FILE": index}
	head := r.head(ctx)
	if head != "" {
		// An unborn branch has no tree to start a temporary index from.
		if _, err := r.gitEnv(ctx, env, "read-tree", string(head)); err != nil {
			return nil, err
		}
	}
	if _, err := r.gitEnv(ctx, env, "add", "-A", "--", ":/"); err != nil {
		return nil, err
	}
	out, err := r.gitEnv(ctx, env, "write-tree")
	if err != nil {
		return nil, err
	}
	tree, ok := parseOID(string(out))
	if !ok {
		return nil, fmt.Errorf("git write-tree gave %q", out)
	}
	args := []string{"commit-tree"}
	if head != "" {
		args = append(args, "-p", string(head))
	}
	args = append(args, "-m", "checkpoint "+name, string(tree))
	// The identity is ours, so a checkpoint works without the person's
	// git configuration.
	out, err = r.gitEnv(ctx, map[string]string{
		"GIT_AUTHOR_NAME":     "Rookery",
		"GIT_AUTHOR_EMAIL":    "rookery@localhost",
		"GIT_COMMITTER_NAME":  "Rookery",
		"GIT_COMMITTER_EMAIL": "rookery@localhost",
	}, args...)
	if err != nil {
		return nil, err
	}
	commit, ok := parseOID(string(out))
	if !ok {
		return nil, fmt.Errorf("git commit-tree gave %q", out)
	}
	ref := checkpointRef(name)
	if _, err := r.git(ctx, "update-ref", "--end-of-options", ref, string(commit)); err != nil {
		return nil, err
	}
	return p.t.MustStruct("CheckpointRef", map[string]any{"ref": ref, "commit": string(commit)}), nil
}

func (p *provider) restoreCheckpoint(ctx context.Context, r *repo, in map[string]any) (any, error) {
	name := sval.String(in, "name")
	if err := checkpointName(name); err != nil {
		return nil, err
	}
	commit, err := r.resolve(ctx, checkpointRef(name))
	if err != nil {
		return nil, err
	}
	if _, err := r.git(ctx, "restore", "--source="+string(commit), "--worktree", "--", ":/"); err != nil {
		return nil, err
	}
	out, err := r.git(ctx, "ls-tree", "-r", "-z", "--name-only", "--end-of-options", string(commit))
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for _, path := range strings.Split(string(out), "\x00") {
		if path != "" {
			keep[path] = true
		}
	}
	out, err = r.git(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	others := strings.Split(string(out), "\x00")
	out, err = r.git(ctx, "ls-files", "-z", "--cached")
	if err != nil {
		return nil, err
	}
	tracked := strings.Split(string(out), "\x00")
	files := []string{}
	seen := map[string]bool{}
	for _, paths := range [][]string{others, tracked} {
		for _, path := range paths {
			if path == "" || keep[path] || seen[path] {
				continue
			}
			seen[path] = true
			files = append(files, path)
		}
	}
	for _, path := range files {
		full := filepath.Join(r.dir, filepath.FromSlash(path))
		if err := r.p.o.Host.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		// A folder left empty by a removed file goes too, up to the root.
		for dir := filepath.Dir(full); dir != r.dir && strings.HasPrefix(dir, r.dir+string(filepath.Separator)); dir = filepath.Dir(dir) {
			if err := r.p.o.Host.Remove(dir); err != nil {
				break
			}
		}
	}
	return p.status(ctx, r)
}

func (p *provider) checkpoints(ctx context.Context, r *repo, in map[string]any) (any, error) {
	prefix := sval.String(in, "prefix")
	if err := checkpointName(prefix); err != nil {
		return nil, err
	}
	// Git stores commit dates to the second, so equal times fall back to
	// the ref's name to keep the order stable.
	out, err := r.git(ctx, "for-each-ref", "--sort=-committerdate", "--sort=-refname",
		"--format=%(refname:strip=2)%00%(objectname)%00%(committerdate:unix)", checkpointRef(prefix))
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\x00")
		if len(f) != 3 {
			continue
		}
		at, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			continue
		}
		list = append(list, p.t.MustStruct("CheckpointInfo", map[string]any{"name": f[0], "commit": f[1], "at": time.Unix(at, 0).UTC()}))
	}
	return list, nil
}

func (p *provider) deleteCheckpoints(ctx context.Context, r *repo, in map[string]any) (any, error) {
	prefix := sval.String(in, "prefix")
	if err := checkpointName(prefix); err != nil {
		return nil, err
	}
	out, err := r.git(ctx, "for-each-ref", "--format=%(refname)", checkpointRef(prefix))
	if err != nil {
		return nil, err
	}
	var refs []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			refs = append(refs, line)
		}
	}
	for _, ref := range refs {
		if _, err := r.git(ctx, "update-ref", "-d", "--end-of-options", ref); err != nil {
			return nil, err
		}
	}
	return uint64(len(refs)), nil
}

// ---- the working copy

func (p *provider) status(ctx context.Context, r *repo) (any, error) {
	out, err := r.git(ctx, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	m := map[string]any{"groups": []any{staged, unstaged}}
	changes := []any{}
	f := strings.Split(string(out), "\x00")
	for i := 0; i < len(f); i++ {
		rec := f[i]
		switch {
		case strings.HasPrefix(rec, "# branch.oid "):
			if id := strings.TrimPrefix(rec, "# branch.oid "); id != "(initial)" {
				m["head"] = id
			}
		case strings.HasPrefix(rec, "# branch.head "):
			if b := strings.TrimPrefix(rec, "# branch.head "); b != "(detached)" {
				m["branch"] = b
			}
		case strings.HasPrefix(rec, "? "):
			changes = append(changes, p.changeOut(fileChange{path: rec[2:], kind: "untracked"}, unstaged))
		case strings.HasPrefix(rec, "u "):
			parts := strings.SplitN(rec, " ", 11)
			if len(parts) == 11 {
				changes = append(changes, p.changeOut(fileChange{path: parts[10], kind: "conflicted"}, unstaged))
			}
		case strings.HasPrefix(rec, "1 "), strings.HasPrefix(rec, "2 "):
			n := 9
			if rec[0] == '2' {
				n = 10
			}
			parts := strings.SplitN(rec, " ", n)
			if len(parts) != n {
				continue
			}
			c := fileChange{path: parts[n-1]}
			if rec[0] == '2' && i+1 < len(f) {
				i++
				c.from = f[i]
			}
			for g, x := range map[string]byte{staged: parts[1][0], unstaged: parts[1][1]} {
				if k, ok := statusKinds[x]; ok {
					c := c
					c.kind = k
					if k != "renamed" && k != "copied" {
						c.from = ""
					}
					changes = append(changes, p.changeOut(c, g))
				}
			}
		}
	}
	m["changes"] = changes
	return p.t.MustStruct("WorkingState", m), nil
}

func (p *provider) stage(ctx context.Context, r *repo, in map[string]any) (any, error) {
	specs, err := pathspecs(strs(sval.List(in, "paths")))
	if err != nil {
		return nil, err
	}
	if _, err := r.git(ctx, append([]string{"add", "-A", "--"}, specs...)...); err != nil {
		return nil, err
	}
	return p.status(ctx, r)
}

func (p *provider) unstage(ctx context.Context, r *repo, in map[string]any) (any, error) {
	specs, err := pathspecs(strs(sval.List(in, "paths")))
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		specs = []string{"."}
	}
	if r.head(ctx) == "" {
		// Nothing to go back to: unstaging takes the paths out of the index.
		_, err = r.git(ctx, append([]string{"rm", "-r", "-q", "--cached", "--ignore-unmatch", "--"}, specs...)...)
	} else {
		_, err = r.git(ctx, append([]string{"reset", "-q", "HEAD", "--"}, specs...)...)
	}
	if err != nil {
		return nil, err
	}
	return p.status(ctx, r)
}

func (p *provider) discard(ctx context.Context, r *repo, in map[string]any) (any, error) {
	specs, err := pathspecs(strs(sval.List(in, "paths")))
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return nil, session.Errorf(status.InvalidArgument, "name the paths to discard")
	}
	if r.head(ctx) == "" {
		// Nothing to go back to: the paths leave the index, and an
		// untracked one is removed below.
		if _, err := r.git(ctx, append([]string{"rm", "-r", "-q", "--cached", "--ignore-unmatch", "--"}, specs...)...); err != nil {
			return nil, err
		}
	} else {
		// git restore has no --ignore-unmatch: reset the index to HEAD
		// first, which also unstages paths HEAD lacks, then restore the
		// paths that are left from the index.
		if _, err := r.git(ctx, append([]string{"reset", "-q", "HEAD", "--"}, specs...)...); err != nil {
			return nil, err
		}
		out, err := r.git(ctx, append([]string{"ls-files", "-z", "--cached", "--"}, specs...)...)
		if err != nil {
			return nil, err
		}
		var tracked []string
		for _, p := range strings.Split(string(out), "\x00") {
			if p != "" {
				tracked = append(tracked, ":(literal)"+p)
			}
		}
		if len(tracked) > 0 {
			if _, err := r.git(ctx, append([]string{"restore", "-q", "--worktree", "--"}, tracked...)...); err != nil {
				return nil, err
			}
		}
	}
	if _, err := r.git(ctx, append([]string{"clean", "-f", "-q", "--"}, specs...)...); err != nil {
		return nil, err
	}
	return p.status(ctx, r)
}

func (p *provider) apply(ctx context.Context, r *repo, in map[string]any) (any, error) {
	patch := sval.String(in, "patch")
	if patch == "" {
		return nil, session.Errorf(status.InvalidArgument, "apply needs a diff")
	}
	args := []string{"apply", "--whitespace=nowarn"}
	if cached, _ := in["cached"].(bool); cached {
		args = append(args, "--cached")
	}
	if reverse, _ := in["reverse"].(bool); reverse {
		args = append(args, "-R")
	}
	check := append(append([]string{}, args...), "--check")
	if _, err := r.p.o.Host.GitInput(ctx, r.dir, []byte(patch), check...); err != nil {
		var ge *GitError
		if errors.As(err, &ge) {
			return nil, session.Errorf(status.FailedPrecondition, "the diff doesn't apply: %s", ge.Message())
		}
		return nil, err
	}
	if _, err := r.p.o.Host.GitInput(ctx, r.dir, []byte(patch), args...); err != nil {
		return nil, err
	}
	return p.status(ctx, r)
}

// identity is what a commit needs when the account has no name or address
// for git: rookeryd's own, so a commit never fails for want of one.
func (r *repo) identity(ctx context.Context) []string {
	if _, err := r.git(ctx, "var", "GIT_AUTHOR_IDENT"); err == nil {
		return nil
	}
	return []string{"-c", "user.name=Rookery", "-c", "user.email=rookery@localhost"}
}

func (p *provider) commit(ctx context.Context, r *repo, in map[string]any, amend bool) (any, error) {
	msg := sval.String(in, "message")
	if strings.TrimSpace(msg) == "" {
		return nil, session.Errorf(status.InvalidArgument, "a commit needs a message")
	}
	specs, err := pathspecs(strs(sval.List(in, "paths")))
	if err != nil {
		return nil, err
	}
	if amend && r.head(ctx) == "" {
		return nil, session.Errorf(status.FailedPrecondition, "there is no commit to amend")
	}
	args := append(r.identity(ctx), "commit", "-q", "--no-edit", "-m", msg)
	if amend {
		args = append(args, "--amend")
	}
	if len(specs) > 0 {
		// Only these paths, new ones too, whatever else is staged.
		if _, err := r.git(ctx, append([]string{"add", "-A", "--"}, specs...)...); err != nil {
			return nil, err
		}
		args = append(append(args, "--only", "--"), specs...)
	}
	if _, err := r.git(ctx, args...); err != nil {
		if !amend && len(specs) == 0 && r.line(ctx, "diff", "--cached", "--name-only") == "" {
			return nil, session.Errorf(status.FailedPrecondition, "nothing is staged to commit")
		}
		return nil, err
	}
	return p.revision(ctx, r, map[string]any{"revision": "HEAD"})
}

func (p *provider) push(ctx context.Context, r *repo, in map[string]any) (any, error) {
	b := sval.String(in, "branch")
	if b == "" {
		if b = r.current(ctx); b == "" {
			return nil, session.Errorf(status.FailedPrecondition, "the working copy is on no branch")
		}
	}
	if err := p.branchName(b); err != nil {
		return nil, err
	}
	if !r.isBranch(ctx, b) {
		return nil, p.t.NotFound("branch", b)
	}
	remote := r.line(ctx, "config", "--get", "branch."+b+".remote")
	if remote == "" {
		if remotes := strings.Fields(r.line(ctx, "remote")); slices.Contains(remotes, "origin") {
			remote = "origin"
		} else if len(remotes) == 1 {
			remote = remotes[0]
		} else {
			return nil, session.Errorf(status.FailedPrecondition, "%s has no remote to push to", b)
		}
	}
	if _, err := r.git(ctx, "push", "--quiet", "--set-upstream", "--", remote, "refs/heads/"+b); err != nil {
		var ge *GitError
		if errors.As(err, &ge) {
			return nil, session.Errorf(status.Unavailable, "pushing %s to %s: %s", b, remote, ge.Message())
		}
		return nil, err
	}
	return nil, nil
}

func (p *provider) switchBranch(ctx context.Context, r *repo, in map[string]any) (any, error) {
	b := sval.String(in, "branch")
	if err := p.branchName(b); err != nil {
		return nil, err
	}
	if !r.isBranch(ctx, b) && r.line(ctx, "for-each-ref", "--count=1", "--format=x", "refs/remotes/*/"+b) == "" {
		return nil, p.t.NotFound("branch", b)
	}
	if _, err := r.git(ctx, "switch", "-q", "--end-of-options", b); err != nil {
		return nil, err
	}
	return p.status(ctx, r)
}

func (p *provider) createBranch(ctx context.Context, r *repo, in map[string]any) (any, error) {
	name := sval.String(in, "name")
	if err := p.branchName(name); err != nil {
		return nil, err
	}
	if r.isBranch(ctx, name) {
		return nil, session.Errorf(status.AlreadyExists, "the branch %s is there already", name)
	}
	start := r.head(ctx)
	if from := sval.String(in, "from"); from != "" {
		id, err := r.resolve(ctx, from)
		if err != nil {
			return nil, err
		}
		start = id
	}
	if start == "" {
		return nil, session.Errorf(status.FailedPrecondition, "there is no commit to start a branch at")
	}
	if _, err := r.git(ctx, "branch", "--no-track", "--end-of-options", name, string(start)); err != nil {
		return nil, err
	}
	if v, _ := in["switch"].(bool); v {
		if _, err := r.git(ctx, "switch", "-q", "--end-of-options", name); err != nil {
			return nil, err
		}
	}
	list, err := r.branchList(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range list {
		if f, _ := p.t.Fields("Branch", b); f["name"] == name {
			return b, nil
		}
	}
	return nil, p.t.NotFound("branch", name)
}

func (p *provider) deleteBranch(ctx context.Context, r *repo, in map[string]any) (any, error) {
	b := sval.String(in, "branch")
	if err := p.branchName(b); err != nil {
		return nil, err
	}
	if !r.isBranch(ctx, b) {
		return nil, nil
	}
	if b == r.current(ctx) {
		return nil, session.Errorf(status.FailedPrecondition, "the working copy is on %s", b)
	}
	_, err := r.git(ctx, "branch", "-q", "-D", "--end-of-options", b)
	return nil, err
}

func (p *provider) merge(ctx context.Context, r *repo, in map[string]any) (any, error) {
	target := sval.String(in, "target")
	if err := p.branchName(target); err != nil {
		return nil, err
	}
	if !r.isBranch(ctx, target) {
		return nil, p.t.NotFound("branch", target)
	}
	src, err := r.resolve(ctx, sval.String(in, "source"))
	if err != nil {
		return nil, err
	}
	head, err := r.resolve(ctx, "refs/heads/"+target)
	if err != nil {
		return nil, err
	}
	msg := sval.String(in, "message")
	if msg == "" {
		msg = fmt.Sprintf("Merge %s into %s", sval.String(in, "source"), target)
	}
	if target == r.current(ctx) {
		// The working copy is on the target: merge there, so it follows.
		if _, err := r.git(ctx, append(r.identity(ctx), "merge", "-q", "--no-edit", "-m", msg, "--end-of-options", string(src))...); err != nil {
			if r.line(ctx, "rev-parse", "--verify", "--quiet", "MERGE_HEAD") != "" {
				_, _ = r.git(ctx, "merge", "--abort")
				return nil, session.Errorf(status.Aborted, "merging %s into %s conflicts", sval.String(in, "source"), target)
			}
			return nil, err
		}
		return p.revision(ctx, r, map[string]any{"revision": "HEAD"})
	}
	// Another branch: merge without touching the working copy.
	var next oid
	switch {
	case r.ancestor(ctx, src, head):
		next = head
	case r.ancestor(ctx, head, src):
		next = src
	default:
		out, err := r.git(ctx, "merge-tree", "--write-tree", "--no-messages", "--end-of-options", string(head), string(src))
		if err != nil {
			var ge *GitError
			if errors.As(err, &ge) && ge.Code == 1 {
				return nil, session.Errorf(status.Aborted, "merging %s into %s conflicts", sval.String(in, "source"), target)
			}
			return nil, err
		}
		line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		tree, ok := parseOID(line)
		if !ok {
			return nil, fmt.Errorf("git merge-tree gave no tree: %q", line)
		}
		c, err := r.git(ctx, append(r.identity(ctx), "commit-tree", "-p", string(head), "-p", string(src), "-m", msg, "--end-of-options", string(tree))...)
		if err != nil {
			return nil, err
		}
		if next, ok = parseOID(string(c)); !ok {
			return nil, fmt.Errorf("git commit-tree gave no commit: %q", c)
		}
	}
	if next != head {
		if _, err := r.git(ctx, "update-ref", "-m", "merge", "--end-of-options", "refs/heads/"+target, string(next), string(head)); err != nil {
			return nil, session.Errorf(status.Aborted, "%s moved while merging: try again", target)
		}
	}
	return p.revision(ctx, r, map[string]any{"revision": string(next)})
}

func (r *repo) ancestor(ctx context.Context, a, b oid) bool {
	_, err := r.git(ctx, "merge-base", "--is-ancestor", "--end-of-options", string(a), string(b))
	return err == nil
}

func (p *provider) setSparse(ctx context.Context, r *repo, in map[string]any) (any, error) {
	ps := strs(sval.List(in, "paths"))
	for _, x := range ps {
		if _, err := relPath(x, false); err != nil {
			return nil, err
		}
	}
	var err error
	if len(ps) == 0 {
		_, err = r.git(ctx, "sparse-checkout", "disable")
	} else {
		_, err = r.git(ctx, append([]string{"sparse-checkout", "set", "--"}, ps...)...)
	}
	if err != nil {
		return nil, err
	}
	return p.info(ctx, r, nil)
}

// ---- linked working copies

func (p *provider) locatePath(locator string) (string, error) {
	if locator == "" || !strings.HasPrefix(locator, "/") || strings.ContainsRune(locator, 0) {
		return "", session.Errorf(status.InvalidArgument, "%q is not an absolute path", locator)
	}
	dir, err := p.o.Host.Locate(locator)
	if err != nil {
		return "", p.wire(err)
	}
	return filepath.Clean(dir), nil
}

type worktreeInfo struct {
	path, branch, head string
	main               bool
}

func (r *repo) worktreeList(ctx context.Context) ([]worktreeInfo, error) {
	out, err := r.git(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var list []worktreeInfo
	var cur *worktreeInfo
	flush := func() {
		if cur != nil {
			cur.main = len(list) == 0
			list = append(list, *cur)
			cur = nil
		}
	}
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			flush()
			continue
		}
		k, v, hasVal := strings.Cut(rec, " ")
		switch k {
		case "worktree":
			flush()
			cur = &worktreeInfo{path: filepath.Clean(v)}
		case "HEAD":
			if cur != nil && hasVal {
				if id, ok := parseOID(v); ok && strings.Trim(string(id), "0") != "" {
					cur.head = string(id)
				}
			}
		case "branch":
			if cur != nil && hasVal {
				cur.branch = strings.TrimPrefix(v, "refs/heads/")
			}
		}
	}
	flush()
	return list, nil
}

func (p *provider) worktreeOut(w worktreeInfo) any {
	m := map[string]any{"path": w.path, "main": w.main}
	if w.branch != "" {
		m["branch"] = w.branch
	}
	if w.head != "" {
		m["head"] = w.head
	}
	return p.t.MustStruct("Worktree", m)
}

func (p *provider) worktrees(ctx context.Context, r *repo, _ map[string]any) (any, error) {
	list, err := r.worktreeList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(list))
	for _, w := range list {
		out = append(out, p.worktreeOut(w))
	}
	return out, nil
}

func (p *provider) addWorktree(ctx context.Context, r *repo, in map[string]any) (any, error) {
	wtPath, err := p.locatePath(sval.String(in, "path"))
	if err != nil {
		return nil, err
	}
	branch := sval.String(in, "branch")
	if err := p.branchName(branch); err != nil {
		return nil, err
	}
	create, _ := in["create"].(bool)
	from := sval.String(in, "from")
	if !create && from != "" {
		return nil, session.Errorf(status.InvalidArgument, "from is only for a new branch")
	}
	list, err := r.worktreeList(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range list {
		if w.path == wtPath {
			return nil, session.Errorf(status.AlreadyExists, "there is a working copy at %s already", wtPath)
		}
	}
	if create {
		if r.isBranch(ctx, branch) {
			return nil, session.Errorf(status.AlreadyExists, "the branch %s is there already", branch)
		}
		start := r.head(ctx)
		if from != "" {
			id, err := r.resolve(ctx, from)
			if err != nil {
				return nil, err
			}
			start = id
		}
		if start == "" {
			return nil, session.Errorf(status.FailedPrecondition, "there is no commit to start a branch at")
		}
		if _, err := r.git(ctx, "worktree", "add", "-q", "--no-track", "-b", branch, "--", wtPath, string(start)); err != nil {
			var ge *GitError
			if errors.As(err, &ge) && strings.Contains(ge.Message(), "already exists") {
				return nil, session.Errorf(status.AlreadyExists, "%s", ge.Message())
			}
			return nil, err
		}
	} else {
		if !r.isBranch(ctx, branch) && r.line(ctx, "for-each-ref", "--count=1", "--format=x", "refs/remotes/*/"+branch) == "" {
			return nil, p.t.NotFound("branch", branch)
		}
		if _, err := r.git(ctx, "worktree", "add", "-q", "--", wtPath, branch); err != nil {
			var ge *GitError
			if errors.As(err, &ge) && strings.Contains(ge.Message(), "already exists") {
				return nil, session.Errorf(status.AlreadyExists, "%s", ge.Message())
			}
			return nil, err
		}
	}
	list, err = r.worktreeList(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range list {
		if w.path == wtPath {
			return p.worktreeOut(w), nil
		}
	}
	return nil, p.t.NotFound("worktree", wtPath)
}

func (p *provider) removeWorktree(ctx context.Context, r *repo, in map[string]any) (any, error) {
	wtPath, err := p.locatePath(sval.String(in, "path"))
	if err != nil {
		return nil, err
	}
	list, err := r.worktreeList(ctx)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(list, func(w worktreeInfo) bool { return w.path == wtPath })
	if idx < 0 {
		return nil, p.t.NotFound("worktree", wtPath)
	}
	if list[idx].main {
		return nil, session.Errorf(status.FailedPrecondition, "cannot remove the main working copy")
	}
	args := []string{"worktree", "remove"}
	if force, _ := in["force"].(bool); force {
		args = append(args, "--force")
	}
	args = append(args, "--", wtPath)
	_, err = r.git(ctx, args...)
	return nil, err
}
