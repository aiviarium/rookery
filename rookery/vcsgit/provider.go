package vcsgit

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// Abilities are what git does: no locks, stacks or server-side commits.
var Abilities = []string{"workingCopy", "staging", "localCommits", "rewrite", "branches", "merge", "tags", "sparse"}

const (
	logDefault  = 50
	logMax      = 200
	readDefault = 1 << 20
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
		"Repository.info":          p.h("Repo", p.info),
		"Repository.branches":      p.h("Repo", p.branches),
		"Repository.tags":          p.h("Repo", p.tags),
		"Repository.log":           p.h("LogQuery", p.log),
		"Repository.revision":      p.h("RevisionRef", p.revision),
		"Repository.diff":          p.h("DiffQuery", p.diff),
		"Repository.tree":          p.h("TreeQuery", p.tree),
		"Repository.read":          p.h("ReadFile", p.read),
		"WorkingCopy.status":       p.h("Repo", func(ctx context.Context, r *repo, _ map[string]any) (any, error) { return p.status(ctx, r) }),
		"WorkingCopy.stage":        p.h("Paths", p.stage),
		"WorkingCopy.unstage":      p.h("Paths", p.unstage),
		"WorkingCopy.commit":       p.h("Commit", func(ctx context.Context, r *repo, in map[string]any) (any, error) { return p.commit(ctx, r, in, false) }),
		"WorkingCopy.push":         p.h("Push", p.push),
		"WorkingCopy.switchBranch": p.h("BranchRef", p.switchBranch),
		"WorkingCopy.createBranch": p.h("NewBranch", p.createBranch),
		"WorkingCopy.deleteBranch": p.h("BranchRef", p.deleteBranch),
		"WorkingCopy.merge":        p.h("Merge", p.merge),
		"WorkingCopy.amend":        p.h("Commit", func(ctx context.Context, r *repo, in map[string]any) (any, error) { return p.commit(ctx, r, in, true) }),
		"WorkingCopy.stack":        unable("Repo", "stacks"),
		"WorkingCopy.locks":        unable("Repo", "locks"),
		"WorkingCopy.lock":         unable("Paths", "locks"),
		"WorkingCopy.unlock":       unable("Paths", "locks"),
		"WorkingCopy.setSparse":    p.h("Sparse", p.setSparse),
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
	case errors.Is(err, fs.ErrNotExist):
		return session.Errorf(status.NotFound, "%v", err)
	case errors.Is(err, fs.ErrPermission):
		return session.Errorf(status.PermissionDenied, "%v", err)
	case errors.Is(err, context.DeadlineExceeded):
		return session.Errorf(status.DeadlineExceeded, "%v", err)
	}
	return p.o.Wire(err)
}

func (r *repo) git(ctx context.Context, args ...string) ([]byte, error) {
	return r.p.o.Host.Git(ctx, r.dir, args...)
}

func (r *repo) line(ctx context.Context, args ...string) string {
	out, err := r.git(ctx, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ---- references

// resolve turns a revision or branch into its commit's id.
func (r *repo) resolve(ctx context.Context, ref string) (string, error) {
	if ref == "" || strings.ContainsAny(ref, "\x00\n") {
		return "", session.Errorf(status.InvalidArgument, "no revision %q", ref)
	}
	id := r.line(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if id == "" {
		return "", r.p.t.NotFound("revision", ref)
	}
	return id, nil
}

// head is the current commit, or "" on a branch with no commits yet.
func (r *repo) head(ctx context.Context) string {
	return r.line(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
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
func (r *repo) emptyTree(ctx context.Context) string {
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
func (r *repo) drafts(ctx context.Context, ids []string) map[string]bool {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out
	}
	if r.line(ctx, "for-each-ref", "--count=1", "--format=x", "refs/remotes") == "" {
		for _, id := range ids {
			out[id] = true
		}
		return out
	}
	list, err := r.git(ctx, append(append([]string{"rev-list"}, ids...), "--not", "--remotes")...)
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
	var start string
	skip := 0
	if after, _ := in["after"].([]byte); len(after) > 0 {
		// The cursor holds where the log started and how far it got, so
		// a branch that moves doesn't shift the pages.
		raw, err := base64.RawURLEncoding.DecodeString(string(after))
		id, n, ok := strings.Cut(string(raw), " ")
		k, kerr := strconv.Atoi(n)
		if err != nil || !ok || kerr != nil || k < 0 {
			return nil, session.Errorf(status.InvalidArgument, "the cursor is not one this provider gave")
		}
		start, skip = id, k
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
	args := []string{"log", logFormat, "--skip=" + strconv.Itoa(skip), "-n", strconv.Itoa(limit + 1), start, "--"}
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
		page["next"] = []byte(base64.RawURLEncoding.EncodeToString([]byte(start + " " + strconv.Itoa(skip+limit))))
	}
	ids := make([]string, len(list))
	for i, c := range list {
		ids[i] = c.id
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
	out, err := r.git(ctx, "log", "-1", logFormat, id, "--")
	if err != nil {
		return nil, err
	}
	list := parseLog(out)
	if len(list) != 1 {
		return nil, p.t.NotFound("revision", id)
	}
	c := list[0]
	from := r.emptyTree(ctx)
	if len(c.parents) > 0 {
		from = c.parents[0]
	}
	files, err := r.files(ctx, []string{from, id}, nil)
	if err != nil {
		return nil, err
	}
	changes := make([]any, len(files))
	for i, f := range files {
		changes[i] = p.changeOut(f, "")
	}
	return p.revisionOut(c, r.drafts(ctx, []string{id})[id], changes), nil
}

// fileChange is a file a diff names.
type fileChange struct {
	path, from, kind string
	binary           bool
}

var statusKinds = map[byte]string{'A': "added", 'M': "modified", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "typeChanged",
	'U': "conflicted", '?': "untracked"}

// files are the files a diff with args names, in git's order, with
// whether each is binary.
func (r *repo) files(ctx context.Context, revs, specs []string) ([]fileChange, error) {
	base := append([]string{"diff", "--no-ext-diff", "--no-textconv", "-M", "-z"}, revs...)
	names, err := r.git(ctx, append(append(slices.Clone(base), "--name-status", "--"), specs...)...)
	if err != nil {
		return nil, err
	}
	nums, err := r.git(ctx, append(append(slices.Clone(base), "--numstat", "--"), specs...)...)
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
	var revs []string
	from, to, group := sval.String(in, "from"), sval.String(in, "to"), sval.String(in, "group")
	base := func() (string, error) {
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
		f := ""
		if from != "" {
			if f, err = r.resolve(ctx, from); err != nil {
				return nil, err
			}
		} else if f = r.line(ctx, "rev-parse", "--verify", "--quiet", t+"^1"); f == "" {
			f = r.emptyTree(ctx)
		}
		revs = []string{f, t}
	case group == staged:
		b, err := base()
		if err != nil {
			return nil, err
		}
		revs = []string{"--cached", b}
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
		revs = []string{b}
	}
	files, err := r.files(ctx, revs, specs)
	if err != nil {
		return nil, err
	}
	budget := int(sval.Uint(in, "maxBytes"))
	if budget <= 0 || budget > diffMax {
		budget = diffMax
	}
	patches, err := r.patches(ctx, revs, specs, len(files))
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
func (r *repo) patches(ctx context.Context, revs, specs []string, n int) ([]string, error) {
	if n == 0 {
		return []string{}, nil
	}
	out, err := r.git(ctx, append(append(append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "-M", "-U3"}, revs...), "--"), specs...)...)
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
		args := []string{"ls-tree", "-z", "-l", id}
		if dir != "" {
			if r.line(ctx, "cat-file", "-t", id+":"+dir) != "tree" {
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
		obj := id + ":" + file
		if r.line(ctx, "cat-file", "-t", obj) != "blob" {
			return nil, p.t.NotFound("file", file)
		}
		blob, err := r.git(ctx, "cat-file", "blob", obj)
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
	if _, err := r.git(ctx, "switch", "-q", b); err != nil {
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
	if _, err := r.git(ctx, "branch", "--no-track", name, start); err != nil {
		return nil, err
	}
	if v, _ := in["switch"].(bool); v {
		if _, err := r.git(ctx, "switch", "-q", name); err != nil {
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
	_, err := r.git(ctx, "branch", "-q", "-D", b)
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
		if _, err := r.git(ctx, append(r.identity(ctx), "merge", "-q", "--no-edit", "-m", msg, src)...); err != nil {
			if r.line(ctx, "rev-parse", "--verify", "--quiet", "MERGE_HEAD") != "" {
				_, _ = r.git(ctx, "merge", "--abort")
				return nil, session.Errorf(status.Aborted, "merging %s into %s conflicts", sval.String(in, "source"), target)
			}
			return nil, err
		}
		return p.revision(ctx, r, map[string]any{"revision": "HEAD"})
	}
	// Another branch: merge without touching the working copy.
	next := ""
	switch {
	case r.ancestor(ctx, src, head):
		next = head
	case r.ancestor(ctx, head, src):
		next = src
	default:
		out, err := r.git(ctx, "merge-tree", "--write-tree", "--no-messages", head, src)
		if err != nil {
			var ge *GitError
			if errors.As(err, &ge) && ge.Code == 1 {
				return nil, session.Errorf(status.Aborted, "merging %s into %s conflicts", sval.String(in, "source"), target)
			}
			return nil, err
		}
		tree, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		c, err := r.git(ctx, append(r.identity(ctx), "commit-tree", tree, "-p", head, "-p", src, "-m", msg)...)
		if err != nil {
			return nil, err
		}
		next = strings.TrimSpace(string(c))
	}
	if next != head {
		if _, err := r.git(ctx, "update-ref", "-m", "merge "+sval.String(in, "source"), "refs/heads/"+target, next, head); err != nil {
			return nil, session.Errorf(status.Aborted, "%s moved while merging: try again", target)
		}
	}
	return p.revision(ctx, r, map[string]any{"revision": next})
}

func (r *repo) ancestor(ctx context.Context, a, b string) bool {
	_, err := r.git(ctx, "merge-base", "--is-ancestor", a, b)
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
