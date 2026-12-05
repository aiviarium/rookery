package pluginmanager

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/web"
)

// HostAPI is the range of the client host's API a client half is built
// for (the hostApi of its web-module entry): the UI kit came with 3.3.0,
// and Sparrow's clients refuse a module whose range leaves them out.
const HostAPI = "^3.3.0"

// ModuleID is the id of a plugin's client half.
func ModuleID(plugin string) string { return "rookery.p." + plugin + ".client" }

// Module is a plugin's client half.
type Module struct {
	Entry cbor.Raw // the web-module entry
	Hash  []byte   // the file's, 0x01 || SHA-256
	File  []byte
}

// NewModule makes a plugin's client half, a single-file ES module, into
// a web module loaded on demand.
func NewModule(plugin, version string, file []byte) (*Module, error) {
	hash := web.FileHash(file)
	b := cbor.AppendMapHead(nil, 7)
	b = cbor.AppendText(cbor.AppendText(b, "id"), ModuleID(plugin))
	b = cbor.AppendText(cbor.AppendText(b, "url"), web.FileName(hash, "js")) // fetched as it is
	b = cbor.AppendArrayHead(cbor.AppendText(b, "deps"), 0)
	b = cbor.AppendBytes(cbor.AppendText(b, "hash"), hash)
	b = cbor.AppendText(cbor.AppendText(b, "load"), "lazy")
	b = cbor.AppendText(cbor.AppendText(b, "hostApi"), HostAPI)
	b = cbor.AppendText(cbor.AppendText(b, "version"), version)
	if _, err := web.DecodeEntry(b); err != nil {
		return nil, fmt.Errorf("the client half's entry: %w", err)
	}
	return &Module{Entry: b, Hash: hash, File: file}, nil
}

// WriteModule puts a module's file in dir, named by its hash, where the
// hub's web server finds it (web.ModuleDir).
func WriteModule(dir string, m *Module) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(dir, web.EncodeHash(m.Hash)+".js")
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, m.File, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
