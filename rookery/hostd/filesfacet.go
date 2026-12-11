//go:build linux

package hostd

import (
	"context"
	"io"
	"os"
	"strings"

	"github.com/aiviarium/sparrow/go/filesiface"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"golang.org/x/sys/unix"
)

func (d *Daemon) filesFacet() (*node.Facet, error) {
	return filesiface.FacetFor(FilesFacet(d.Node()), func(_ context.Context, call *session.ServerCall) (filesiface.Backend, error) {
		if _, err := d.hubCaller(call); err != nil {
			return nil, err
		}
		return hostFiles{d.agentActor()}, nil
	})
}

// hostFiles maps absolute paths to the same roots as Files, leaving confinement,
// atomic writes and the wire contract to Sparrow (rookery.hosts.host_files_roots).
type hostFiles struct{ *actor }

func (h hostFiles) locate(p string, write bool) (root, string, error) {
	r, rel, err := h.place(p)
	if err != nil || write && (!r.writable || rel == ".") {
		return root{}, "", filesiface.ErrDenied
	}
	if rel == "." {
		return r, "/", nil
	}
	return r, "/" + rel, nil
}

func (h hostFiles) withDir(p string, write bool, fn func(*filesiface.Dir, string) error) error {
	r, rel, err := h.locate(p, write)
	if err != nil {
		return err
	}
	return h.run(func() error {
		d, err := filesiface.OpenDir(r.path)
		if err != nil {
			return filesiface.FromOS(p, err)
		}
		defer d.Close()
		return fn(d, rel)
	})
}

// A virtual parent shows only the next step towards each allowed root.
func (h hostFiles) above(p string) []filesiface.Entry {
	var out []filesiface.Entry
	if p == "/" && len(h.roots) == 0 {
		return []filesiface.Entry{}
	}
	seen := map[string]bool{}
	for _, r := range h.roots {
		if within(p, r.path) {
			return nil
		}
		if within(r.path, p) {
			name, _, _ := strings.Cut(strings.TrimPrefix(r.path, strings.TrimSuffix(p, "/")+"/"), "/")
			if !seen[name] {
				out = append(out, filesiface.Entry{Name: name, Dir: true})
				seen[name] = true
			}
		}
	}
	return out
}

func (h hostFiles) Stat(ctx context.Context, p string) (st filesiface.Stat, err error) {
	if h.above(p) != nil {
		return filesiface.Stat{Dir: true, ReadOnly: true}, nil
	}
	err = h.withDir(p, false, func(d *filesiface.Dir, rel string) error {
		st, err = d.Stat(ctx, rel)
		r, _, _ := h.place(p)
		st.ReadOnly = st.ReadOnly || !r.writable
		return err
	})
	return
}

func (h hostFiles) List(ctx context.Context, p string) (es []filesiface.Entry, err error) {
	if es = h.above(p); es != nil {
		return es, nil
	}
	err = h.withDir(p, false, func(d *filesiface.Dir, rel string) error { es, err = d.List(ctx, rel); return err })
	return
}

func (h hostFiles) Read(ctx context.Context, p string, offset, length int64) (in io.ReadCloser, err error) {
	if h.above(p) != nil {
		return nil, filesiface.ErrPrecondition
	}
	err = h.withDir(p, false, func(d *filesiface.Dir, rel string) error { in, err = d.Read(ctx, rel, offset, length); return err })
	return
}

func (h hostFiles) Write(ctx context.Context, p string, in io.Reader, create, overwrite bool) (st filesiface.Stat, err error) {
	err = h.withDir(p, true, func(d *filesiface.Dir, rel string) error {
		st, err = d.Write(ctx, rel, in, create, overwrite)
		return err
	})
	return
}

func (h hostFiles) MakeDirectory(ctx context.Context, p string) error {
	return h.withDir(p, true, func(d *filesiface.Dir, rel string) error { return d.MakeDirectory(ctx, rel) })
}

func (h hostFiles) Delete(ctx context.Context, p string, recursive bool) error {
	return h.withDir(p, true, func(d *filesiface.Dir, rel string) error { return d.Delete(ctx, rel, recursive) })
}

func (h hostFiles) Rename(ctx context.Context, from, to string, overwrite bool) error {
	dest, target, err := h.locate(to, true)
	if err != nil {
		return err
	}
	return h.withDir(from, true, func(d *filesiface.Dir, rel string) error {
		src, _, _ := h.place(from)
		if src.path != dest.path {
			return filesiface.ErrPrecondition
		}
		return d.Rename(ctx, rel, target, overwrite)
	})
}

// The notifier opens new subfolders on its own goroutine. Each open
// therefore takes the agent's credentials separately.
func (h hostFiles) open(p string) (f *os.File, err error) {
	r, rel, err := h.place(p)
	if err != nil {
		return nil, filesiface.ErrDenied
	}
	err = h.run(func() error { f, err = openIn(r, rel, unix.O_RDONLY|unix.O_NONBLOCK, 0); return err })
	return
}

func (h hostFiles) Watch(ctx context.Context, p string, recursive bool) (*filesiface.Feed, error) {
	if h.above(p) == nil {
		return filesiface.Notify(ctx, h.open, p, recursive)
	}
	// The virtual parents themselves are fixed. A recursive watch reaches
	// each root below them without opening the real parent directories.
	ctx, cancel := context.WithCancel(ctx)
	feed := filesiface.NewFeed(ctx)
	feed.OnClose(cancel)
	if recursive {
		for _, r := range h.roots {
			if !within(r.path, p) {
				continue
			}
			sub, err := filesiface.Notify(ctx, h.open, r.path, true)
			if err != nil {
				feed.Close()
				return nil, err
			}
			go func() {
				defer sub.Close()
				for {
					ch, err := sub.Next(ctx)
					if err != nil {
						feed.Fail(err)
						return
					}
					feed.Send(ch)
				}
			}()
		}
	}
	return feed, nil
}
