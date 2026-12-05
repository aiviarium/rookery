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
	"os"
	"path/filepath"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

func runServerBackup(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server backup")
	out := fs.String("out", "", "the file to write the backup to (a .tar.gz); it must not exist")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *out == "" {
		return usagef("rookery server backup --out FILE [--local]")
	}
	if _, err := os.Lstat(*out); err == nil {
		return fmt.Errorf("%s exists: a backup is never written over a file; name another", *out)
	} else if !errors.Is(err, os.ErrNotExist) {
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
	// Written beside the target, which the archive takes its name by only
	// once it is whole and its sum matches.
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(filepath.Dir(*out), "."+filepath.Base(*out)+"."+hex.EncodeToString(rnd[:]))
	w, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	// One byte more than promised, so a longer stream shows.
	got, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(cc.Reader(uint64(tok)), int64(size)+1))
	if err == nil {
		err = w.Sync()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("receiving the backup: %w", err)
	}
	if uint64(got) != size || !bytes.Equal(h.Sum(nil), sum) {
		return fmt.Errorf("the backup received (%d bytes, SHA-256 %x) is not the one the server named (%d bytes, %x); nothing was written", got, h.Sum(nil)[:6], size, sum[:min(6, len(sum))])
	}
	// A link, not a rename: it fails when the file appeared meanwhile.
	if err := os.Link(tmp, *out); err != nil {
		return fmt.Errorf("writing %s: %w", *out, err)
	}
	fmt.Fprintf(e.Stdout, "wrote %s (%s, %d bytes, SHA-256 %s)\n", *out, sval.String(f, "name"), size, hex.EncodeToString(sum))
	fmt.Fprintln(e.Stderr, "It holds secrets: keep it as safely as the offline CA.")
	return nil
}
