package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// uploadWait is how long uploading a backup may take.
const uploadWait = 10 * time.Minute

func runServerBackup(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server backup")
	out := fs.String("out", "", "the file to write the backup to (a .tar.gz); it must not exist (default: the server's backups folder, with --local)")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	docker := fs.String("docker", "", "back up the Docker project in this folder, inside its serve service, and copy the archive out")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *docker != "" {
		if err := install.DockerBackup(ctx, install.Exec{}, *docker, *out); err != nil {
			return err
		}
		if *out == "" {
			fmt.Fprintf(e.Stdout, "wrote a backup in %s\n", *docker)
		} else {
			fmt.Fprintf(e.Stdout, "wrote %s\n", *out)
		}
		fmt.Fprintln(e.Stderr, "It holds secrets: keep it as safely as the server itself.")
		return nil
	}
	if *out != "" {
		if _, err := os.Lstat(*out); err == nil {
			return fmt.Errorf("%s exists: a backup is never written over a file; name another", *out)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if !*local {
		return usagef("rookery server backup --out FILE, or --local to keep it in the server's backups folder")
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, serverFacet, *local)
	if err != nil {
		return err
	}
	cc, err := n.Open(ctx, serverFacet, "Server.backup", nil, nil)
	if err != nil {
		return callError("back up the server", err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		return callError("back up the server", err)
	}
	f, err := t.Fields("ServerBackup", res)
	if err != nil {
		return err
	}
	tok, ok := f["data"].(value.Token)
	if !ok {
		return errors.New("the server sent no byte stream")
	}
	sum, _ := f["sha256"].([]byte)
	size, _ := f["size"].(uint64)
	target, own := *out, func(string) error { return nil }
	if target == "" {
		c, err := config.ReadServer(config.ServerFile)
		if err != nil {
			return fmt.Errorf("finding the server's backups folder: %w", err)
		}
		dir := config.BackupsDir(c.DataDir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		target = filepath.Join(dir, sval.String(f, "name"))
		// Root's backup there is the rookery account's too, as the folder
		// is, so that rookery serve lists, sends and restores it.
		if os.Geteuid() == 0 {
			own = config.GiveToAccount
			if err := own(dir); err != nil {
				return err
			}
		}
	}
	if _, err := receive(cc.Reader(uint64(tok)), size, sum, target, own); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "wrote %s (%s, %d bytes, SHA-256 %s)\n", target, sval.String(f, "name"), size, hex.EncodeToString(sum))
	fmt.Fprintln(e.Stderr, "It holds secrets: keep it as safely as the server itself.")
	return nil
}

// receive writes the size bytes of a backup from r to target, through a
// part file beside it that becomes target only once every byte arrived and,
// when sum is given, their SHA-256 is sum: a cut stream leaves nothing, and
// a file there already is never written over. own gives the part file its
// owner first. It answers the bytes' SHA-256.
func receive(r io.Reader, size uint64, sum []byte, target string, own func(string) error) ([]byte, error) {
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(filepath.Dir(target), "."+hex.EncodeToString(rnd[:])+".part")
	w, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	// One byte more than promised, so a longer stream shows.
	got, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r, int64(size)+1))
	if err == nil {
		err = w.Sync()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("receiving the backup: %w", err)
	}
	if uint64(got) != size || sum != nil && !bytes.Equal(h.Sum(nil), sum) {
		return nil, fmt.Errorf("the backup received (%d bytes, SHA-256 %x) is not the one the server named (%d bytes, %x); nothing was written", got, h.Sum(nil)[:6], size, sum[:min(6, len(sum))])
	}
	if err := own(tmp); err != nil {
		return nil, err
	}
	// A link, not a rename: it fails when the file appeared meanwhile.
	if err := os.Link(tmp, target); errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("%s exists, and a backup is never written over: one was taken the same second, so take this one again", target)
	} else if err != nil {
		return nil, fmt.Errorf("writing %s: %w", target, err)
	}
	return h.Sum(nil), nil
}

// runServerBackupDownload writes a backup from the server's backups folder
// to a local file.
func runServerBackupDownload(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server backup download")
	out := fs.String("out", "", "the file to write it to; it must not exist (default: the backup's name, in this folder)")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	pos, err := leading(fs, args, 1, "server backup download NAME [--out FILE] [--local]")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: rookery server backup download NAME [--out FILE] [--local]")
	}
	name := pos[0]
	if !backup.Valid(name) {
		return usagef("%s is not a backup's name: a backup is rookery-backup-<UTC time>.tar.gz", name)
	}
	target := *out
	if target == "" {
		target = name
	}
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("%s exists: a backup is never written over a file; name another", target)
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, serverFacet, *local)
	if err != nil {
		return err
	}
	in, err := t.Struct("DownloadBackupInput", map[string]any{"name": name})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, uploadWait)
	defer cancel()
	cc, err := n.Open(ctx, serverFacet, "Server.downloadBackup", in, nil)
	if err != nil {
		return callError("download the backup", err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		return callError("download the backup", err)
	}
	f, err := t.Fields("BackupData", res)
	if err != nil {
		return err
	}
	tok, ok := f["data"].(value.Token)
	b, _ := f["backup"].(value.Struct)
	if !ok || b == nil {
		return errors.New("the server sent no byte stream")
	}
	bf, err := t.Fields("Backup", b)
	if err != nil {
		return err
	}
	size := sval.Uint(bf, "size")
	sum, err := receive(cc.Reader(uint64(tok)), size, nil, target, func(string) error { return nil })
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "wrote %s (%s, %d bytes, SHA-256 %s)\n", target, name, size, hex.EncodeToString(sum))
	fmt.Fprintln(e.Stderr, "It holds secrets: keep it as safely as the server itself.")
	return nil
}

// runServerBackupUpload keeps a local archive in the server's backups
// folder, so it can be restored there.
func runServerBackupUpload(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server backup upload")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	pos, err := leading(fs, args, 1, "server backup upload FILE [--local]")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: rookery server backup upload FILE [--local]")
	}
	name := filepath.Base(pos[0])
	if !backup.Valid(name) {
		return usagef("%s is not a backup's name: a backup is rookery-backup-<UTC time>.tar.gz", name)
	}
	f, err := os.Open(pos[0])
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", pos[0])
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, serverFacet, *local)
	if err != nil {
		return err
	}
	in, err := t.Struct("BackupPut", map[string]any{"name": name, "size": uint64(st.Size()), "data": value.Token(1)})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, uploadWait)
	defer cancel()
	h := sha256.New()
	cc, err := n.Open(ctx, serverFacet, "Server.uploadBackup", in, nil)
	if err != nil {
		return callError("upload the backup", err)
	}
	w := cc.Writer(ctx, 1)
	if _, err := io.Copy(w, io.TeeReader(f, h)); err != nil {
		return fmt.Errorf("sending %s: %w", pos[0], err)
	}
	if err := w.Close(); err != nil {
		return err
	}
	res, err := cc.Response(ctx)
	if err != nil {
		return callError("upload the backup", err)
	}
	b, err := t.Fields("Backup", res)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "kept %s (%s, SHA-256 %s)\n", sval.String(b, "name"), size(sval.Uint(b, "size")), hex.EncodeToString(h.Sum(nil)))
	return nil
}

// runServerBackupList lists the backups in the server's backups folder.
func runServerBackupList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server backup list")
	asJSON := fs.Bool("json", false, "print JSON")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	if err := parse(fs, args); err != nil {
		return err
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, serverFacet, *local)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, serverFacet, "Server.backups", nil)
	if err != nil {
		return callError("list the backups", err)
	}
	list := plainList(t, "Backup", res)
	if *asJSON {
		return printJSON(e.Stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(e.Stdout, "no backups")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSIZE\tCREATED")
	for _, b := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", str(b["name"]), size(sval.Uint(b, "size")), whenOf(b["createdAt"]))
	}
	return tw.Flush()
}
