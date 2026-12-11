// Package release is the rookery program rookery serve offers its hosts
// (rookery.release, spec: rookery.hosts.updates): its own executable for its own
// system, and the programs for other systems installed beside it, with
// what Rookery last read of each host's rookeryd and whether hosts are
// updated as they link.
package release

import (
	"bytes"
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
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/rk"
)

// Dir is where programs for other systems go, as rookery-<os>-<arch>.
const Dir = "/usr/lib/rookery/release"

// Build is one program.
type Build struct {
	OS, Arch string
	SHA256   []byte
	Size     uint64
	path     string
}

// Release is what this server offers, and what it knows of hosts'.
type Release struct {
	version string
	program string // "" for the executable
	dir     string

	mu     sync.Mutex
	cache  map[string]cached // by path
	agents map[string]Agent  // by node
}

type cached struct {
	size  int64
	mtime time.Time
	sum   []byte
}

// New offers the program at program (the executable when ""), of
// version, and those in dir (Dir when "").
func New(version, program, dir string) *Release {
	if dir == "" {
		dir = Dir
	}
	return &Release{version: version, program: program, dir: dir, cache: map[string]cached{}, agents: map[string]Agent{}}
}

// Version is the server's.
func (r *Release) Version() string { return r.version }

func (r *Release) self() (string, error) {
	if r.program != "" {
		return r.program, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Builds are the programs on offer: this server's own for its system,
// then those in the directory for other systems, by system.
func (r *Release) Builds() ([]Build, error) {
	self, err := r.self()
	if err != nil {
		return nil, err
	}
	own, err := r.build(self, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, fmt.Errorf("this server's own program: %w", err)
	}
	out := []Build{own}
	ents, err := os.ReadDir(r.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range ents {
		sys, ok := strings.CutPrefix(e.Name(), "rookery-")
		goos, arch, ok2 := strings.Cut(sys, "-")
		if !ok || !ok2 || e.IsDir() || goos == own.OS && arch == own.Arch {
			continue
		}
		b, err := r.build(filepath.Join(r.dir, e.Name()), goos, arch)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	sort.Slice(out[1:], func(i, j int) bool { return out[1+i].OS+out[1+i].Arch < out[1+j].OS+out[1+j].Arch })
	return out, nil
}

// build hashes a program once per size and time of change.
func (r *Release) build(p, goos, arch string) (Build, error) {
	st, err := os.Stat(p)
	if err != nil {
		return Build{}, err
	}
	r.mu.Lock()
	c, ok := r.cache[p]
	r.mu.Unlock()
	if !ok || c.size != st.Size() || !c.mtime.Equal(st.ModTime()) {
		sum, err := fileSHA256(p)
		if err != nil {
			return Build{}, err
		}
		c = cached{size: st.Size(), mtime: st.ModTime(), sum: sum}
		r.mu.Lock()
		r.cache[p] = c
		r.mu.Unlock()
	}
	return Build{OS: goos, Arch: arch, SHA256: c.sum, Size: uint64(c.size), path: p}, nil
}

func fileSHA256(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// For is the build for a system, if there is one.
func (r *Release) For(goos, arch string) (Build, bool, error) {
	bs, err := r.Builds()
	if err != nil {
		return Build{}, false, err
	}
	for _, b := range bs {
		if b.OS == goos && b.Arch == arch {
			return b, true, nil
		}
	}
	return Build{}, false, nil
}

// ErrNoBuild is For's answer, as an error, for a system without one.
var ErrNoBuild = errors.New("no program for that system")

// Open opens the program for a system. The host checks what it reads
// against the build's SHA-256.
func (r *Release) Open(goos, arch string) (Build, io.ReadCloser, error) {
	b, ok, err := r.For(goos, arch)
	if err != nil {
		return b, nil, err
	}
	if !ok {
		return b, nil, fmt.Errorf("%w: %s/%s", ErrNoBuild, goos, arch)
	}
	f, err := os.Open(b.path)
	if err != nil {
		return b, nil, err
	}
	return b, f, nil
}

// Agent is what Rookery last read of a host's rookeryd.
type Agent struct {
	Home    string
	Version string
	Build   []byte
	OS      string
	Arch    string
	At      time.Time
}

// Seen records a host's rookeryd, by its node.
func (r *Release) Seen(node string, a Agent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.agents[node] = a
}

// Agent is what Rookery last read of a host's rookeryd.
func (r *Release) Agent(node string) (Agent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.agents[node]
	return a, ok
}

// Forget drops what Rookery read of a host's rookeryd, so it is read
// again: after it relinks or updates.
func (r *Release) Forget(node string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.agents, node)
}

// Behind reports whether a host's rookeryd is another build than the one
// on offer for its system. A rookeryd that reports no build predates
// Host.updateRookeryd, so it is behind too. Without a build for its
// system it is not behind: there is nothing to update it to.
func (r *Release) Behind(a Agent) bool {
	goos := a.OS
	if goos == "" {
		goos = "linux"
	}
	b, ok, err := r.For(goos, a.Arch)
	return err == nil && ok && !bytes.Equal(b.SHA256, a.Build)
}

// The auto-update switch, kept in Rookery's storage.
var autoKey = rk.StorageKey{Namespace: rk.RookeryNamespace, Scope: rk.StorageGlobal, Key: "release/autoUpdate"}

// AutoUpdate reports whether hosts are updated as they link: on unless
// turned off.
func AutoUpdate(ctx context.Context, p rk.State) (bool, error) {
	e, err := p.Storage().Get(ctx, autoKey)
	if err != nil || e == nil {
		return true, err
	}
	if v, ok := e.Value.(rk.Values); ok {
		if on, ok := v["on"].(bool); ok {
			return on, nil
		}
	}
	return true, nil
}

// SetAutoUpdate turns updating hosts as they link on or off.
func SetAutoUpdate(ctx context.Context, p rk.State, on bool) error {
	_, err := p.Storage().Set(ctx, autoKey, rk.Values{"on": on}, nil)
	return err
}

// Path is where the build's program is.
func (b Build) Path() string { return b.path }
