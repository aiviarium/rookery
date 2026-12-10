package pluginsfacet

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// unpack unpacks a gzipped tar archive of a plugin source into dir, without
// the one folder that holds everything, if there is one. It refuses whole
// an archive over the upload limits, and one that holds a link, a special
// file or a name that leaves dir.
func unpack(archive, dir string) error {
	prefix, err := scan(archive)
	if err != nil {
		return err
	}
	f, tr, err := openArchive(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the archive is not a readable tar.gz: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, err := cleanName(h.Name)
		if err != nil {
			return err
		}
		if name == "" || name+"/" == prefix {
			continue
		}
		name = strings.TrimPrefix(name, prefix)
		dst := filepath.Join(dir, filepath.FromSlash(name))
		// The names were checked in scan and cleanName; this is the check
		// at the point of use.
		if !strings.HasPrefix(dst, filepath.Clean(dir)+string(filepath.Separator)) {
			return fmt.Errorf("%q leaves the source's folder", name)
		}
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return fmt.Errorf("%s is in the archive twice or clashes with a folder", name)
		}
		// The header's size is not trusted: what is read is counted.
		n, err := io.Copy(out, io.LimitReader(tr, MaxUploadUnpacked+1))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		if total += n; total > MaxUploadUnpacked {
			return fmt.Errorf("the archive unpacks to more than %d bytes", int64(MaxUploadUnpacked))
		}
	}
}

func openArchive(archive string) (*os.File, *tar.Reader, error) {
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
// find the folder around the source, if there is one: "NAME/", or "".
func scan(archive string) (string, error) {
	f, tr, err := openArchive(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var entries int
	var declared int64
	tops := map[string]bool{} // each top-level name, and whether it is a folder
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
		if entries++; entries > MaxUploadEntries {
			return "", fmt.Errorf("the archive holds more than %d files and folders", MaxUploadEntries)
		}
		if declared += h.Size; declared > MaxUploadUnpacked {
			return "", fmt.Errorf("the archive unpacks to more than %d bytes", int64(MaxUploadUnpacked))
		}
		top, rest, below := strings.Cut(name, "/")
		tops[top] = tops[top] || below && rest != "" || h.Typeflag == tar.TypeDir
	}
	if len(tops) == 1 {
		for t, folder := range tops {
			if folder {
				return t + "/", nil
			}
		}
	}
	return "", nil
}

// cleanName checks an entry's name and returns it as a relative slash
// path, "" for the archive's root.
func cleanName(n string) (string, error) {
	if strings.ContainsAny(n, "\x00\\") || strings.HasPrefix(n, "/") {
		return "", fmt.Errorf("%q is not a name for a file in a source", n)
	}
	n = strings.TrimPrefix(path.Clean(n), "./")
	if n == "." {
		return "", nil
	}
	for _, p := range strings.Split(n, "/") {
		if p == ".." || p == "" {
			return "", fmt.Errorf("%q leaves the source's folder", n)
		}
	}
	return n, nil
}

// ValidDigest reports whether s is a SHA-256 in lower-case hex.
func ValidDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' && c < 'a' || c > 'f' {
			return false
		}
	}
	return true
}
