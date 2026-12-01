//go:build linux

package hostd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The program rookeryd's terminal cores run is rookeryd's: it lives in
// HCDir, root's and readable by every account, never on an account's PATH,
// so no account can change what the others' cores run. rookeryd installs it
// from herdr's releases when it is missing and updates it with `hc update`
// once a day and when the hub asks, to the latest release or at least the
// version the hub last asked for.
const (
	HCDir         = "/var/lib/rookery-hc"
	HCReleases    = "https://releases.herdr.dev"
	HCUpdateEvery = 24 * time.Hour
	hcMaxDownload = 128 << 20
)

// hcState is what rookeryd keeps about the program, in hc.json in its
// state.
type hcState struct {
	Minimum   string    `json:"minimum,omitempty"`
	CheckedAt time.Time `json:"checkedAt,omitzero"`
	Problem   string    `json:"problem,omitempty"`
	// Roles are the accounts rookeryd started cores for, whose terminals
	// it lists after a restart.
	Roles []string `json:"roles,omitempty"`
}

type hcProgramState struct {
	mu      sync.Mutex // installs and updates
	smu     sync.Mutex
	st      hcState
	loaded  bool
	lingers sync.Map
}

// hcManaged reports whether rookeryd installs and updates the program:
// on a host, unless tests name one; in single mode only with a releases
// address of the test's.
func (d *Daemon) hcManaged() bool {
	return d.o.HC == "" && (!d.layout.Single || d.o.HCReleases != "")
}

// hcPath is the program the cores run.
func (d *Daemon) hcPath() string {
	switch {
	case d.o.HC != "":
		return d.o.HC
	case d.layout.Single:
		return filepath.Join(d.layout.State, "hc", "hc")
	}
	return filepath.Join(HCDir, "hc")
}

func (d *Daemon) hcReleases() string {
	if d.o.HCReleases != "" {
		return strings.TrimRight(d.o.HCReleases, "/")
	}
	return HCReleases
}

func (d *Daemon) hcStateFile() string { return filepath.Join(d.layout.State, "hc.json") }

func (d *Daemon) hcState() hcState {
	p := &d.hcp
	p.smu.Lock()
	defer p.smu.Unlock()
	if !p.loaded {
		p.loaded = true
		if b, err := os.ReadFile(d.hcStateFile()); err == nil {
			_ = json.Unmarshal(b, &p.st)
		}
	}
	return p.st
}

func (d *Daemon) setHCState(f func(*hcState)) {
	_ = d.hcState()
	p := &d.hcp
	p.smu.Lock()
	defer p.smu.Unlock()
	f(&p.st)
	b, _ := json.MarshalIndent(p.st, "", "  ")
	tmp := d.hcStateFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, d.hcStateFile())
	}
}

// hcProgram is the program, installed first when rookeryd manages it.
func (d *Daemon) hcProgram() (string, error) {
	p := d.hcPath()
	if isExecutable(p) {
		return p, nil
	}
	if !d.hcManaged() {
		return "", fmt.Errorf("%w: the terminal core (hc) is not at %s", errUnavailable, p)
	}
	d.hcp.mu.Lock()
	defer d.hcp.mu.Unlock()
	if isExecutable(p) {
		return p, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := d.installHC(ctx, p); err != nil {
		d.setHCState(func(s *hcState) { s.Problem = err.Error() })
		return "", fmt.Errorf("%w: installing the terminal core: %v", errUnavailable, err)
	}
	d.setHCState(func(s *hcState) { s.Problem = "" })
	return p, nil
}

func isExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// hcTarget is herdr's name for this system.
func hcTarget() string {
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	}
	return "linux-" + arch
}

// installHC downloads the latest release for this system, checks its
// SHA-256 against the release's manifest and puts its program at p.
func (d *Daemon) installHC(ctx context.Context, p string) error {
	base := d.hcReleases()
	var man struct {
		Version string `json:"version"`
		Targets map[string]struct {
			URL    string `json:"url"`
			SHA256 string `json:"sha256"`
		} `json:"targets"`
	}
	b, err := httpGet(ctx, base+"/core/latest.json", 1<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &man); err != nil {
		return fmt.Errorf("the release manifest: %w", err)
	}
	t, ok := man.Targets[hcTarget()]
	if !ok || t.URL == "" {
		return fmt.Errorf("release %s has no build for %s", man.Version, hcTarget())
	}
	if !strings.HasPrefix(t.URL, base+"/") {
		return fmt.Errorf("release %s points outside %s", man.Version, base)
	}
	if min := d.hcState().Minimum; min != "" && versionLess(man.Version, min) {
		return fmt.Errorf("the latest release, %s, is older than %s, the least the hub asked for", man.Version, min)
	}
	tgz, err := httpGet(ctx, t.URL, hcMaxDownload)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(tgz)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), t.SHA256) {
		return fmt.Errorf("the download of release %s does not match its SHA-256", man.Version)
	}
	prog, err := programIn(tgz)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o755)
	tmp := filepath.Join(dir, ".hc.new")
	if err := os.WriteFile(tmp, prog, 0o755); err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, tmp, "--version").CombinedOutput(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("release %s does not run here: %v: %s", man.Version, err, bytes.TrimSpace(out))
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	d.log.Info("installed the terminal core", "version", man.Version, "path", p)
	return nil
}

func httpGet(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, limit)
	}
	return b, nil
}

// programIn finds herdr-core in a release's archive.
func programIn(tgz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the release's archive holds no herdr-core")
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && (filepath.Base(h.Name) == "herdr-core" || filepath.Base(h.Name) == "hc") {
			return io.ReadAll(io.LimitReader(tr, hcMaxDownload))
		}
	}
}

// updateHC runs `hc update` on the program, as root, to the latest release
// or at least atLeast, then restarts the other accounts' cores on it. The
// terminals keep running.
func (d *Daemon) updateHC(ctx context.Context, atLeast string) error {
	if !d.hcManaged() {
		return fmt.Errorf("%w: rookeryd does not manage the terminal core here", errPrecondition)
	}
	if atLeast != "" {
		if !validVersion(atLeast) {
			return fmt.Errorf("%w: a version is like 0.1.22, not %q", errInvalid, atLeast)
		}
		d.setHCState(func(s *hcState) { s.Minimum = atLeast })
	}
	prog, err := d.hcProgram()
	if err != nil {
		return err
	}
	d.hcp.mu.Lock()
	defer d.hcp.mu.Unlock()
	before := hcVersion(ctx, prog)
	argv := []string{prog, "update", "--json"}
	if min := d.hcState().Minimum; atLeast != "" || (min != "" && versionLess(before, min)) {
		argv = append(argv, "--version", d.hcState().Minimum)
	}
	root, err := d.resolve("root")
	if err != nil {
		return err
	}
	env := map[string]string{"HC_SESSION": hcSession("root"), "HERDR_RELEASES_URL": d.hcReleases()}
	for k, v := range d.o.HCEnv {
		env[k] = v
	}
	cmd, err := d.command(root, "root", argv, root.Home, env)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := runCtx(cctx, cmd); err != nil {
		msg := fmt.Sprintf("hc update: %v: %s", err, strings.TrimSpace(out.String()))
		d.setHCState(func(s *hcState) { s.CheckedAt, s.Problem = d.o.Now(), msg })
		return fmt.Errorf("%w: %s", errUnavailable, msg)
	}
	after := hcVersion(ctx, prog)
	d.setHCState(func(s *hcState) { s.CheckedAt, s.Problem = d.o.Now(), "" })
	if after != before {
		d.log.Info("updated the terminal core", "from", before, "to", after)
		d.terms.restartCores(ctx)
	}
	return nil
}

func runCtx(ctx context.Context, cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return ctx.Err()
	}
}

// hcVersion asks the program its version, such as 0.1.22.
func hcVersion(ctx context.Context, prog string) string {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, prog, "--version").Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return ""
	}
	return strings.TrimPrefix(f[len(f)-1], "v")
}

func validVersion(v string) bool {
	p := strings.Split(v, ".")
	if len(p) != 3 {
		return false
	}
	for _, x := range p {
		if _, err := strconv.ParseUint(x, 10, 32); err != nil {
			return false
		}
	}
	return true
}

// versionLess compares versions like 0.1.22; one that does not read as
// one is older than any.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var x, y uint64
		if i < len(pa) {
			x, _ = strconv.ParseUint(strings.SplitN(pa[i], "-", 2)[0], 10, 64)
		}
		if i < len(pb) {
			y, _ = strconv.ParseUint(strings.SplitN(pb[i], "-", 2)[0], 10, 64)
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// keepHCUpdated updates the program once a day, when rookeryd manages it
// and it is installed.
func (d *Daemon) keepHCUpdated(ctx context.Context) {
	if !d.hcManaged() {
		return
	}
	every := d.o.HCUpdateEvery
	if every == 0 {
		every = HCUpdateEvery
	}
	if every < 0 {
		return
	}
	first := time.Minute
	if last := d.hcState().CheckedAt; !last.IsZero() {
		first = max(time.Until(last.Add(every)), time.Minute)
	}
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if isExecutable(d.hcPath()) {
			if err := d.updateHC(ctx, ""); err != nil {
				d.log.Warn("updating the terminal core failed", "err", err)
			}
		}
		t.Reset(every)
	}
}

// ensureLinger has systemd keep a user manager for the account, which the
// core runs under so that it outlives rookeryd and logins.
func (d *Daemon) ensureLinger(a *Account) {
	if _, done := d.hcp.lingers.LoadOrStore(a.Name, true); done {
		return
	}
	run := filepath.Join("/run/user", strconv.FormatUint(uint64(a.UID), 10))
	bus := filepath.Join(run, "bus")
	if _, err := os.Stat(filepath.Join("/var/lib/systemd/linger", a.Name)); err == nil {
		waitFor(bus)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "loginctl", "enable-linger", a.Name).CombinedOutput(); err != nil {
		d.log.Warn("could not keep a user manager for the terminal core; its terminals end with rookeryd", "account", a.Name, "err", err, "out", strings.TrimSpace(string(out)))
		return
	}
	waitFor(bus)
}

// waitFor waits up to 10 s for a path to exist: the user manager's bus,
// without which hc runs its core as rookeryd's child, so it ends with it.
func waitFor(p string) {
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(p); err == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// HCTarget is herdr's name for this system's builds, such as linux-x86_64.
func HCTarget() string { return hcTarget() }
