//go:build linux

package hostd

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/release"
)

// Updating rookeryd (Host.updateRookeryd). rookeryd fetches the server's
// program from rookery.release, checks it and puts it in place of its own,
// then restarts through systemd.
//
// Why the program can be trusted: rookeryd reaches the hub only over TLS
// to the certificate pinned in host.json, and the hub hands a call on
// rookery.release only to node rookery, the one node whose facets may be
// named rookery.* (core 10.2), which links with its own credential. So
// what comes back is what rookery serve chose to offer, no less than an
// apply's bundle is, and an apply already runs anything as root. The
// SHA-256 rookery serve names in Release.current is checked against the
// bytes before anything is replaced, which catches a stream cut short or
// a program that changed on the server while it was read; and the new
// program must run (`rookery version`) before it replaces the old one.

// ReleaseFacet is node rookery's facet that offers its program.
const ReleaseFacet = "rookery.release"

// UpdateTimeout bounds fetching and checking the program.
const UpdateTimeout = 10 * time.Minute

// RestartUnit is the unit systemd restarts after an update.
const RestartUnit = "rookeryd.service"

// selfState is the build that runs and whether an update is under way.
type selfState struct {
	once  sync.Once
	build []byte
	err   error

	mu      sync.Mutex
	running bool
}

// program is the file rookeryd runs from, which an update replaces: the
// executable with its links resolved, or Options.Program.
func (d *Daemon) program() (string, error) {
	if d.o.Program != "" {
		return d.o.Program, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// build is the SHA-256 of the program as it was when rookeryd started,
// read once.
func (d *Daemon) build() ([]byte, error) {
	d.self.once.Do(func() {
		p, err := d.program()
		if err != nil {
			d.self.err = err
			return
		}
		d.self.build, d.self.err = fileSHA256(p)
	})
	return d.self.build, d.self.err
}

func fileSHA256(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// restart has systemd restart rookeryd, without waiting for it: the
// restart stops this process.
func (d *Daemon) restart() error {
	if d.o.Restart != nil {
		return d.o.Restart()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "--no-block", "restart", RestartUnit).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl restart %s: %v: %s", RestartUnit, err, bytes.TrimSpace(out))
	}
	return nil
}

func (d *Daemon) updateRookeryd(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "RookerydUpdate")
	if err != nil {
		return nil, err
	}
	force, _ := f["force"].(bool)
	r, err := d.SelfUpdate(ctx, force)
	if err != nil {
		return nil, err
	}
	return d.t.MustStruct("RookerydUpdated", map[string]any{"from": r.From, "to": r.To, "version": r.Version, "updated": r.Updated}), nil
}

// SelfUpdated is how an update went.
type SelfUpdated struct {
	From, To []byte
	Version  string
	Updated  bool
}

// SelfUpdate replaces rookeryd's program with the server's build for this
// system, unless that is the build that runs (and not forced), and has
// systemd restart rookeryd a moment later, so the answer gets out first.
func (d *Daemon) SelfUpdate(ctx context.Context, force bool) (SelfUpdated, error) {
	var out SelfUpdated
	if d.layout.Single && d.o.Program == "" {
		return out, fmt.Errorf("%w: this rookeryd runs in single mode; only a rookeryd under systemd updates itself", errPrecondition)
	}
	d.self.mu.Lock()
	if d.self.running {
		d.self.mu.Unlock()
		return out, fmt.Errorf("%w: an update of rookeryd is under way", errPrecondition)
	}
	d.self.running = true
	d.self.mu.Unlock()
	updated := false
	defer func() {
		if !updated {
			d.self.mu.Lock()
			d.self.running = false
			d.self.mu.Unlock()
		}
	}()
	own, err := d.build()
	if err != nil {
		return out, fmt.Errorf("the program rookeryd runs: %w", err)
	}
	out.From, out.To, out.Version = own, own, d.o.Version
	ctx, cancel := context.WithTimeout(ctx, UpdateTimeout)
	defer cancel()
	t, n, err := d.releaseFacet()
	if err != nil {
		return out, err
	}
	cctx, ccancel := context.WithTimeout(ctx, 30*time.Second)
	rel, err := n.Call(cctx, ReleaseFacet, "Release.current", nil)
	ccancel()
	if err != nil {
		return out, fmt.Errorf("%w: %s refused Release.current: %v", errUnavailable, ReleaseFacet, err)
	}
	rf, err := t.Fields("Release", rel)
	if err != nil {
		return out, err
	}
	var want map[string]any
	for _, b := range sval.List(rf, "builds") {
		bf, _ := t.Fields("Build", b)
		if sval.String(bf, "os") == runtime.GOOS && sval.String(bf, "arch") == runtime.GOARCH {
			want = bf
		}
	}
	if want == nil {
		return out, fmt.Errorf("%w: the server holds no rookery for %[2]s/%[3]s; put one on the server as %[4]s/rookery-%[2]s-%[3]s", errPrecondition, runtime.GOOS, runtime.GOARCH, release.Dir)
	}
	sum, _ := want["sha256"].([]byte)
	if !force && bytes.Equal(sum, own) {
		return out, nil
	}
	prog, err := d.program()
	if err != nil {
		return out, err
	}
	tmp, err := fetchProgram(ctx, t, n, filepath.Dir(prog), sum, sval.Uint(want, "size"))
	if err != nil {
		return out, err
	}
	defer os.Remove(tmp)
	version, err := checkProgram(ctx, tmp)
	if err != nil {
		return out, fmt.Errorf("%w: the server's rookery does not run here: %v", errPrecondition, err)
	}
	if err := os.Rename(tmp, prog); err != nil {
		return out, fmt.Errorf("replacing %s: %w", prog, err)
	}
	if dir, err := os.Open(filepath.Dir(prog)); err == nil {
		_ = dir.Sync()
		dir.Close()
	}
	updated = true
	out.To, out.Version, out.Updated = sum, version, true
	if version == "" {
		out.Version = sval.String(rf, "version")
	}
	d.log.Info("rookeryd is replaced; restarting", "from", hex.EncodeToString(own[:6]), "to", hex.EncodeToString(sum[:6]), "version", out.Version)
	delay := time.Second
	if d.o.RestartDelay > 0 {
		delay = d.o.RestartDelay
	}
	time.AfterFunc(delay, func() {
		if err := d.restart(); err != nil {
			d.log.Error("cannot restart rookeryd after its update; it runs the old program until it restarts", "err", err)
		}
	})
	return out, nil
}

func (d *Daemon) releaseFacet() (*sval.Types, *node.Node, error) {
	d.mu.Lock()
	n := d.hub
	d.mu.Unlock()
	if n == nil || n.Session() == nil {
		return nil, nil, fmt.Errorf("%w: the host is not linked to the hub", errUnavailable)
	}
	f := n.Session().PeerFacet(ReleaseFacet)
	if f == nil {
		return nil, nil, fmt.Errorf("%w: the hub lists no %s for this host: the server is older than rookeryd, or grants the host none", errUnavailable, ReleaseFacet)
	}
	return sval.New(f), n, nil
}

// fetchProgram downloads the program into a new file in dir and checks
// its size and SHA-256; it answers the file's path.
func fetchProgram(ctx context.Context, t *sval.Types, n *node.Node, dir string, sum []byte, size uint64) (string, error) {
	in, err := t.Struct("DownloadRequest", map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH})
	if err != nil {
		return "", err
	}
	cc, err := n.Open(ctx, ReleaseFacet, "Release.download", in, nil)
	if err != nil {
		return "", fmt.Errorf("%w: Release.download: %v", errUnavailable, err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: Release.download: %v", errUnavailable, err)
	}
	df, err := t.Fields("Download", res)
	if err != nil {
		return "", err
	}
	bf, _ := t.Fields("Build", df["build"])
	if got, _ := bf["sha256"].([]byte); !bytes.Equal(got, sum) {
		return "", fmt.Errorf("%w: the server's program changed while it was fetched; update again", errAborted)
	}
	tok, ok := df["data"].(value.Token)
	if !ok {
		return "", fmt.Errorf("%w: Release.download sent no byte stream", errUnavailable)
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(dir, ".rookery.new."+hex.EncodeToString(rnd[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return "", err
	}
	ok = false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	h := sha256.New()
	// One byte more than promised, so a longer stream shows.
	n64, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(cc.Reader(uint64(tok)), int64(size)+1))
	if err != nil {
		return "", fmt.Errorf("%w: fetching the program: %v", errUnavailable, err)
	}
	if uint64(n64) != size || !bytes.Equal(h.Sum(nil), sum) {
		return "", fmt.Errorf("%w: the program fetched (%d bytes, SHA-256 %x) is not the one the server named (%d bytes, %x); nothing was replaced", errDataLoss, n64, h.Sum(nil)[:6], size, sum[:min(6, len(sum))])
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Chmod(0o755); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	ok = true
	return tmp, nil
}

// checkProgram runs a new program's version command, which shows it runs
// on this system, and answers what it prints. A fork elsewhere in this
// process can hold the just-written file open for a moment (ETXTBSY,
// golang/go#22315), so a busy file is tried again.
func checkProgram(ctx context.Context, p string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var out []byte
	var err error
	for try := 0; ; try++ {
		out, err = exec.CommandContext(ctx, p, "version").Output()
		if !errors.Is(err, syscall.ETXTBSY) || try == 20 {
			break
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(50 * time.Millisecond):
		}
	}
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(bytes.TrimSpace(out)), "rookery "), nil
}
