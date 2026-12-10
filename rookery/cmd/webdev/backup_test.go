package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// TestBackupAndList checks the dev hub backs up its temp files, keeps an
// upload, and lists and downloads the backup it kept.
func TestBackupAndList(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	info := startTestWebdev(t, ctx, options{})
	c := connectWebdev(t, ctx, info)
	bt := sval.New(c.waitFacet(ctx, "rookery.server"))

	// A backup streams one archive, with the files a server's holds.
	cc, err := c.node.Open(ctx, "rookery.server", "Server.backup", nil, nil)
	if err != nil {
		t.Fatalf("Server.backup: %v", err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		t.Fatalf("Server.backup: %v", err)
	}
	f, err := bt.Fields("ServerBackup", res)
	if err != nil {
		t.Fatal(err)
	}
	name := sval.String(f, "name")
	if !backup.Valid(name) {
		t.Fatalf("the backup's name: %q", name)
	}
	size := sval.Uint(f, "size")
	tok, ok := f["data"].(value.Token)
	if !ok {
		t.Fatal("the backup has no byte stream")
	}
	var archive bytes.Buffer
	n, err := io.Copy(&archive, cc.Reader(uint64(tok)))
	if err != nil {
		t.Fatalf("reading the backup: %v", err)
	}
	if uint64(n) != size || uint64(archive.Len()) != size {
		t.Fatalf("the backup is %d bytes, not the %d it named", n, size)
	}
	zr, err := gzip.NewReader(bytes.NewReader(archive.Bytes()))
	if err != nil {
		t.Fatalf("the backup is not a gzip archive: %v", err)
	}
	tr := tar.NewReader(zr)
	held := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("the archive: %v", err)
		}
		held[hdr.Name] = true
	}
	for _, want := range []string{"manifest.json", "state/rookery.db", "secrets/seal.key", "etc/server.json", "hub/selfsigned.key"} {
		if !held[want] {
			t.Errorf("the backup has no %s", want)
		}
	}

	// An uploaded backup is kept, listed and downloaded as it went in.
	in := bt.MustStruct("BackupPut", map[string]any{"name": name, "size": uint64(archive.Len()), "data": value.Token(1)})
	uc, err := c.node.Open(ctx, "rookery.server", "Server.uploadBackup", in, nil)
	if err != nil {
		t.Fatalf("Server.uploadBackup: %v", err)
	}
	w := uc.Writer(ctx, 1)
	if _, err := w.Write(archive.Bytes()); err != nil {
		t.Fatalf("sending the backup: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("sending the backup: %v", err)
	}
	if _, err := uc.Response(ctx); err != nil {
		t.Fatalf("Server.uploadBackup: %v", err)
	}
	list, ok := c.mustCall(ctx, "rookery.server", "Server.backups", nil).([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("Server.backups: %v", list)
	}
	kept, err := bt.Fields("Backup", list[0])
	if err != nil {
		t.Fatal(err)
	}
	if sval.String(kept, "name") != name || sval.Uint(kept, "size") != uint64(archive.Len()) {
		t.Fatalf("the listed backup: %v", kept)
	}

	din := bt.MustStruct("DownloadBackupInput", map[string]any{"name": name})
	dc, err := c.node.Open(ctx, "rookery.server", "Server.downloadBackup", din, nil)
	if err != nil {
		t.Fatalf("Server.downloadBackup: %v", err)
	}
	dres, err := dc.Response(ctx)
	if err != nil {
		t.Fatalf("Server.downloadBackup: %v", err)
	}
	df, err := bt.Fields("BackupData", dres)
	if err != nil {
		t.Fatal(err)
	}
	dtok, ok := df["data"].(value.Token)
	if !ok {
		t.Fatal("the download has no byte stream")
	}
	var back bytes.Buffer
	if _, err := io.Copy(&back, dc.Reader(uint64(dtok))); err != nil {
		t.Fatalf("reading the download: %v", err)
	}
	if !bytes.Equal(back.Bytes(), archive.Bytes()) {
		t.Fatal("the download differs from the backup that went in")
	}
}
