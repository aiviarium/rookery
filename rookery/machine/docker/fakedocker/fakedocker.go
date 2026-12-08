// Package fakedocker is a fake of the part of the Docker Engine API the
// provisioner uses (docker.Engine), in memory. A container is a folder;
// its commands run on this machine (machine/fakeexec) unless Hook takes
// them. The contract in machine/enginetest holds it to what a real Docker
// does.
package fakedocker

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"

	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/fakeexec"
)

// Fake is a Docker engine.
type Fake struct {
	Dir  string
	Hook fakeexec.Hook
	// Images are the images it has; nil: every one.
	Images []string
	// Built are the images Build made.
	Built []string
	// Registry are the images Pull finds; Pulled are the ones it pulled.
	Registry, Pulled []string

	mu         sync.Mutex
	containers map[string]*container // by id
	n          int
	// Made are the containers as asked for, by name, for tests.
	Made map[string]docker.NewContainer
}

type container struct {
	docker.Container
	root fakeexec.Root
}

// New makes a fake with its containers under dir.
func New(dir string) *Fake {
	return &Fake{Dir: dir, containers: map[string]*container{}, Made: map[string]docker.NewContainer{}}
}

func notFound(what string) error {
	return fmt.Errorf("docker: No such container: %s: %w", what, docker.ErrNotFound)
}

// Version is the fake's.
func (f *Fake) Version(ctx context.Context) (string, error) { return "29.9.2-fake", nil }

func (f *Fake) find(name string) *container {
	if c, ok := f.containers[name]; ok {
		return c
	}
	for _, c := range f.containers {
		if c.Name == name || len(name) >= 12 && len(c.ID) >= len(name) && c.ID[:len(name)] == name {
			return c
		}
	}
	return nil
}

func (c *container) copy() docker.Container {
	x := c.Container
	x.Labels = map[string]string{}
	for k, v := range c.Labels {
		x.Labels[k] = v
	}
	x.Addresses = nil
	if c.State == "running" {
		x.Addresses = append([]string{}, c.Addresses...)
	}
	return x
}

// Networks are bridge, host and none, as a fresh Docker has.
func (f *Fake) Networks(ctx context.Context) ([]string, error) {
	return []string{"bridge", "host", "none"}, nil
}

// Containers lists those with all the labels.
func (f *Fake) Containers(ctx context.Context, labels map[string]string) ([]docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []docker.Container{}
next:
	for _, c := range f.containers {
		for k, v := range labels {
			got, ok := c.Labels[k]
			if !ok || v != "" && got != v {
				continue next
			}
		}
		out = append(out, c.copy())
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

// Inspect is one.
func (f *Fake) Inspect(ctx context.Context, name string) (docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(name)
	if c == nil {
		return docker.Container{}, notFound(name)
	}
	return c.copy(), nil
}

// Create makes one, not started.
func (f *Fake) Create(ctx context.Context, n docker.NewContainer) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.find(n.Name) != nil {
		return "", fmt.Errorf("docker: Conflict. The container name %q is already in use", "/"+n.Name)
	}
	if f.Images != nil && !contains(f.Images, n.Image) {
		return "", fmt.Errorf("docker: No such image: %s", n.Image)
	}
	var b [32]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	dir := fmt.Sprintf("%s/%s", f.Dir, id[:12])
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	f.n++
	labels := map[string]string{}
	for k, v := range n.Labels {
		labels[k] = v
	}
	f.containers[id] = &container{Container: docker.Container{ID: id, Name: n.Name, Image: n.Image, State: "created", Labels: labels,
		Addresses: []string{fmt.Sprintf("172.30.0.%d", f.n+1)}}, root: fakeexec.Root(dir)}
	f.Made[n.Name] = n
	return id, nil
}

func (f *Fake) set(id, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return notFound(id)
	}
	c.State = state
	return nil
}

// Start starts one.
func (f *Fake) Start(ctx context.Context, id string) error { return f.set(id, "running") }

// Stop stops one.
func (f *Fake) Stop(ctx context.Context, id string) error { return f.set(id, "exited") }

// Remove removes one.
func (f *Fake) Remove(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return notFound(id)
	}
	delete(f.containers, c.ID)
	return os.RemoveAll(string(c.root))
}

// Exec runs a command in a running one.
func (f *Fake) Exec(ctx context.Context, id string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	f.mu.Lock()
	c := f.find(id)
	f.mu.Unlock()
	if c == nil {
		return -1, notFound(id)
	}
	if c.State != "running" {
		return -1, fmt.Errorf("docker: container %s is not running", id)
	}
	return c.root.Run(ctx, c.Name, f.Hook, cmd, stdin, stdout, stderr)
}

// Copy writes a file into one.
func (f *Fake) Copy(ctx context.Context, id, path string, mode os.FileMode, data []byte) error {
	f.mu.Lock()
	c := f.find(id)
	f.mu.Unlock()
	if c == nil {
		return notFound(id)
	}
	return c.root.Write(path, mode, bytes.NewReader(data))
}

// Root is a container's folder, for tests.
func (f *Fake) Root(name string) fakeexec.Root {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.find(name); c != nil {
		return c.root
	}
	return ""
}

// HasImage reports whether it has the image.
func (f *Fake) HasImage(ctx context.Context, ref string) (bool, error) {
	return f.Images == nil || contains(f.Images, ref), nil
}

// Build records the image as built.
func (f *Fake) Build(ctx context.Context, tag, target string, context []byte, log io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Images != nil {
		f.Images = append(f.Images, tag)
	}
	f.Built = append(f.Built, tag)
	return nil
}

// Pull adds the image when the registry has it.
func (f *Fake) Pull(ctx context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !contains(f.Registry, ref) {
		return fmt.Errorf("pulling %s: manifest unknown", ref)
	}
	if f.Images != nil {
		f.Images = append(f.Images, ref)
	}
	f.Pulled = append(f.Pulled, ref)
	return nil
}

// Logs writes one line.
func (f *Fake) Logs(ctx context.Context, id string, tail int, follow bool, w io.Writer) error {
	f.mu.Lock()
	c := f.find(id)
	f.mu.Unlock()
	if c == nil {
		return notFound(id)
	}
	_, err := fmt.Fprintf(w, "%s started\n", c.Name)
	return err
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

var _ docker.Engine = (*Fake)(nil)
