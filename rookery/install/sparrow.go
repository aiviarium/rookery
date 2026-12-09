package install

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/release"
)

// The hub is a plain sparrow hub, the program of the Sparrow release whose
// Go module this Rookery is built with: the one source of the version, so
// the hub and Rookery's own Sparrow code always match.
const (
	SparrowPath = "/usr/lib/rookery/sparrow"
	sparrowMod  = "github.com/aiviarium/sparrow/go"
	// sparrowRepo is the GitHub repository Sparrow's releases are published from.
	sparrowRepo = "aiviarium/sparrow"
)

// sparrowTag is the release tag of the Sparrow this program ships with, set
// by the release build (-ldflags "-X ...install.sparrowTag=v0.6.0"): go.mod
// requires Sparrow's module at v0.0.0 and the build uses a checkout of it.
var sparrowTag string

// SparrowTag is the release tag of the Sparrow this program is built with,
// such as v0.5.0; "" in a build that names none.
func SparrowTag() string {
	if sparrowTag != "" {
		return sparrowTag
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, d := range bi.Deps {
		if d.Path == sparrowMod {
			if d.Replace != nil {
				d = d.Replace
			}
			if release.ValidTag(d.Version) {
				return d.Version
			}
		}
	}
	return ""
}

// sparrowStep installs the sparrow program of SparrowTag as SparrowPath:
// from --sparrow, or else downloaded and checked against the release's
// SHA256SUMS. It does nothing when the program there is already the same.
func (i *Installer) sparrowStep(ctx context.Context) (string, error) {
	detail, err := installSparrow(ctx, SparrowPath, i.a.Sparrow)
	if err == nil && strings.HasPrefix(detail, "installed") {
		i.unitsChanged = true
	}
	return detail, err
}

// installSparrow installs the sparrow program of SparrowTag at path: from
// the file from, or else downloaded and checked against the release's
// SHA256SUMS. It does nothing when the program there is already the same,
// and says which it did.
func installSparrow(ctx context.Context, path, from string) (string, error) {
	if from != "" {
		bin, err := os.ReadFile(from)
		if err != nil {
			return "", err
		}
		if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, bin) {
			return "up to date", nil
		}
		return "installed from " + from, writeSparrow(path, bin)
	}
	tag := SparrowTag()
	if tag == "" {
		return "", fmt.Errorf("%w; install %s by hand", errNoSparrowTag, path)
	}
	name := "sparrow-linux-" + runtime.GOARCH
	src := release.Source{Repo: sparrowRepo}
	sums, err := src.Sums(ctx, tag)
	if err != nil {
		return "", fmt.Errorf("the Sparrow release %s: %w", tag, err)
	}
	want, ok := sums[name]
	if !ok {
		return "", fmt.Errorf("the Sparrow release %s has no %s", tag, name)
	}
	if cur, err := os.ReadFile(path); err == nil {
		if sum := sha256.Sum256(cur); bytes.Equal(sum[:], want) {
			return "up to date (" + tag + ")", nil
		}
	}
	r, err := src.Open(ctx, tag, name)
	if err != nil {
		return "", fmt.Errorf("downloading Sparrow %s: %w", tag, err)
	}
	defer r.Close()
	bin, err := io.ReadAll(io.LimitReader(r, release.MaxProgram))
	if err != nil {
		return "", fmt.Errorf("downloading Sparrow %s: %w", tag, err)
	}
	if sum := sha256.Sum256(bin); !bytes.Equal(sum[:], want) {
		return "", fmt.Errorf("the %s of the Sparrow release %s does not match its SHA256SUMS", name, tag)
	}
	return "installed " + tag, writeSparrow(path, bin)
}

func writeSparrow(path string, bin []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return config.WriteFile(path, bin, 0o755)
}
