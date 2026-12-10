// Package vcstest holds what every rookery.vcs@1 provider is tested with:
// Contract, which runs the same checks against any provider's facet, and
// Fake, an in-memory provider that is not git.
//
// Fake is modelled on a centralized system such as Lore: a commit goes
// straight to the server, there is no staging area, revisions are
// numbered changelists rather than hashes, files can be locked for one
// person, and a workspace can hold only some paths. It shows that the
// interface fits more than git.
package vcstest

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// Fake is an in-memory provider of repositories, each with one workspace.
type Fake struct {
	mu    sync.Mutex
	repos map[string]*fakeRepo
	next  int
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

type fakeRev struct {
	id      string
	parents []string
	author  string
	at      time.Time
	message string
	files   map[string][]byte
}

type fakeLock struct {
	holder string
	since  time.Time
}

type fakeRepo struct {
	label    string
	branches map[string]string // name: head revision, "" before the first commit
	revs     map[string]*fakeRev
	current  string
	work     map[string][]byte
	ignored  map[string]bool
	locks    map[string]fakeLock
	sparse   []string
	// checkpoints holds the revision of each named snapshot, newest last.
	checkpoints map[string]string
	cpOrder     []string
}

// DefaultBranch is the branch a fake repository starts on.
const DefaultBranch = "main"

// NewFake makes a provider with no repositories.
func NewFake() *Fake { return &Fake{repos: map[string]*fakeRepo{}, next: 1000} }

// Create makes an empty repository at a locator.
func (f *Fake) Create(locator, label string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repos[locator] = &fakeRepo{label: label, branches: map[string]string{DefaultBranch: ""}, revs: map[string]*fakeRev{},
		current: DefaultBranch, work: map[string][]byte{}, ignored: map[string]bool{}, locks: map[string]fakeLock{},
		checkpoints: map[string]string{}}
}

// Ignore marks a file in a workspace as ignored, so a checkpoint leaves it
// out. Git providers read the working copy's ignore rules themselves.
func (f *Fake) Ignore(locator, path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r := f.repos[locator]; r != nil {
		r.ignored[path] = true
	}
}

// Write puts a file in a repository's workspace; nil data deletes it.
func (f *Fake) Write(locator, path string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.repos[locator]
	if data == nil {
		delete(r.work, path)
		return
	}
	r.work[path] = bytes.Clone(data)
}

func (f *Fake) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

var fakeAbilities = []string{"workingCopy", "serverCommits", "locks", "sparse", "branches", "merge"}

func failf(code status.Code, format string, args ...any) error {
	return session.Errorf(code, format, args...)
}

// Facet is the provider's rookery.vcs@1 facet, published under name.
func (f *Fake) Facet(name string) (*node.Facet, error) {
	t := sval.New(conform.Facet(interfaces.Vcs, name))
	h := func(typ string, body func(call *session.ServerCall, in map[string]any, r *fakeRepo) (any, error)) session.Handler {
		return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			v, err := call.Input()
			if err != nil {
				return nil, err
			}
			in, err := t.Fields(typ, v)
			if err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			r, ok := f.repos[sval.String(in, "repo")]
			if !ok {
				return nil, t.NotFound("repository", sval.String(in, "repo"))
			}
			return body(call, in, r)
		})
	}
	unable := func(typ, ability string) session.Handler {
		return h(typ, func(*session.ServerCall, map[string]any, *fakeRepo) (any, error) {
			return nil, failf(status.FailedPrecondition, "this provider has no %s", ability)
		})
	}
	return conform.Bind(interfaces.Vcs, name, map[string]session.Handler{
		"Repository.info": h("Repo", func(_ *session.ServerCall, _ map[string]any, r *fakeRepo) (any, error) { return f.info(t, r), nil }),
		"Repository.branches": h("Repo", func(_ *session.ServerCall, _ map[string]any, r *fakeRepo) (any, error) {
			names := slices.Sorted(func(yield func(string) bool) {
				for n, head := range r.branches {
					if head != "" && !yield(n) {
						return
					}
				}
			})
			out := make([]any, 0, len(names))
			for _, n := range names {
				out = append(out, t.MustStruct("Branch", map[string]any{"name": n, "label": n, "head": r.branches[n], "current": n == r.current}))
			}
			return out, nil
		}),
		"Repository.tags": unable("Repo", "tags"),
		"Repository.log": h("LogQuery", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			from := sval.String(in, "from")
			if from == "" {
				from = r.current
			}
			head, err := r.resolve(t, from)
			if err != nil {
				return nil, err
			}
			path := sval.String(in, "path")
			limit := int(sval.Uint(in, "limit"))
			if limit <= 0 || limit > 100 {
				limit = 100
			}
			after, _ := in["after"].([]byte)
			var out []revOut
			skipping := len(after) > 0
			next := ""
			for id := head; id != ""; {
				rev := r.revs[id]
				if skipping {
					skipping = id != string(after)
				} else if path == "" || r.touches(rev, path) {
					if len(out) == limit {
						next = out[len(out)-1].id
						break
					}
					out = append(out, revOut{id, rev})
				}
				id = ""
				if len(rev.parents) > 0 {
					id = rev.parents[0]
				}
			}
			list := make([]any, len(out))
			for n, x := range out {
				list[n] = f.revision(t, r, x.rev, false)
			}
			page := map[string]any{"revisions": list}
			if next != "" {
				page["next"] = []byte(next)
			}
			return t.MustStruct("LogPage", page), nil
		}),
		"Repository.revision": h("RevisionRef", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			id, err := r.resolve(t, sval.String(in, "revision"))
			if err != nil {
				return nil, err
			}
			if id == "" {
				return nil, t.NotFound("revision", sval.String(in, "revision"))
			}
			return f.revision(t, r, r.revs[id], true), nil
		}),
		"Repository.diff": h("DiffQuery", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			var old, cur map[string][]byte
			to := sval.String(in, "to")
			if to == "" {
				cur = r.work
				old = r.headFiles(r.current)
			} else {
				id, err := r.resolve(t, to)
				if err != nil {
					return nil, err
				}
				cur = r.revs[id].files
				old = map[string][]byte{}
				if ps := r.revs[id].parents; len(ps) > 0 {
					old = r.revs[ps[0]].files
				}
			}
			if from := sval.String(in, "from"); from != "" {
				id, err := r.resolve(t, from)
				if err != nil {
					return nil, err
				}
				old = r.revs[id].files
			}
			paths := strings_(sval.List(in, "paths"))
			var out []any
			for _, c := range changes(old, cur) {
				if len(paths) > 0 && !slices.ContainsFunc(paths, func(p string) bool { return under(c.path, p) }) {
					continue
				}
				m := map[string]any{"path": c.path, "kind": t.Enum("ChangeKind." + c.kind), "binary": c.binary, "truncated": false}
				if !c.binary {
					m["patch"] = patch(c.path, old[c.path], cur[c.path], c.kind)
				}
				out = append(out, t.MustStruct("FileDiff", m))
			}
			return orEmpty(out), nil
		}),
		"Repository.tree": h("TreeQuery", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			files, err := r.filesAt(t, sval.String(in, "revision"))
			if err != nil {
				return nil, err
			}
			dir := strings.Trim(sval.String(in, "path"), "/")
			type ent struct {
				name, kind string
				size       int
			}
			seen := map[string]ent{}
			for p, data := range files {
				rest, ok := p, dir == ""
				if dir != "" {
					rest, ok = strings.CutPrefix(p, dir+"/")
				}
				if !ok {
					continue
				}
				if first, _, deeper := strings.Cut(rest, "/"); deeper {
					seen[first] = ent{first, "folder", 0}
				} else {
					seen[rest] = ent{rest, "file", len(data)}
				}
			}
			if len(seen) == 0 && dir != "" {
				return nil, t.NotFound("folder", dir)
			}
			list := slices.Collect(func(yield func(ent) bool) {
				for _, e := range seen {
					if !yield(e) {
						return
					}
				}
			})
			slices.SortFunc(list, func(a, b ent) int {
				if a.kind != b.kind {
					return strings.Compare(b.kind, a.kind) // folders first
				}
				return strings.Compare(a.name, b.name)
			})
			out := make([]any, len(list))
			for n, e := range list {
				p := e.name
				if dir != "" {
					p = dir + "/" + e.name
				}
				m := map[string]any{"path": p, "name": e.name, "kind": t.Enum("EntryKind." + e.kind)}
				if e.kind == "file" {
					m["size"] = uint64(e.size)
					if l, ok := r.locks[p]; ok {
						m["locked"] = l.holder
					}
				}
				out[n] = t.MustStruct("TreeEntry", m)
			}
			return out, nil
		}),
		"Repository.files": h("FilesQuery", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			files, err := r.filesAt(t, sval.String(in, "revision"))
			if err != nil {
				return nil, err
			}
			max := int(sval.Uint(in, "max"))
			if max <= 0 {
				max = 20000
			}
			if max > 100000 {
				max = 100000
			}
			paths := make([]string, 0, len(files))
			for p := range files {
				paths = append(paths, p)
			}
			slices.Sort(paths)
			truncated := len(paths) > max
			if truncated {
				paths = paths[:max]
			}
			return t.MustStruct("FileList", map[string]any{"paths": anys(paths), "truncated": truncated}), nil
		}),
		"Repository.search": h("SearchQuery", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			text := sval.String(in, "text")
			if text == "" {
				return nil, failf(status.InvalidArgument, "search needs a text")
			}
			max := int(sval.Uint(in, "max"))
			if max <= 0 {
				max = 500
			}
			if max > 5000 {
				max = 5000
			}
			caseSensitive, _ := in["caseSensitive"].(bool)
			paths := strings_(sval.List(in, "paths"))
			var re *regexp.Regexp
			if asRegexp, _ := in["regexp"].(bool); asRegexp {
				pattern := text
				if !caseSensitive {
					pattern = "(?i)" + pattern
				}
				var err error
				if re, err = regexp.Compile(pattern); err != nil {
					return nil, failf(status.InvalidArgument, "%s", err)
				}
			}
			needle := text
			if !caseSensitive {
				needle = strings.ToLower(text)
			}
			files := make([]string, 0, len(r.work))
			for p := range r.work {
				if len(paths) > 0 && !slices.ContainsFunc(paths, func(x string) bool { return under(p, x) }) {
					continue
				}
				files = append(files, p)
			}
			slices.Sort(files)
			matches := []any{}
			truncated := false
			for _, p := range files {
				data := r.work[p]
				if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
					continue
				}
				perFile := 0
				for n, line := range strings.Split(string(data), "\n") {
					if perFile == 50 {
						break
					}
					at := -1
					if re != nil {
						if loc := re.FindStringIndex(line); loc != nil {
							at = loc[0]
						}
					} else if caseSensitive {
						at = strings.Index(line, needle)
					} else {
						at = strings.Index(strings.ToLower(line), needle)
					}
					if at < 0 {
						continue
					}
					if len(matches) == max {
						truncated = true
						break
					}
					txt := line
					if len(txt) > 1000 {
						cut := 1000
						for cut > 0 && !utf8.RuneStart(txt[cut]) {
							cut--
						}
						txt = txt[:cut]
					}
					matches = append(matches, t.MustStruct("SearchMatch", map[string]any{"path": p, "line": uint32(n + 1),
						"column": uint32(at + 1), "text": txt}))
					perFile++
				}
				if truncated {
					break
				}
			}
			return t.MustStruct("SearchResult", map[string]any{"matches": matches, "truncated": truncated}), nil
		}),
		"Repository.mergeBase": h("MergeBaseQuery", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			a, b := sval.String(in, "a"), sval.String(in, "b")
			if a == "" || b == "" {
				return nil, failf(status.InvalidArgument, "merge base needs two revisions")
			}
			ra, err := r.resolve(t, a)
			if err != nil {
				return nil, err
			}
			rb, err := r.resolve(t, b)
			if err != nil {
				return nil, err
			}
			base := r.base(ra, rb)
			if base == "" {
				return nil, failf(status.NotFound, "%s and %s share no ancestor", a, b)
			}
			return base, nil
		}),
		"Repository.checkpoint": h("Checkpoint", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			name := sval.String(in, "name")
			if err := validCheckpointName(name); err != nil {
				return nil, err
			}
			files := map[string][]byte{}
			for p, data := range r.work {
				if !r.ignored[p] {
					files[p] = bytes.Clone(data)
				}
			}
			rev := f.checkpoint(r, name, files)
			r.checkpoints[name] = rev.id
			r.cpOrder = slices.DeleteFunc(r.cpOrder, func(x string) bool { return x == name })
			r.cpOrder = append(r.cpOrder, name)
			return t.MustStruct("CheckpointRef", map[string]any{"ref": "refs/checkpoints/" + name, "commit": rev.id}), nil
		}),
		"Repository.restoreCheckpoint": h("Checkpoint", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			name := sval.String(in, "name")
			if err := validCheckpointName(name); err != nil {
				return nil, err
			}
			id, ok := r.checkpoints[name]
			if !ok {
				return nil, t.NotFound("checkpoint", name)
			}
			restored := clone(r.files(id))
			// Git cleans untracked files on restore but skips ignored ones, so
			// an ignored file survives unless the checkpoint carries that path.
			for path, data := range r.work {
				if r.ignored[path] {
					if _, inCheckpoint := restored[path]; !inCheckpoint {
						restored[path] = data
					}
				}
			}
			r.work = restored
			return f.status(t, r), nil
		}),
		"Repository.checkpoints": h("CheckpointPrefix", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			prefix := sval.String(in, "prefix")
			if err := validCheckpointName(prefix); err != nil {
				return nil, err
			}
			list := []any{}
			for i := len(r.cpOrder) - 1; i >= 0; i-- {
				name := r.cpOrder[i]
				if !checkpointUnder(name, prefix) {
					continue
				}
				rev := r.revs[r.checkpoints[name]]
				list = append(list, t.MustStruct("CheckpointInfo", map[string]any{"name": name, "commit": rev.id, "at": rev.at}))
			}
			return list, nil
		}),
		"Repository.deleteCheckpoints": h("CheckpointPrefix", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			prefix := sval.String(in, "prefix")
			if err := validCheckpointName(prefix); err != nil {
				return nil, err
			}
			var count uint64
			for name, id := range r.checkpoints {
				if checkpointUnder(name, prefix) {
					delete(r.checkpoints, name)
					delete(r.revs, id)
					count++
				}
			}
			r.cpOrder = slices.DeleteFunc(r.cpOrder, func(name string) bool { _, ok := r.checkpoints[name]; return !ok })
			return count, nil
		}),
		"Repository.read": h("ReadFile", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			files, err := r.filesAt(t, sval.String(in, "revision"))
			if err != nil {
				return nil, err
			}
			path := sval.String(in, "path")
			data, ok := files[path]
			if !ok {
				return nil, t.NotFound("file", path)
			}
			off := min(int(sval.Uint(in, "offset")), len(data))
			limit := int(sval.Uint(in, "limit"))
			if limit <= 0 || limit > 1<<20 {
				limit = 1 << 20
			}
			end := min(off+limit, len(data))
			return t.MustStruct("FileContent", map[string]any{"path": path, "size": uint64(len(data)), "data": data[off:end],
				"binary": isBinary(data), "truncated": end < len(data)}), nil
		}),
		"WorkingCopy.status": h("Repo", func(_ *session.ServerCall, _ map[string]any, r *fakeRepo) (any, error) {
			return f.status(t, r), nil
		}),
		"WorkingCopy.stage":   unable("Paths", "staging area"),
		"WorkingCopy.unstage": unable("Paths", "staging area"),
		"WorkingCopy.discard": h("Paths", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			paths := strings_(sval.List(in, "paths"))
			if len(paths) == 0 {
				return nil, failf(status.InvalidArgument, "name the paths to discard")
			}
			head := r.headFiles(r.current)
			for _, p := range paths {
				if data, ok := head[p]; ok {
					r.work[p] = bytes.Clone(data)
				} else {
					delete(r.work, p)
				}
			}
			return f.status(t, r), nil
		}),
		"WorkingCopy.apply": h("ApplyPatch", func(_ *session.ServerCall, _ map[string]any, _ *fakeRepo) (any, error) {
			return nil, failf(status.Unimplemented, "the fake doesn't apply diffs")
		}),
		"WorkingCopy.commit": h("Commit", func(call *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			msg := strings.TrimSpace(sval.String(in, "message"))
			if msg == "" {
				return nil, failf(status.InvalidArgument, "a commit says something")
			}
			who := principal(call, in)
			old := r.headFiles(r.current)
			paths := strings_(sval.List(in, "paths"))
			var picked []change
			for _, c := range changes(old, r.work) {
				if len(paths) == 0 || slices.ContainsFunc(paths, func(p string) bool { return under(c.path, p) }) {
					picked = append(picked, c)
				}
			}
			if len(picked) == 0 {
				return nil, failf(status.FailedPrecondition, "nothing to commit")
			}
			for _, c := range picked {
				if l, ok := r.locks[c.path]; ok && l.holder != who {
					return nil, failf(status.FailedPrecondition, "%s is locked by %s", c.path, l.holder)
				}
			}
			files := clone(old)
			for _, c := range picked {
				if c.kind == "deleted" {
					delete(files, c.path)
				} else {
					files[c.path] = bytes.Clone(r.work[c.path])
				}
			}
			rev := f.commit(r, r.current, who, msg, files, r.branches[r.current])
			return f.revision(t, r, rev, true), nil
		}),
		"WorkingCopy.push": unable("Push", "local commits: a commit goes straight to the server"),
		"WorkingCopy.switchBranch": h("BranchRef", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			b := sval.String(in, "branch")
			if _, ok := r.branches[b]; !ok {
				return nil, t.NotFound("branch", b)
			}
			if len(changes(r.headFiles(r.current), r.work)) > 0 {
				return nil, failf(status.FailedPrecondition, "the workspace has changes")
			}
			r.current, r.work = b, clone(r.headFiles(b))
			return f.status(t, r), nil
		}),
		"WorkingCopy.createBranch": h("NewBranch", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			b := strings.TrimSpace(sval.String(in, "name"))
			if b == "" || strings.ContainsAny(b, " \t\n") {
				return nil, failf(status.InvalidArgument, "a branch's name is one word")
			}
			if _, ok := r.branches[b]; ok {
				return nil, failf(status.AlreadyExists, "there is a branch %s", b)
			}
			from := sval.String(in, "from")
			if from == "" {
				from = r.current
			}
			head, err := r.resolve(t, from)
			if err != nil {
				return nil, err
			}
			r.branches[b] = head
			if sw, _ := in["switch"].(bool); sw {
				r.current = b
			}
			return t.MustStruct("Branch", map[string]any{"name": b, "label": b, "head": head, "current": r.current == b}), nil
		}),
		"WorkingCopy.deleteBranch": h("BranchRef", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			b := sval.String(in, "branch")
			if b == r.current {
				return nil, failf(status.FailedPrecondition, "the workspace is on %s", b)
			}
			delete(r.branches, b)
			return nil, nil
		}),
		"WorkingCopy.merge": h("Merge", func(call *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			target := sval.String(in, "target")
			th, ok := r.branches[target]
			if !ok {
				return nil, t.NotFound("branch", target)
			}
			sh, err := r.resolve(t, sval.String(in, "source"))
			if err != nil {
				return nil, err
			}
			base := r.base(th, sh)
			files := clone(r.files(th))
			for _, c := range changes(r.files(base), r.files(sh)) {
				mine, theirs := r.files(th)[c.path], r.files(sh)[c.path]
				if !bytes.Equal(r.files(base)[c.path], mine) && !bytes.Equal(mine, theirs) {
					return nil, failf(status.Aborted, "%s changed on both sides", c.path)
				}
				if c.kind == "deleted" {
					delete(files, c.path)
				} else {
					files[c.path] = theirs
				}
			}
			msg := sval.String(in, "message")
			if msg == "" {
				msg = "Merge " + sval.String(in, "source") + " into " + target
			}
			rev := f.commit(r, target, principal(call, in), msg, files, th, sh)
			if target == r.current {
				r.work = clone(files)
			}
			return f.revision(t, r, rev, true), nil
		}),
		"WorkingCopy.amend": unable("Commit", "rewriting of history"),
		"WorkingCopy.stack": unable("Repo", "stacks"),
		"WorkingCopy.locks": h("Repo", func(_ *session.ServerCall, _ map[string]any, r *fakeRepo) (any, error) {
			return f.locks(t, r, nil), nil
		}),
		"WorkingCopy.lock": h("Paths", func(call *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			who := principal(call, in)
			paths := strings_(sval.List(in, "paths"))
			if len(paths) == 0 {
				return nil, failf(status.InvalidArgument, "lock names files")
			}
			for _, p := range paths {
				if l, ok := r.locks[p]; ok && l.holder != who {
					return nil, failf(status.Aborted, "%s is locked by %s", p, l.holder)
				}
			}
			for _, p := range paths {
				if _, ok := r.locks[p]; !ok {
					r.locks[p] = fakeLock{holder: who, since: f.now()}
				}
			}
			return f.locks(t, r, paths), nil
		}),
		"WorkingCopy.unlock": h("Paths", func(call *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			who := principal(call, in)
			for _, p := range strings_(sval.List(in, "paths")) {
				if l, ok := r.locks[p]; ok {
					if l.holder != who {
						return nil, failf(status.FailedPrecondition, "%s is locked by %s", p, l.holder)
					}
					delete(r.locks, p)
				}
			}
			return nil, nil
		}),
		"WorkingCopy.setSparse": h("Sparse", func(_ *session.ServerCall, in map[string]any, r *fakeRepo) (any, error) {
			r.sparse = strings_(sval.List(in, "paths"))
			return f.info(t, r), nil
		}),
		"WorkingCopy.worktrees":      unable("Repo", "worktrees"),
		"WorkingCopy.addWorktree":    unable("NewWorktree", "worktrees"),
		"WorkingCopy.removeWorktree": unable("RemoveWorktree", "worktrees"),
	})
}

type revOut struct {
	id  string
	rev *fakeRev
}

func principal(call *session.ServerCall, in map[string]any) string {
	if p := sval.String(in, "principal"); p != "" {
		return p
	}
	p, _ := call.Principal()
	if p == "" {
		return "someone"
	}
	return p
}

func (f *Fake) info(t *sval.Types, r *fakeRepo) any {
	ab := make([]any, len(fakeAbilities))
	for n, a := range fakeAbilities {
		ab[n] = t.Enum("Ability." + a)
	}
	return t.MustStruct("RepoInfo", map[string]any{"label": r.label, "defaultBranch": DefaultBranch, "current": r.current,
		"abilities": ab, "sparse": anys(r.sparse)})
}

func (f *Fake) checkpoint(r *fakeRepo, name string, files map[string][]byte) *fakeRev {
	f.next++
	rev := &fakeRev{id: "cp-" + strconv.Itoa(f.next), author: "Rookery", at: f.now(), message: "checkpoint " + name, files: files}
	if head := r.branches[r.current]; head != "" {
		rev.parents = []string{head}
	}
	r.revs[rev.id] = rev
	return rev
}

var fakeCheckpointName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)

func validCheckpointName(name string) error {
	if name == "" || len(name) > 200 || !fakeCheckpointName.MatchString(name) || strings.Contains(name, "..") {
		return failf(status.InvalidArgument, "%q is not a checkpoint name", name)
	}
	return nil
}

func checkpointUnder(name, prefix string) bool {
	return name == prefix || strings.HasPrefix(name, prefix+"/")
}

func (f *Fake) commit(r *fakeRepo, branch, who, msg string, files map[string][]byte, parents ...string) *fakeRev {
	f.next++
	rev := &fakeRev{id: "cl-" + strconv.Itoa(f.next), author: who, at: f.now(), message: msg, files: files}
	for _, p := range parents {
		if p != "" {
			rev.parents = append(rev.parents, p)
		}
	}
	r.revs[rev.id] = rev
	r.branches[branch] = rev.id
	return rev
}

func (f *Fake) revision(t *sval.Types, r *fakeRepo, rev *fakeRev, withChanges bool) any {
	m := map[string]any{"id": rev.id, "label": "#" + strings.TrimPrefix(rev.id, "cl-"), "parents": anys(rev.parents),
		"author": t.MustStruct("Signature", map[string]any{"name": rev.author, "principal": rev.author}), "at": rev.at,
		"message": rev.message, "draft": false}
	if withChanges {
		old := map[string][]byte{}
		if len(rev.parents) > 0 {
			old = r.revs[rev.parents[0]].files
		}
		var list []any
		for _, c := range changes(old, rev.files) {
			list = append(list, t.MustStruct("PathChange", map[string]any{"path": c.path, "kind": t.Enum("ChangeKind." + c.kind), "binary": c.binary}))
		}
		m["changes"] = orEmpty(list)
	}
	return t.MustStruct("Revision", m)
}

func (f *Fake) status(t *sval.Types, r *fakeRepo) any {
	var list []any
	for _, c := range changes(r.headFiles(r.current), r.work) {
		list = append(list, t.MustStruct("PathChange", map[string]any{"path": c.path, "kind": t.Enum("ChangeKind." + c.kind), "binary": c.binary}))
	}
	m := map[string]any{"branch": r.current, "changes": orEmpty(list), "groups": []any{}}
	if h := r.branches[r.current]; h != "" {
		m["head"] = h
	}
	return t.MustStruct("WorkingState", m)
}

func (f *Fake) locks(t *sval.Types, r *fakeRepo, only []string) []any {
	out := []any{}
	for _, p := range slices.Sorted(func(yield func(string) bool) {
		for p := range r.locks {
			if !yield(p) {
				return
			}
		}
	}) {
		if only != nil && !slices.Contains(only, p) {
			continue
		}
		l := r.locks[p]
		out = append(out, t.MustStruct("Lock", map[string]any{"path": p, "holder": l.holder, "principal": l.holder, "since": l.since}))
	}
	return out
}

// resolve is a revision id or a branch's head.
func (r *fakeRepo) resolve(t *sval.Types, ref string) (string, error) {
	if name, ok := strings.CutPrefix(ref, "refs/checkpoints/"); ok {
		ref = name
	}
	if id, ok := r.checkpoints[ref]; ok {
		return id, nil
	}
	if head, ok := r.branches[ref]; ok {
		return head, nil
	}
	if _, ok := r.revs[ref]; ok {
		return ref, nil
	}
	return "", t.NotFound("revision", ref)
}

func (r *fakeRepo) files(id string) map[string][]byte {
	if id == "" {
		return map[string][]byte{}
	}
	return r.revs[id].files
}

func (r *fakeRepo) headFiles(branch string) map[string][]byte { return r.files(r.branches[branch]) }

// filesAt are the files at a revision or branch, or with "" the
// workspace's.
func (r *fakeRepo) filesAt(t *sval.Types, ref string) (map[string][]byte, error) {
	if ref == "" {
		return r.work, nil
	}
	id, err := r.resolve(t, ref)
	if err != nil {
		return nil, err
	}
	return r.files(id), nil
}

func (r *fakeRepo) touches(rev *fakeRev, path string) bool {
	old := map[string][]byte{}
	if len(rev.parents) > 0 {
		old = r.revs[rev.parents[0]].files
	}
	return slices.ContainsFunc(changes(old, rev.files), func(c change) bool { return under(c.path, path) })
}

// base is the nearest revision both a and b descend from.
func (r *fakeRepo) base(a, b string) string {
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		for _, p := range r.revs[id].parents {
			walk(p)
		}
	}
	walk(a)
	queue := []string{b}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == "" {
			continue
		}
		if seen[id] {
			return id
		}
		queue = append(queue, r.revs[id].parents...)
	}
	return ""
}

type change struct {
	path, kind string
	binary     bool
}

// changes are how cur differs from old, by path.
func changes(old, cur map[string][]byte) []change {
	var out []change
	for p, data := range cur {
		prev, ok := old[p]
		switch {
		case !ok:
			out = append(out, change{p, "added", isBinary(data)})
		case !bytes.Equal(prev, data):
			out = append(out, change{p, "modified", isBinary(data) || isBinary(prev)})
		}
	}
	for p, data := range old {
		if _, ok := cur[p]; !ok {
			out = append(out, change{p, "deleted", isBinary(data)})
		}
	}
	slices.SortFunc(out, func(a, b change) int { return strings.Compare(a.path, b.path) })
	return out
}

// patch is a unified diff of one file as a single hunk: every old line
// out, every new line in. It is a valid patch, if not a minimal one.
func patch(path string, old, cur []byte, kind string) string {
	split := func(b []byte) []string {
		if len(b) == 0 {
			return nil
		}
		return strings.SplitAfter(strings.TrimSuffix(string(b), "\n"), "\n")
	}
	ol, nl := split(old), split(cur)
	a, b := "a/"+path, "b/"+path
	if kind == "added" {
		a = "/dev/null"
	}
	if kind == "deleted" {
		b = "/dev/null"
	}
	var s strings.Builder
	fmt.Fprintf(&s, "--- %s\n+++ %s\n@@ -%d,%d +%d,%d @@\n", a, b, min(1, len(ol)), len(ol), min(1, len(nl)), len(nl))
	for _, l := range ol {
		s.WriteString("-" + strings.TrimSuffix(l, "\n") + "\n")
	}
	for _, l := range nl {
		s.WriteString("+" + strings.TrimSuffix(l, "\n") + "\n")
	}
	return s.String()
}

func isBinary(b []byte) bool { return bytes.IndexByte(b, 0) >= 0 }

func under(path, prefix string) bool {
	prefix = strings.Trim(prefix, "/")
	return prefix == "" || path == prefix || strings.HasPrefix(path, prefix+"/")
}

func clone(m map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		out[k] = bytes.Clone(v)
	}
	return out
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for n, s := range ss {
		out[n] = s
	}
	return out
}

func strings_(l []any) []string {
	out := make([]string, 0, len(l))
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func orEmpty(l []any) []any {
	if l == nil {
		return []any{}
	}
	return l
}
