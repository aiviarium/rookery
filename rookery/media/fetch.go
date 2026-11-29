package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultRelease is the Ubuntu release Fetch downloads.
const DefaultRelease = "26.04"

// ReleaseURL is where Ubuntu publishes a release's ISOs and SHA256SUMS.
func ReleaseURL(release string) string { return "https://releases.ubuntu.com/" + release + "/" }

var isoRE = regexp.MustCompile(`^([0-9a-f]{64}) [ *](ubuntu-([0-9.]+)-live-server-amd64\.iso)$`)

// PickISO returns the newest Ubuntu Server amd64 ISO in a SHA256SUMS file,
// as its name and SHA-256.
func PickISO(sums string) (name, sum string, err error) {
	type iso struct {
		v         []int
		name, sum string
	}
	var found []iso
	for _, line := range strings.Split(sums, "\n") {
		m := isoRE.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		var v []int
		for _, p := range strings.Split(m[3], ".") {
			n, _ := strconv.Atoi(p)
			v = append(v, n)
		}
		found = append(found, iso{v, m[2], m[1]})
	}
	if len(found) == 0 {
		return "", "", errors.New("SHA256SUMS lists no Ubuntu Server amd64 ISO")
	}
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i].v, found[j].v
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	last := found[len(found)-1]
	return last.name, last.sum, nil
}

// StallTimeout is how long a download may go without a byte before Fetch
// gives up.
const StallTimeout = 60 * time.Second

// Fetch downloads the newest Ubuntu Server ISO of release into dir, checked
// against the release's SHA256SUMS (over HTTPS; its signature is not
// checked), and returns its path and SHA-256. A copy already there that
// matches is kept.
func Fetch(ctx context.Context, release, dir string, log io.Writer) (path, sum string, err error) {
	if log == nil {
		log = io.Discard
	}
	base := ReleaseURL(release)
	sums, err := get(ctx, base+"SHA256SUMS", 1<<20)
	if err != nil {
		return "", "", err
	}
	name, sum, err := PickISO(string(sums))
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	path = filepath.Join(dir, name)
	if got, err := fileSHA256(path); err == nil && got == sum {
		fmt.Fprintf(log, "%s is here already and matches SHA256SUMS\n", name)
		return path, sum, nil
	}
	fmt.Fprintf(log, "Downloading %s%s\n", base, name)
	part := path + ".part"
	if err := download(ctx, base+name, part, log); err != nil {
		return "", "", err
	}
	got, err := fileSHA256(part)
	if err != nil {
		return "", "", err
	}
	if got != sum {
		_ = os.Remove(part)
		return "", "", fmt.Errorf("%s does not match SHA256SUMS (it is %s); the download was removed", name, got)
	}
	if err := os.Rename(part, path); err != nil {
		return "", "", err
	}
	return path, sum, nil
}

var client = &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 30 * time.Second, TLSHandshakeTimeout: 15 * time.Second}}

func get(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// download resumes into part, and gives up when no byte comes for
// StallTimeout.
func download(ctx context.Context, url, part string, log io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	have, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", url, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		have = 0
	case http.StatusPartialContent:
	default:
		return fmt.Errorf("fetch %s: %s", url, resp.Status)
	}
	total := have + resp.ContentLength
	alive := make(chan struct{}, 1)
	go func() {
		t := time.NewTimer(StallTimeout)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-alive:
				t.Reset(StallTimeout)
			case <-t.C:
				cancel()
				return
			}
		}
	}()
	w := bufio.NewWriterSize(f, 1<<20)
	buf := make([]byte, 1<<20)
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			have += int64(n)
			select {
			case alive <- struct{}{}:
			default:
			}
			if time.Since(last) > 10*time.Second {
				last = time.Now()
				fmt.Fprintf(log, "  %s of %s\n", size(have), size(total))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("the download of %s stalled for %v; run it again to resume", url, StallTimeout)
			}
			return fmt.Errorf("download %s: %w; run it again to resume", url, rerr)
		}
	}
	return w.Flush()
}

// SHA256 returns a file's SHA-256 in hex.
func SHA256(path string) (string, error) { return fileSHA256(path) }
