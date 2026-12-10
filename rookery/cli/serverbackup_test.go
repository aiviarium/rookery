package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

func TestServerBackupWritesAFile(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.StateDir = filepath.Join(dir, "serve")
		o.Backup = &facet.Backup{ServerFile: file("server.json", "{}"), SecretKeyFile: file("seal.key", "k"), BootstrapFile: file("boot", "b"), HubKeyFile: file("hub.key", "h")}
	})
	out := filepath.Join(t.TempDir(), "backup.tar.gz")
	code, stdout, stderr := run(t, e, "server", "backup", "--out", out)
	if code != 0 || !strings.Contains(stdout, "wrote "+out) || strings.Contains(stderr, "offline CA") {
		t.Fatalf("%d\n%s\n%s", code, stdout, stderr)
	}
	fi, err := os.Stat(out)
	if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() == 0 {
		t.Fatalf("the file: %v %v", fi, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(out), ".backup*")); len(left) > 0 {
		t.Fatalf("left over: %v", left)
	}
	// It is never written over a file.
	before, _ := os.ReadFile(out)
	if code, _, stderr = run(t, e, "server", "backup", "--out", out); code == 0 || !strings.Contains(stderr, "exists") {
		t.Fatalf("again: %d %s", code, stderr)
	}
	if after, _ := os.ReadFile(out); string(after) != string(before) {
		t.Fatal("the existing file was changed")
	}
	if code, _, _ = run(t, e, "server", "backup"); code != 2 {
		t.Fatalf("without --out: %d", code)
	}
}

func TestServerBackupRefusedForMembers(t *testing.T) {
	_, e := hubEnv(t, testenv.MemberToken)
	out := filepath.Join(t.TempDir(), "backup.tar.gz")
	if code, _, _ := run(t, e, "server", "backup", "--out", out); code == 0 {
		t.Fatal("a member made a backup")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("a file was written")
	}
}

// A local archive is uploaded and kept, the folder lists it, and it comes
// back down.
func TestServerBackupUploadListAndDownload(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Backup = &facet.Backup{BackupsDir: backups}
	})
	const name = "rookery-backup-20260101T000000Z.tar.gz"
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, e, "server", "backup", "upload", file)
	if code != 0 || !strings.Contains(out, "kept "+name) {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if b, err := os.ReadFile(filepath.Join(backups, name)); err != nil || string(b) != "archive" {
		t.Fatalf("the kept backup: %q, %v", b, err)
	}
	// A name that is not a backup's is refused before it is sent.
	other := filepath.Join(t.TempDir(), "not-a-backup.tar.gz")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = run(t, e, "server", "backup", "upload", other); code != 2 || !strings.Contains(errOut, "not a backup's name") {
		t.Fatalf("another name: %d %s", code, errOut)
	}

	code, out, errOut = run(t, e, "server", "backup", "list", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	var list []struct {
		Name string `json:"name"`
		Size uint64 `json:"size"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 1 || list[0].Name != name || list[0].Size != 7 {
		t.Fatalf("list: %v, %s", err, out)
	}
	code, out, _ = run(t, e, "server", "backup", "list")
	if code != 0 || !strings.Contains(out, name) || !strings.Contains(out, "CREATED") {
		t.Fatalf("text: %d %s", code, out)
	}

	down := filepath.Join(t.TempDir(), "down.tar.gz")
	if code, out, errOut = run(t, e, "server", "backup", "download", name, "--out", down); code != 0 || !strings.Contains(out, "wrote "+down) {
		t.Fatalf("download: %d %s %s", code, out, errOut)
	}
	if b, err := os.ReadFile(down); err != nil || string(b) != "archive" {
		t.Fatalf("the downloaded backup: %q, %v", b, err)
	}
	// It is never written over a file.
	if code, _, errOut = run(t, e, "server", "backup", "download", name, "--out", down); code == 0 || !strings.Contains(errOut, "exists") {
		t.Fatalf("a download over a file: %d %s", code, errOut)
	}
	// A backup that is not there is named so, without Sparrow's protocol
	// prefix (rookery.topology.clean_cli_messages).
	const missing = "rookery-backup-20260202T000000Z.tar.gz"
	if code, _, errOut = run(t, e, "server", "backup", "download", missing, "--out", filepath.Join(t.TempDir(), missing)); code == 0 ||
		!strings.Contains(errOut, `there is no backup "`+missing+`"`) || strings.Contains(errOut, "sparrow: ") {
		t.Fatalf("a download of no backup: %d %q", code, errOut)
	}
}

// A restore here is asked for through the hub with this machine's address
// kept, forced with --force, and the command follows it until the server
// is back.
func TestServerRestoreHereThroughTheHub(t *testing.T) {
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	if err := os.MkdirAll(l.RequestDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.UnitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.UnitDir, install.UpgradePath), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const name = "rookery-backup-20260101T000000Z.tar.gz"
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backups", name), []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan upgrade.Request, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		ch := upgrade.Channel{L: l}
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(l.RequestDir, install.UpgradeRequestFile)); err != nil {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			req, err := ch.Take()
			if err != nil {
				continue
			}
			requests <- req
			b, _ := json.Marshal(upgrade.State{ID: req.ID, State: upgrade.Done, From: "test", To: "backup " + req.Backup,
				Job: req.Job, Message: "restored " + req.Backup})
			_ = os.MkdirAll(l.Dir, 0o755)
			_ = os.WriteFile(filepath.Join(l.Dir, "status.json"), b, 0o644)
		}
	}()
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll = 2 * time.Second })
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Backup = &facet.Backup{BackupsDir: filepath.Join(dir, "backups")}
		ch := upgrade.Channel{L: l}
		o.Upgrade = &ch
	})
	code, _, errOut := run(t, e, "server", "restore-here", name, "--force", "--no-follow")
	if code != 0 || !strings.Contains(errOut, "done: restored "+name) {
		t.Fatalf("%d\n%s", code, errOut)
	}
	select {
	case req := <-requests:
		if req.Action != upgrade.ActionRestore || req.Backup != name || !req.KeepAddress || !req.Force {
			t.Fatalf("the request: %+v", req)
		}
	default:
		t.Fatal("no restore was asked for")
	}
}

// A restore whose job stream was cut, as the server stopped, is not over:
// the server's status gets time to name the job before the cut is the
// answer.
func TestRestoreWaitsAfterACutStream(t *testing.T) {
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	for _, d := range []string{l.RequestDir, l.UnitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(l.UnitDir, install.UpgradePath), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll = 2 * time.Second })
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		ch := upgrade.Channel{L: l}
		o.Upgrade = &ch
	})
	const job = "0123456789abcdef0123456789abcdef"
	go func() {
		time.Sleep(100 * time.Millisecond)
		b, _ := json.Marshal(upgrade.State{ID: "u1", State: upgrade.Done, From: "test", To: "backup", Job: job, Message: "restored"})
		_ = os.WriteFile(filepath.Join(l.Dir, "status.json"), b, 0o644)
	}()
	e.Stderr = io.Discard
	if err := waitRestoreHere(context.Background(), e, job, errCut{errors.New("the stream ended")}); err != nil {
		t.Fatal(err)
	}
}
