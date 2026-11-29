package install

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
)

// Bun runs the extension host, plugins' host halves and live documents
// (plan section 8). The install puts it where rookery serve looks first.
const (
	BunVersion = "1.4.3"
	BunPath    = "/usr/lib/rookery/bun"
)

// bunSums are the SHA-256 of Bun's release archives, from the release's
// SHASUMS256.txt.
var bunSums = map[string]string{
	"bun-linux-x64.zip":          "3e730528d89775f03f87f05c06787c4df4099d0a37f3f252e7b829cb23816e18",
	"bun-linux-x64-baseline.zip": "1fc2edac843102909e3a1be1d8d9802cc6071cf074e67e88231f4ffe0f8b397b",
	"bun-linux-aarch64.zip":      "efa9813da5ed72423bf847f916e8d2c47c0d776add972354026a75e10da9aa21",
}

// bunDownloadTimeout bounds the download of Bun's archive (about 40 MB).
const bunDownloadTimeout = 2 * time.Minute

// bunArchive names the release archive for this machine: the baseline
// build on x86-64 without AVX2.
func bunArchive() (string, error) {
	switch runtime.GOARCH {
	case "amd64":
		if b, err := os.ReadFile("/proc/cpuinfo"); err == nil && !bytes.Contains(b, []byte(" avx2")) {
			return "bun-linux-x64-baseline.zip", nil
		}
		return "bun-linux-x64.zip", nil
	case "arm64":
		return "bun-linux-aarch64.zip", nil
	}
	return "", fmt.Errorf("there is no Bun build for %s", runtime.GOARCH)
}

// bunStep installs Bun 1.4.3 as BunPath: from --bun, a release archive
// (checked against its SHA-256) or a bun binary of that version, or else
// downloaded from Bun's GitHub release and checked.
func (i *Installer) bunStep(ctx context.Context) (string, error) {
	if v, err := i.run(ctx, BunPath, "--version"); err == nil && v == BunVersion {
		return "up to date", nil
	}
	name, err := bunArchive()
	if err != nil {
		return "", err
	}
	var bin []byte
	from := ""
	switch src := i.a.Bun; {
	case src != "" && strings.HasSuffix(src, ".zip"):
		b, err := os.ReadFile(src)
		if err != nil {
			return "", err
		}
		if bin, err = unzipBun(b, name); err != nil {
			return "", fmt.Errorf("--bun %s: %w", src, err)
		}
		from = "from " + src
	case src != "":
		// A binary has no published checksum; its version is checked
		// once it is in place.
		if bin, err = os.ReadFile(src); err != nil {
			return "", err
		}
		from = "from " + src
	default:
		url := "https://github.com/oven-sh/bun/releases/download/bun-v" + BunVersion + "/" + name
		b, err := download(ctx, url)
		if err != nil {
			return "", fmt.Errorf("downloading Bun: %w; give the release's %s with --bun FILE on a machine that cannot reach GitHub", err, name)
		}
		if bin, err = unzipBun(b, name); err != nil {
			return "", fmt.Errorf("%s: %w", url, err)
		}
		from = "downloaded"
	}
	if err := os.MkdirAll(filepath.Dir(BunPath), 0o755); err != nil {
		return "", err
	}
	if err := config.WriteFile(BunPath, bin, 0o755); err != nil {
		return "", err
	}
	if v, err := i.run(ctx, BunPath, "--version"); err != nil || v != BunVersion {
		_ = os.Remove(BunPath)
		return "", fmt.Errorf("the Bun installed is %q, not %s (%v); give Bun %s with --bun", v, BunVersion, err, BunVersion)
	}
	i.unitsChanged = true // rookery serve looks for Bun when it starts
	return "installed " + BunVersion + " " + from, nil
}

// unzipBun checks a release archive's SHA-256 and returns its bun.
func unzipBun(b []byte, name string) ([]byte, error) {
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != bunSums[name] {
		return nil, fmt.Errorf("the archive's SHA-256 is %s, not that of Bun %s's %s", got, BunVersion, name)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) != "bun" || f.FileInfo().IsDir() {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return io.ReadAll(io.LimitReader(r, 512<<20))
	}
	return nil, fmt.Errorf("no bun in %s", name)
}

func download(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, bunDownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("not within %v", bunDownloadTimeout)
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 256<<20))
}
