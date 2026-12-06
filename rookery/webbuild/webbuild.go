// Package webbuild keeps the web build the hub serves in a browser: a
// client's build as a tar.gz archive, unpacked into a directory per
// version and switched to by replacing one symbolic link, so the hub
// never serves a half-written build and an earlier one is one switch
// away.
//
// A Store's directory holds
//
//	versions/ID/     an unpacked build, ID the first 12 hex digits of the archive's SHA-256
//	versions/ID.json what is known of it
//	current          a link to versions/ID: what the hub serves
//	staging/         archives on their way in
//
// The hub serves the directory current names, and follows the link at
// every request, so a switch needs no restart.
package webbuild

import (
	"archive/tar"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Limits bound what an archive may hold. An archive that goes over one is
// refused whole.
type Limits struct {
	// Archive is the largest archive, in bytes.
	Archive int64
	// Unpacked is the most bytes the files hold together.
	Unpacked int64
	// File is the most bytes one file holds.
	File int64
	// Entries is the most files and folders.
	Entries int
}

// DefaultLimits suit a web build: a few thousand files, some hundreds of
// megabytes at the most.
var DefaultLimits = Limits{Archive: 256 << 20, Unpacked: 1 << 30, File: 256 << 20, Entries: 50000}

// Version is a build the store keeps.
type Version struct {
	// ID names the version's folder.
	ID string `json:"id"`
	// Digest is the archive's SHA-256, in hex.
	Digest string `json:"digest"`
	// Size is the archive's size in bytes.
	Size int64 `json:"size"`
	// Files and Bytes are what the archive unpacked to.
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	// At is when it was unpacked.
	At time.Time `json:"at"`
	// By is who put it there, and Origin where it came from: a URL, or
	// "upload".
	By     string `json:"by,omitempty"`
	Origin string `json:"origin,omitempty"`
}

// Store is the directory of builds.
type Store struct {
	Dir    string
	Limits Limits
}

const (
	// CurrentLink is the link the hub serves.
	CurrentLink = "current"
	versionsDir = "versions"
	stagingDir  = "staging"
	// Keep is how many builds the store holds besides the current one.
	Keep = 4
)

var idRE = regexp.MustCompile(`^[0-9a-f]{12}$`)

// ValidID reports whether s can name a version.
func ValidID(s string) bool { return idRE.MatchString(s) }

func (s Store) limits() Limits { return s.Limits.OrDefault() }

// OrDefault is the limits, or DefaultLimits when none are set.
func (l Limits) OrDefault() Limits {
	if l == (Limits{}) {
		return DefaultLimits
	}
	return l
}

// ServeDir is what the hub serves: the link, which names the current
// build.
func (s Store) ServeDir() string { return filepath.Join(s.Dir, CurrentLink) }

// Init makes the store's folders.
func (s Store) Init() error {
	for _, d := range []string{s.Dir, filepath.Join(s.Dir, versionsDir), filepath.Join(s.Dir, stagingDir)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// Staged is an archive that has arrived and not been unpacked.
type Staged struct {
	Path   string
	Digest string
	Size   int64
}

// ID is the version id the archive would have.
func (g Staged) ID() string { return g.Digest[:12] }

// ErrTooLarge is returned for an archive over the limit.
var ErrTooLarge = errors.New("the archive is larger than the limit")

// Stage keeps what r delivers in the staging folder, up to the archive
// limit, and says what it hashes to. A reader that fails leaves nothing.
func (s Store) Stage(r io.Reader) (Staged, error) {
	if err := s.Init(); err != nil {
		return Staged{}, err
	}
	f, err := os.CreateTemp(filepath.Join(s.Dir, stagingDir), "archive-*")
	if err != nil {
		return Staged{}, err
	}
	h := sha256.New()
	max := s.limits().Archive
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = fmt.Errorf("%w (%d bytes)", ErrTooLarge, max)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return Staged{}, err
	}
	return Staged{Path: f.Name(), Digest: hex.EncodeToString(h.Sum(nil)), Size: n}, nil
}

// Discard removes a staged archive.
func (g Staged) Discard() { _ = os.Remove(g.Path) }

// Install unpacks a staged archive as a version, which keeps no copy of
// the archive, and writes what is known of it. A version that is there
// already is kept as it is. It does not switch to it.
func (s Store) Install(g Staged, by, origin string) (Version, error) {
	defer g.Discard()
	v := Version{ID: g.ID(), Digest: g.Digest, Size: g.Size, At: time.Now().UTC().Truncate(time.Second), By: by, Origin: origin}
	dir := filepath.Join(s.Dir, versionsDir, v.ID)
	if old, err := s.Version(v.ID); err == nil && old.Digest == v.Digest {
		return old, nil
	}
	tmp, err := os.MkdirTemp(filepath.Join(s.Dir, stagingDir), "unpack-*")
	if err != nil {
		return Version{}, err
	}
	defer os.RemoveAll(tmp)
	n, b, err := Unpack(g.Path, tmp, s.limits())
	if err != nil {
		return Version{}, err
	}
	v.Files, v.Bytes = n, b
	// A leftover of an install that stopped half way.
	if err := os.RemoveAll(dir); err != nil {
		return Version{}, err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return Version{}, err
	}
	meta, _ := json.Marshal(v)
	if err := writeFile(dir+".json", meta); err != nil {
		return Version{}, err
	}
	return v, nil
}

func writeFile(p string, b []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ErrNoVersion is returned for a version the store does not keep.
var ErrNoVersion = errors.New("no such version")

// Version is what the store knows of one version.
func (s Store) Version(id string) (Version, error) {
	if !ValidID(id) {
		return Version{}, ErrNoVersion
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, versionsDir, id+".json"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Version{}, ErrNoVersion
		}
		return Version{}, err
	}
	var v Version
	if err := json.Unmarshal(b, &v); err != nil || v.ID != id {
		return Version{}, ErrNoVersion
	}
	if fi, err := os.Stat(filepath.Join(s.Dir, versionsDir, id)); err != nil || !fi.IsDir() {
		return Version{}, ErrNoVersion
	}
	return v, nil
}

// Versions are the builds the store keeps, the newest first.
func (s Store) Versions() ([]Version, error) {
	es, err := os.ReadDir(filepath.Join(s.Dir, versionsDir))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Version
	for _, e := range es {
		if !e.IsDir() {
			continue
		}
		if v, err := s.Version(e.Name()); err == nil {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].At.After(out[j].At) || out[i].At.Equal(out[j].At) && out[i].ID < out[j].ID
	})
	return out, nil
}

// Current is the id of the version the hub serves; "" before the first.
func (s Store) Current() (string, error) {
	t, err := os.Readlink(filepath.Join(s.Dir, CurrentLink))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	id := path.Base(filepath.ToSlash(t))
	if !ValidID(id) || path.Dir(filepath.ToSlash(t)) != versionsDir {
		return "", fmt.Errorf("%s names %q, which is no version of the store", CurrentLink, t)
	}
	return id, nil
}

// Use switches the hub to a version, in one step: the link is made apart
// and renamed over the old one. It then removes the builds beyond Keep.
func (s Store) Use(id string) error {
	if _, err := s.Version(id); err != nil {
		return err
	}
	tmp := filepath.Join(s.Dir, ".current-"+randomName())
	if err := os.Symlink(path.Join(versionsDir, id), tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(s.Dir, CurrentLink)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return s.Prune()
}

// Prune removes the oldest builds, keeping the current one and Keep more.
func (s Store) Prune() error {
	cur, err := s.Current()
	if err != nil {
		return err
	}
	vs, err := s.Versions()
	if err != nil {
		return err
	}
	kept := 0
	for _, v := range vs {
		if v.ID == cur {
			continue
		}
		if kept++; kept <= Keep {
			continue
		}
		p := filepath.Join(s.Dir, versionsDir, v.ID)
		if err := os.RemoveAll(p); err != nil {
			return err
		}
		_ = os.Remove(p + ".json")
	}
	return nil
}

// Clean removes what an interrupted call left in the staging folder.
func (s Store) Clean() {
	es, _ := os.ReadDir(filepath.Join(s.Dir, stagingDir))
	for _, e := range es {
		_ = os.RemoveAll(filepath.Join(s.Dir, stagingDir, e.Name()))
	}
}

func randomName() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Unpack unpacks a gzipped tar archive into dir, as UnpackAny does, and
// refuses one with no index.html at its top.
func Unpack(archive, dir string, l Limits) (int, int64, error) {
	files, total, err := UnpackAny(archive, dir, l)
	if err != nil {
		return 0, 0, err
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		return 0, 0, errors.New("the archive has no index.html at its top")
	}
	return files, total, nil
}

// UnpackAny unpacks an archive into dir, refusing whole one over l and
// one that holds a link, a special file or a name that leaves dir.
func UnpackAny(archive, dir string, l Limits) (int, int64, error) {
	prefix, err := scan(archive, l)
	if err != nil {
		return 0, 0, err
	}
	f, tr, err := open(archive)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	var files int
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, 0, fmt.Errorf("the archive is not a readable tar.gz: %w", err)
		}
		name, ok, err := entryName(h, prefix)
		if err != nil {
			return 0, 0, err
		}
		if !ok {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(name))
		// The names were checked in scan and cleanName; this is the check
		// at the point of use.
		if !strings.HasPrefix(dst, filepath.Clean(dir)+string(filepath.Separator)) {
			return 0, 0, fmt.Errorf("%q leaves the build's folder", name)
		}
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return 0, 0, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return 0, 0, err
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return 0, 0, fmt.Errorf("%s is in the archive twice or clashes with a folder", name)
		}
		// The header's size is not trusted: what is read is counted.
		n, err := io.Copy(out, io.LimitReader(tr, l.File+1))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return 0, 0, err
		}
		if n > l.File {
			return 0, 0, fmt.Errorf("%s is larger than %d bytes", name, l.File)
		}
		if total += n; total > l.Unpacked {
			return 0, 0, fmt.Errorf("the archive unpacks to more than %d bytes", l.Unpacked)
		}
		files++
	}
	return files, total, nil
}

func open(archive string) (*os.File, *tar.Reader, error) {
	f, err := os.Open(archive)
	if err != nil {
		return nil, nil, err
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, nil, errors.New("the archive is not a gzip file: make it with tar czf")
	}
	return f, tar.NewReader(zr), nil
}

// scan reads the archive's headers once, to check names and counts and to
// find the folder around the build, if there is one.
func scan(archive string, l Limits) (string, error) {
	f, tr, err := open(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var entries int
	var declared int64
	tops := map[string]bool{}
	index := false
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("the archive is not a readable tar.gz: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
			return "", fmt.Errorf("%s is a link or a special file: only files and folders are allowed", h.Name)
		}
		name, err := cleanName(h.Name)
		if err != nil {
			return "", err
		}
		if name == "" {
			continue
		}
		if entries++; entries > l.Entries {
			return "", fmt.Errorf("the archive holds more than %d files and folders", l.Entries)
		}
		if h.Size > l.File {
			return "", fmt.Errorf("%s is larger than %d bytes", name, l.File)
		}
		if declared += h.Size; declared > l.Unpacked {
			return "", fmt.Errorf("the archive unpacks to more than %d bytes", l.Unpacked)
		}
		top, _, _ := strings.Cut(name, "/")
		tops[top] = true
		if name == "index.html" && h.Typeflag == tar.TypeReg {
			index = true
		}
	}
	if index {
		return "", nil
	}
	if len(tops) == 1 {
		for t := range tops {
			return t + "/", nil
		}
	}
	return "", nil
}

// cleanName checks an entry's name and returns it as a relative slash
// path, "" for the archive's root.
func cleanName(n string) (string, error) {
	if strings.ContainsAny(n, "\x00\\") || strings.HasPrefix(n, "/") {
		return "", fmt.Errorf("%q is not a name for a file in a build", n)
	}
	n = strings.TrimPrefix(path.Clean(n), "./")
	if n == "." {
		return "", nil
	}
	for _, p := range strings.Split(n, "/") {
		if p == ".." || p == "" {
			return "", fmt.Errorf("%q leaves the build's folder", n)
		}
	}
	return n, nil
}

// entryName is the name an entry gets in the build, without the folder
// around it. ok is false for entries that are not part of it.
func entryName(h *tar.Header, prefix string) (string, bool, error) {
	if h.Typeflag == tar.TypeXGlobalHeader {
		return "", false, nil
	}
	n, err := cleanName(h.Name)
	if err != nil || n == "" {
		return "", false, err
	}
	if prefix != "" {
		if n+"/" == prefix {
			return "", false, nil
		}
		n = strings.TrimPrefix(n, prefix)
	}
	return n, true, nil
}

const candidateDir = "candidate"

var digestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidDigest reports whether s is a SHA-256 in lower case hex.
func ValidDigest(s string) bool { return digestRE.MatchString(s) }

// KeepCandidate moves a staged archive to the candidate folder, where it
// waits to be accepted, and removes any other there.
func (s Store) KeepCandidate(g Staged) (Staged, error) {
	dir := filepath.Join(s.Dir, candidateDir)
	if err := os.RemoveAll(dir); err != nil {
		return Staged{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Staged{}, err
	}
	dst := filepath.Join(dir, g.Digest)
	if err := os.Rename(g.Path, dst); err != nil {
		return Staged{}, err
	}
	return Staged{Path: dst, Digest: g.Digest, Size: g.Size}, nil
}

// Candidate is the kept archive with that digest.
func (s Store) Candidate(digest string) (Staged, error) {
	if !ValidDigest(digest) {
		return Staged{}, ErrNoVersion
	}
	p := filepath.Join(s.Dir, candidateDir, digest)
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return Staged{}, ErrNoVersion
	}
	return Staged{Path: p, Digest: digest, Size: fi.Size()}, nil
}

// DropCandidate removes the kept archive.
func (s Store) DropCandidate() { _ = os.RemoveAll(filepath.Join(s.Dir, candidateDir)) }
