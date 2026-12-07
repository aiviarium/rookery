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

// Module is a plugin's client half: its file, and the asset manifest of
// its facet that names it as a web module (sparrow.web.modules).
type Module struct {
	Hash         []byte // the file's, 0x01 || SHA-256
	File         []byte
	Manifest     []byte // the facet's asset manifest
	ManifestHash []byte
}

// NewModule makes a plugin's client half, a single-file ES module, into
// a web module loaded on demand, in the manifest of rookery.p.<plugin>.
func NewModule(plugin, version string, file []byte) (*Module, error) {
	meta := cbor.AppendMapHead(nil, 4)
	meta = cbor.AppendArrayHead(cbor.AppendText(meta, "deps"), 0)
	meta = cbor.AppendText(cbor.AppendText(meta, "load"), "lazy")
	meta = cbor.AppendText(cbor.AppendText(meta, "hostApi"), HostAPI)
	meta = cbor.AppendText(cbor.AppendText(meta, "version"), version)
	hash := web.AssetHash(file)
	m := &web.Manifest{Assets: []web.AssetEntry{{Hash: hash, Kind: web.KindModule, MediaType: "text/javascript",
		Size: uint64(len(file)), Name: ModuleID(plugin), Meta: meta}}}
	manifest := web.EncodeManifest(m)
	decoded, err := web.DecodeManifest(manifest)
	if err != nil {
		return nil, fmt.Errorf("the client half's manifest: %w", err)
	}
	if _, rejected := web.ModulesOf(FacetPrefix+plugin, decoded); len(rejected) > 0 {
		return nil, fmt.Errorf("the client half's entry: %s", rejected[0].Reason)
	}
	return &Module{Hash: hash, File: file, Manifest: manifest, ManifestHash: web.AssetHash(manifest)}, nil
}

// WriteModule puts a module's file and its manifest in dir, where the
// hub finds them by the hash of their contents (web.AssetDir).
func WriteModule(dir string, m *Module) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		b    []byte
	}{{web.EncodeHash(m.Hash) + ".js", m.File}, {web.EncodeHash(m.ManifestHash) + ".manifest", m.Manifest}} {
		p := filepath.Join(dir, f.name)
		if _, err := os.Stat(p); err == nil {
			continue
		}
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, f.b, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, p); err != nil {
			return err
		}
	}
	return nil
}
