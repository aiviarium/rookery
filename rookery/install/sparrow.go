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

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/release"
)

// The hub is a plain sparrow hub, the program of the Sparrow release whose
// Go module this Rookery is built with: the one source of the version, so
// the hub and Rookery's own Sparrow code always match.
const (
	SparrowPath = "/usr/lib/rookery/sparrow"
	sparrowRepo = "aiviarium/sparrow"
	sparrowMod  = "github.com/aiviarium/sparrow/go"
)

// SparrowTag is the release tag of the Sparrow this program is built with,
// such as v0.5.0; "" in a build without module information.
func SparrowTag() string {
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
// SHA256SUMS (and its signature). It does nothing when the program there
// is already the same.
func (i *Installer) sparrowStep(ctx context.Context) (string, error) {
	if i.a.Sparrow != "" {
		bin, err := os.ReadFile(i.a.Sparrow)
		if err != nil {
			return "", err
		}
		if cur, err := os.ReadFile(SparrowPath); err == nil && bytes.Equal(cur, bin) {
			return "up to date", nil
		}
		return "installed from " + i.a.Sparrow, i.writeSparrow(bin)
	}
	tag := SparrowTag()
	if tag == "" {
		return "", fmt.Errorf("this rookery names no Sparrow release (a build with a replaced or pseudo-version Sparrow); install %s by hand", SparrowPath)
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
	if cur, err := os.ReadFile(SparrowPath); err == nil {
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
	return "installed " + tag, i.writeSparrow(bin)
}

func (i *Installer) writeSparrow(bin []byte) error {
	if err := os.MkdirAll(filepath.Dir(SparrowPath), 0o755); err != nil {
		return err
	}
	if err := config.WriteFile(SparrowPath, bin, 0o755); err != nil {
		return err
	}
	i.unitsChanged = true
	return nil
}
