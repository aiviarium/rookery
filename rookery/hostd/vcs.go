//go:build linux

package hostd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/vcsgit"
)

// vcsTimeout bounds one git, a push or a merge of a large repository
// included.
const vcsTimeout = 2 * time.Minute

// VcsFacet is the name of a host's rookery.vcs@1 facet, which serves the
// git working copies on the host.
func VcsFacet(node string) string { return node + ".vcs" }

// vcsFacet serves the git working copies inside the agent's file roots,
// with git run as the agent, as the file methods at use are. The hub
// grants it as it grants the host.
func (d *Daemon) vcsFacet() (*node.Facet, error) {
	return vcsgit.Facet(VcsFacet(d.Node()), vcsgit.Options{Host: vcsHost{d}, Wire: d.wire})
}

type vcsHost struct{ d *Daemon }

func (h vcsHost) Locate(locator string) (string, error) {
	r, rel, err := h.d.agentActor().place(locator)
	if err != nil {
		return "", err
	}
	return filepath.Join(r.path, rel), nil
}

func (h vcsHost) Git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return h.GitInput(ctx, dir, nil, args...)
}

func (h vcsHost) GitInput(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	a, err := h.d.resolve("agent")
	if err != nil {
		return nil, err
	}
	c, err := h.d.command(a, "agent", append([]string{"git"}, args...), dir, vcsgit.Env)
	if err != nil {
		return nil, err
	}
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	ctx, cancel := context.WithTimeout(ctx, vcsTimeout)
	defer cancel()
	return vcsgit.Run(ctx, c, args)
}

func (h vcsHost) GitWithEnv(ctx context.Context, dir string, env map[string]string, args ...string) ([]byte, error) {
	a, err := h.d.resolve("agent")
	if err != nil {
		return nil, err
	}
	full := make(map[string]string, len(vcsgit.Env)+len(env))
	for k, v := range vcsgit.Env {
		full[k] = v
	}
	for k, v := range env {
		full[k] = v
	}
	c, err := h.d.command(a, "agent", append([]string{"git"}, args...), dir, full)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, vcsTimeout)
	defer cancel()
	return vcsgit.Run(ctx, c, args)
}

func (h vcsHost) GitLines(ctx context.Context, dir string, fn func(line []byte) bool, args ...string) error {
	a, err := h.d.resolve("agent")
	if err != nil {
		return err
	}
	c, err := h.d.command(a, "agent", append([]string{"git"}, args...), dir, vcsgit.Env)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, vcsTimeout)
	defer cancel()
	return vcsgit.RunLines(ctx, c, args, fn)
}

// Remove removes a file or an empty folder as the agent, which owns the
// working copy git runs in.
func (h vcsHost) Remove(path string) error {
	x := h.d.agentActor()
	if _, _, err := x.place(path); err != nil {
		return err
	}
	return x.run(func() error {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}

func (h vcsHost) ReadDir(dir string) ([]vcsgit.Entry, error) {
	x := h.d.agentActor()
	r, rel, err := x.place(dir)
	if err != nil {
		return nil, err
	}
	var out []vcsgit.Entry
	err = x.run(func() error {
		f, err := openIn(r, rel, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		names, err := f.Readdirnames(-1)
		if err != nil {
			return err
		}
		for _, n := range names {
			var st unix.Stat_t
			if unix.Fstatat(int(f.Fd()), n, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
				continue
			}
			e := vcsgit.Entry{Name: n, Kind: "other"}
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				e.Kind = "folder"
			case unix.S_IFLNK:
				e.Kind = "link"
			case unix.S_IFREG:
				e.Kind, e.Size = "file", st.Size
			}
			out = append(out, e)
		}
		return nil
	})
	return out, err
}

func (h vcsHost) ReadFile(path string, off, limit int64) ([]byte, int64, error) {
	x := h.d.agentActor()
	r, rel, err := x.place(path)
	if err != nil {
		return nil, 0, err
	}
	var f *os.File
	if err := x.run(func() (err error) {
		f, err = openIn(r, rel, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
		return err
	}); err != nil {
		return nil, 0, err
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return nil, 0, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, 0, fmt.Errorf("%w: %s is not a file", errPrecondition, path)
	}
	return vcsgit.ReadAt(f, st.Size, off, limit)
}
