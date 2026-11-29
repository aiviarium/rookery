package hostd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// Limits of the file methods.
const (
	ListDefault = 500
	ListMax     = 5000
	// FileMax is the largest file Files.write takes.
	FileMax = 4 << 30
)

// A root is a folder the file methods may reach.
type root struct {
	path     string
	writable bool
}

// roots are the file roots of rookeryd.json, the agent's home by default.
func (d *Daemon) roots() []root {
	s := d.settings()
	paths := s.Roots
	if len(paths) == 0 {
		if a, err := d.resolve("agent"); err == nil {
			paths = []string{a.Home}
		}
	}
	ro := map[string]bool{}
	for _, p := range s.ReadOnly {
		ro[filepath.Clean(p)] = true
	}
	var out []root
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		out = append(out, root{path: p, writable: !ro[p]})
	}
	return out
}

func within(p, dir string) bool {
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

// place finds the root a path is inside, and the path relative to it.
func (d *Daemon) place(p string) (root, string, error) {
	if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
		return root{}, "", fmt.Errorf("%w: %q is not an absolute path", errInvalid, p)
	}
	p = filepath.Clean(p)
	var best *root
	for _, r := range d.roots() {
		if within(p, r.path) && (best == nil || len(r.path) > len(best.path)) {
			r := r
			best = &r
		}
	}
	if best == nil {
		return root{}, "", fmt.Errorf("%w: %s is outside the host's file roots", errDenied, p)
	}
	rel, _ := filepath.Rel(best.path, p)
	return *best, rel, nil
}

// asAgent runs fn on a thread whose filesystem uid, gid and groups are
// the agent's, so the kernel checks what the agent may do and what fn
// makes belongs to the agent. In single mode, or when rookeryd already
// runs as the agent, it runs fn as it is.
func (d *Daemon) asAgent(fn func() error) error {
	a, err := d.resolve("agent")
	if err != nil {
		return err
	}
	if d.layout.Single || a.UID == uint32(os.Getuid()) {
		return fn()
	}
	runtime.LockOSThread()
	mine, err := unix.Getgroups()
	if err != nil {
		runtime.UnlockOSThread()
		return err
	}
	groups := groupsOf(a)
	if err := setThreadCreds(a.UID, a.GID, groups); err != nil {
		// The thread may be half changed: let it die with the goroutine.
		return fmt.Errorf("acting as %s: %w", a.Name, err)
	}
	ferr := fn()
	own := make([]uint32, len(mine))
	for i, g := range mine {
		own[i] = uint32(g)
	}
	if err := setThreadCreds(uint32(os.Getuid()), uint32(os.Getgid()), own); err != nil {
		return fmt.Errorf("acting as root again: %w", err)
	}
	runtime.UnlockOSThread()
	return ferr
}

// setThreadCreds changes the calling thread's filesystem ids and groups
// only: raw system calls, unlike syscall.Setgroups, which changes every
// thread.
func setThreadCreds(uid, gid uint32, groups []uint32) error {
	var p uintptr
	if len(groups) > 0 {
		p = uintptr(unsafe.Pointer(&groups[0]))
	}
	if _, _, e := syscall.RawSyscall(syscall.SYS_SETGROUPS, uintptr(len(groups)), p, 0); e != 0 {
		return e
	}
	// setfsgid and setfsuid answer the previous id, never an error.
	_, _, _ = syscall.RawSyscall(syscall.SYS_SETFSGID, uintptr(gid), 0, 0)
	_, _, _ = syscall.RawSyscall(syscall.SYS_SETFSUID, uintptr(uid), 0, 0)
	// setfsuid answers the previous id; read it back to check.
	if got, _, _ := syscall.RawSyscall(syscall.SYS_SETFSUID, ^uintptr(0), 0, 0); uint32(got) != uid {
		return fmt.Errorf("the filesystem uid is %d, not %d", got, uid)
	}
	return nil
}

var resolveFlags = uint64(unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS)

// openIn opens rel beneath a root, never leaving it by .. or a link.
func openIn(r root, rel string, flags int, mode uint32) (*os.File, error) {
	rfd, err := unix.Open(r.path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rfd)
	fd, err := unix.Openat2(rfd, rel, &unix.OpenHow{Flags: uint64(flags | unix.O_CLOEXEC), Mode: uint64(mode), Resolve: resolveFlags})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), filepath.Join(r.path, rel)), nil
}

// parentIn opens the folder holding rel, for the calls that take a name
// in a folder (mkdirat, unlinkat, renameat), which never follow a link
// in the last part.
func parentIn(r root, rel string) (*os.File, string, error) {
	dir, name := filepath.Split(rel)
	if dir == "" {
		dir = "."
	}
	f, err := openIn(r, dir, unix.O_PATH|unix.O_DIRECTORY, 0)
	return f, name, err
}

func (d *Daemon) fileInfo(p string, st *unix.Stat_t, target string) value.Struct {
	kind := "other"
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		kind = "file"
	case unix.S_IFDIR:
		kind = "directory"
	case unix.S_IFLNK:
		kind = "symlink"
	}
	f := map[string]any{"path": p, "kind": d.t.Enum("FileKind." + kind), "size": uint64(st.Size), "mode": uint64(st.Mode & 0o7777),
		"modifiedAt": time.Unix(st.Mtim.Sec, st.Mtim.Nsec).UTC()}
	if target != "" {
		f["target"] = target
	}
	return d.t.MustStruct("FileInfo", f)
}

// lstat reads what is at rel without following a link there.
func (d *Daemon) lstat(r root, rel string) (*unix.Stat_t, string, error) {
	if rel == "." {
		f, err := openIn(r, ".", unix.O_PATH, 0)
		if err != nil {
			return nil, "", err
		}
		defer f.Close()
		var st unix.Stat_t
		return &st, "", unix.Fstat(int(f.Fd()), &st)
	}
	dir, name, err := parentIn(r, rel)
	if err != nil {
		return nil, "", err
	}
	defer dir.Close()
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, "", err
	}
	target := ""
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		buf := make([]byte, 4096)
		if n, err := unix.Readlinkat(int(dir.Fd()), name, buf); err == nil {
			target = string(buf[:n])
		}
	}
	return &st, target, nil
}

// fsErr turns a system error of a path into a handler's error.
func fsErr(p string, err error) error {
	switch {
	case errors.Is(err, unix.ENOENT):
		return fmt.Errorf("%w: nothing is at %s", errNotFound, p)
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w: the agent may not reach %s", errDenied, p)
	case errors.Is(err, unix.EXDEV), errors.Is(err, unix.ELOOP):
		return fmt.Errorf("%w: %s leads outside its root", errDenied, p)
	case errors.Is(err, unix.ENOTDIR):
		return fmt.Errorf("%w: a part of %s is not a folder", errPrecondition, p)
	case errors.Is(err, unix.EISDIR):
		return fmt.Errorf("%w: %s is a folder", errPrecondition, p)
	}
	return err
}

func (d *Daemon) fileStat(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	p, _ := in.(string)
	r, rel, err := d.place(p)
	if err != nil {
		return nil, err
	}
	var out any
	err = d.asAgent(func() error {
		st, target, err := d.lstat(r, rel)
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if err != nil {
			return err
		}
		out = d.fileInfo(filepath.Join(r.path, rel), st, target)
		return nil
	})
	if err != nil {
		return nil, fsErr(p, err)
	}
	return out, nil
}

func (d *Daemon) fileList(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ListRequest")
	if err != nil {
		return nil, err
	}
	p := sval.String(f, "path")
	r, rel, err := d.place(p)
	if err != nil {
		return nil, err
	}
	limit := ListDefault
	if l := sval.Uint(f, "limit"); l > 0 {
		limit = int(min(l, ListMax))
	}
	after, _ := f["after"].([]byte)
	full := filepath.Join(r.path, rel)
	var entries []any
	var next, last string
	err = d.asAgent(func() error {
		dir, err := openIn(r, rel, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		defer dir.Close()
		names, err := dir.Readdirnames(-1)
		if err != nil {
			return err
		}
		sort.Strings(names)
		for _, n := range names {
			if len(after) > 0 && n <= string(after) {
				continue
			}
			if len(entries) == limit {
				next = last
				break
			}
			var st unix.Stat_t
			if unix.Fstatat(int(dir.Fd()), n, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
				continue
			}
			target := ""
			if st.Mode&unix.S_IFMT == unix.S_IFLNK {
				buf := make([]byte, 4096)
				if k, err := unix.Readlinkat(int(dir.Fd()), n, buf); err == nil {
					target = string(buf[:k])
				}
			}
			entries = append(entries, d.fileInfo(filepath.Join(full, n), &st, target))
			last = n
		}
		return nil
	})
	if err != nil {
		return nil, fsErr(p, err)
	}
	if entries == nil {
		entries = []any{}
	}
	out := map[string]any{"path": full, "entries": entries}
	if next != "" {
		out["next"] = []byte(next)
	}
	return d.t.MustStruct("Listing", out), nil
}

func (d *Daemon) fileRead(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ReadRequest")
	if err != nil {
		return nil, err
	}
	p := sval.String(f, "path")
	r, rel, err := d.place(p)
	if err != nil {
		return nil, err
	}
	var file *os.File
	err = d.asAgent(func() error {
		var err error
		file, err = openIn(r, rel, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
		return err
	})
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return nil, fmt.Errorf("%w: %s is a link", errPrecondition, p)
		}
		return nil, fsErr(p, err)
	}
	defer file.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, fmt.Errorf("%w: %s is not a file", errPrecondition, p)
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return nil, fsErr(p, err)
	}
	off := sval.Uint(f, "offset")
	if off > uint64(st.Size) {
		return nil, fmt.Errorf("%w: %s has %d bytes", errOutOfRange, p, st.Size)
	}
	n := uint64(st.Size) - off
	if l, ok := f["length"].(uint64); ok && l < n {
		n = l
	}
	info := d.fileInfo(filepath.Join(r.path, rel), &st, "")
	if err := call.Respond(ctx, d.t.MustStruct("FileData", map[string]any{"info": info, "sha256": h.Sum(nil), "data": value.Token(1)})); err != nil {
		return nil, err
	}
	w := call.Writer(ctx, 1)
	if _, err := io.Copy(w, io.NewSectionReader(file, int64(off), int64(n))); err != nil {
		return nil, err
	}
	return nil, w.Close()
}

func (d *Daemon) fileWrite(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "WriteFile")
	if err != nil {
		return nil, err
	}
	p := sval.String(f, "path")
	r, rel, err := d.place(p)
	if err != nil {
		return nil, err
	}
	if !r.writable {
		return nil, fmt.Errorf("%w: %s is read only", errDenied, r.path)
	}
	if rel == "." {
		return nil, fmt.Errorf("%w: %s is a root", errPrecondition, p)
	}
	ifMatch, hasMatch := f["ifMatch"].([]byte)
	overwrite, _ := f["overwrite"].(bool)
	mode := uint32(0o644)
	if m, ok := f["mode"].(uint64); ok {
		mode = uint32(m & 0o777)
	}
	tok, ok := f["data"].(value.Token)
	if !ok {
		return nil, fmt.Errorf("%w: the data is a byte stream", errInvalid)
	}
	full := filepath.Join(r.path, rel)
	dirRel, name := filepath.Split(rel)
	rnd := newID()
	tmpName := fmt.Sprintf(".%s.rookery-%x", name, rnd[:6])
	var tmp *os.File
	err = d.asAgent(func() error {
		if err := mkdirsIn(r, dirRel); err != nil {
			return err
		}
		var err error
		tmp, err = openIn(r, filepath.Join(dirRel, tmpName), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, mode)
		return err
	})
	if err != nil {
		return nil, fsErr(p, err)
	}
	removeTmp := func() {
		_ = d.asAgent(func() error {
			if dir, n, err := parentIn(r, filepath.Join(dirRel, tmpName)); err == nil {
				_ = unix.Unlinkat(int(dir.Fd()), n, 0)
				dir.Close()
			}
			return nil
		})
	}
	done := false
	defer func() {
		tmp.Close()
		if !done {
			removeTmp()
		}
	}()
	n, err := io.Copy(tmp, io.LimitReader(call.Reader(uint64(tok)), FileMax+1))
	if err != nil {
		return nil, err
	}
	if n > FileMax {
		return nil, fmt.Errorf("%w: a file is at most %d bytes", errExhausted, int64(FileMax))
	}
	if err := tmp.Sync(); err != nil {
		return nil, err
	}
	_ = tmp.Chmod(os.FileMode(mode)) // past the umask
	var st unix.Stat_t
	err = d.asAgent(func() error {
		dir, _, err := parentIn(r, rel)
		if err != nil {
			return err
		}
		defer dir.Close()
		var cur unix.Stat_t
		exists := unix.Fstatat(int(dir.Fd()), name, &cur, unix.AT_SYMLINK_NOFOLLOW) == nil
		switch {
		case hasMatch && len(ifMatch) > 0:
			if !exists || cur.Mode&unix.S_IFMT != unix.S_IFREG {
				return fmt.Errorf("%w: %s is not there to match", errAborted, p)
			}
			old, err := openIn(r, rel, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
			if err != nil {
				return err
			}
			h := sha256.New()
			_, err = io.Copy(h, old)
			old.Close()
			if err != nil {
				return err
			}
			if string(h.Sum(nil)) != string(ifMatch) {
				return fmt.Errorf("%w: %s changed since it was read", errAborted, p)
			}
		case hasMatch, !overwrite:
			if exists {
				return fmt.Errorf("%w: %s exists", errExists, p)
			}
		}
		if exists && cur.Mode&unix.S_IFMT == unix.S_IFDIR {
			return unix.EISDIR
		}
		flags := uint(0)
		if !exists {
			flags = unix.RENAME_NOREPLACE
		}
		if err := unix.Renameat2(int(dir.Fd()), tmpName, int(dir.Fd()), name, flags); err != nil {
			if errors.Is(err, unix.EEXIST) {
				return fmt.Errorf("%w: %s exists", errExists, p)
			}
			return err
		}
		return unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	})
	if err != nil {
		return nil, fsErr(p, err)
	}
	done = true
	return d.fileInfo(full, &st, ""), nil
}

// mkdirsIn makes the folders of rel beneath a root.
func mkdirsIn(r root, rel string) error {
	rel = strings.Trim(filepath.Clean(rel), "/")
	if rel == "." || rel == "" {
		return nil
	}
	cur := "."
	for _, part := range strings.Split(rel, "/") {
		dir, err := openIn(r, cur, unix.O_PATH|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		err = unix.Mkdirat(int(dir.Fd()), part, 0o755)
		dir.Close()
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return err
		}
		cur = filepath.Join(cur, part)
	}
	return nil
}

func (d *Daemon) fileRemove(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "RemoveRequest")
	if err != nil {
		return nil, err
	}
	p := sval.String(f, "path")
	r, rel, err := d.place(p)
	if err != nil {
		return nil, err
	}
	if !r.writable {
		return nil, fmt.Errorf("%w: %s is read only", errDenied, r.path)
	}
	if rel == "." {
		return nil, fmt.Errorf("%w: %s is a root, which stays", errPrecondition, p)
	}
	recursive, _ := f["recursive"].(bool)
	err = d.asAgent(func() error { return removeIn(r, rel, recursive) })
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
		return nil, fmt.Errorf("%w: %s is a folder that holds files; remove it with recursive", errPrecondition, p)
	}
	if err != nil {
		return nil, fsErr(p, err)
	}
	return nil, nil
}

// removeIn removes rel beneath a root, a folder with what it holds when
// recursive, never following a link.
func removeIn(r root, rel string, recursive bool) error {
	dir, name, err := parentIn(r, rel)
	if err != nil {
		return err
	}
	defer dir.Close()
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unix.Unlinkat(int(dir.Fd()), name, 0)
	}
	if recursive {
		sub, err := openIn(r, rel, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		names, err := sub.Readdirnames(-1)
		sub.Close()
		if err != nil {
			return err
		}
		for _, n := range names {
			if err := removeIn(r, filepath.Join(rel, n), true); err != nil && !errors.Is(err, unix.ENOENT) {
				return err
			}
		}
	}
	return unix.Unlinkat(int(dir.Fd()), name, unix.AT_REMOVEDIR)
}
