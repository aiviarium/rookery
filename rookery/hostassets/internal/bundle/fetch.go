// Package bundle builds the host assets: it fetches the npm packages they use at pinned versions, checks each
// tarball against the integrity the registry published for it, and bundles the assets' sources with them
// into one HTML document or one ES module each (rookery.hosts.host_clients.built_from_pins).
package bundle

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Package is an npm package at a pinned version.
type Package struct {
	// Name is the package's name, such as @xterm/xterm.
	Name string
	// Version is the exact version.
	Version string
	// Integrity is the registry's `dist.integrity` of the version's tarball: sha512- and its digest in base64.
	Integrity string
	// License is the SPDX identifier of the licence the package's files carry.
	License string
	// Source is where the package's source is, for the notice a bundle carries.
	Source string
	// Licenses are the licence texts to carry, by path inside the package.
	Licenses []string
}

// base is the package's name without its scope.
func (p Package) base() string { return p.Name[strings.LastIndex(p.Name, "/")+1:] }

// Tarball is the file the registry serves the version's files as.
func (p Package) Tarball() string { return p.base() + "-" + p.Version + ".tgz" }

// Tree is the files of a package, by path inside it.
type Tree struct {
	Package
	Files map[string][]byte
}

// Limits on what a tarball may unpack to: a tarball is untrusted until its integrity is checked, and its
// publisher is trusted no further than that.
const (
	maxTarball = 32 << 20
	maxFiles   = 20000
	maxTotal   = 128 << 20
)

// Fetcher gets the pinned packages from a registry, and keeps the tarballs it has checked in a folder.
type Fetcher struct {
	// Registry is the registry's address, https://registry.npmjs.org by default.
	Registry string
	// Cache is a folder for tarballs; none keeps nothing.
	Cache  string
	Client *http.Client
}

// Fetch returns the package's files. A tarball is used only when its sha512 is the pinned integrity, whether it
// comes from the cache or the registry.
func (f *Fetcher) Fetch(ctx context.Context, p Package) (*Tree, error) {
	if f.Cache != "" {
		if b, err := os.ReadFile(filepath.Join(f.Cache, p.Tarball())); err == nil && Verify(p, b) == nil {
			return unpack(p, b)
		}
	}
	b, err := f.download(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := Verify(p, b); err != nil {
		return nil, err
	}
	if f.Cache != "" {
		if err := keep(filepath.Join(f.Cache, p.Tarball()), b); err != nil {
			return nil, err
		}
	}
	return unpack(p, b)
}

// Verify checks a tarball against the pinned integrity.
func Verify(p Package, tarball []byte) error {
	algo, want, ok := strings.Cut(p.Integrity, "-")
	if !ok || algo != "sha512" {
		return fmt.Errorf("%s@%s: the pinned integrity %q is not sha512-<base64>", p.Name, p.Version, p.Integrity)
	}
	sum := sha512.Sum512(tarball)
	if got := base64.StdEncoding.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("%s@%s: the tarball's integrity is sha512-%s, not the pinned sha512-%s: it is not what was pinned", p.Name, p.Version, got, want)
	}
	return nil
}

func (f *Fetcher) download(ctx context.Context, p Package) ([]byte, error) {
	registry := strings.TrimRight(cmp.Or(f.Registry, "https://registry.npmjs.org"), "/")
	url := registry + "/" + p.Name + "/-/" + p.Tarball()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	c := f.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s@%s: %w", p.Name, p.Version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s@%s: %s answered %s", p.Name, p.Version, url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxTarball+1))
	if err != nil {
		return nil, fmt.Errorf("%s@%s: %w", p.Name, p.Version, err)
	}
	if len(b) > maxTarball {
		return nil, fmt.Errorf("%s@%s: the tarball is over %d bytes", p.Name, p.Version, maxTarball)
	}
	return b, nil
}

// keep writes a file whole or not at all.
func keep(file string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".tarball-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// unpack reads a tarball's regular files into memory, without its leading `package/`. Nothing is written to
// disk, so no entry's name can reach a path.
func unpack(p Package, tarball []byte) (*Tree, error) {
	zr, err := gzip.NewReader(bytes.NewReader(tarball))
	if err != nil {
		return nil, fmt.Errorf("%s@%s: %w", p.Name, p.Version, err)
	}
	t := &Tree{Package: p, Files: map[string][]byte{}}
	var total int64
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return t, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s@%s: %w", p.Name, p.Version, err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		_, rel, _ := strings.Cut(path.Clean(h.Name), "/")
		if rel == "" || strings.HasPrefix(h.Name, "/") || strings.Contains("/"+h.Name+"/", "/../") {
			return nil, fmt.Errorf("%s@%s: the tarball holds %q", p.Name, p.Version, h.Name)
		}
		total += h.Size
		if len(t.Files) >= maxFiles || total > maxTotal {
			return nil, fmt.Errorf("%s@%s: the tarball unpacks to more than %d files or %d bytes", p.Name, p.Version, maxFiles, maxTotal)
		}
		b, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return nil, fmt.Errorf("%s@%s: %w", p.Name, p.Version, err)
		}
		t.Files[rel] = b
	}
}
