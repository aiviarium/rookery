// Package hostassets holds the code assets Rookery's hosts bring for Sparrow clients
// (rookery.hosts.host_clients): the desktop and the terminal of a host as web assets of its facet, and a module
// of rookery.hosts for VS Code that opens terminals, forwards ports and shows files. Their sources are in src/, the
// files built from them with the pinned libraries in generated/ (go run ./hostassets/cmd/gen), and the hub serves
// the bytes from what this package embeds: it names each manifest in the facet's sparrow.assets annotation, and
// WriteDir and Source give a hub the files.
package hostassets

import (
	"bytes"
	"context"
	"embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/aiviarium/sparrow/go/assets"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces"
)

//go:embed generated/desktop.html generated/terminal.html generated/host.js
var generated embed.FS

// The names the host facet's views embed (rookery.host views desktop and terminal), and those of the files.
const (
	DesktopAsset  = "desktop"
	TerminalAsset = "terminal"
	// ModuleHost is the client the module is for.
	ModuleHost = "vscode"
)

// set is the assets one facet brings and their manifest.
type set struct {
	manifest []byte
	// hash is the manifest's hash, which the facet's sparrow.assets holds.
	hash []byte
	// files are the manifest and the assets by file name.
	files map[string][]byte
}

func read(name string) []byte {
	b, err := generated.ReadFile("generated/" + name)
	if err != nil {
		panic(err) // embedded: the build would not have found it
	}
	return b
}

// newSet makes the set of assets with their manifest, which is stored as <prefix>.manifest.cbor.
func newSet(prefix string, entries []assets.Entry, files map[string][]byte) *set {
	m := assets.Encode(&assets.Manifest{Assets: entries})
	files[prefix+".manifest.cbor"] = m
	return &set{manifest: m, hash: assets.Hash(m), files: files}
}

func web(name string, b []byte) assets.Entry {
	return assets.Entry{Hash: assets.Hash(b), Kind: viewsiface.WebKind, MediaType: viewsiface.WebMediaType, Size: uint64(len(b)), Name: name}
}

// A host brings its desktop and its terminal to draw in its views.
var host = sync.OnceValue(func() *set {
	desktop, terminal := read("desktop.html"), read("terminal.html")
	return newSet("host", []assets.Entry{web(DesktopAsset, desktop), web(TerminalAsset, terminal)},
		map[string][]byte{"desktop.html": desktop, "terminal.html": terminal})
})

// rookery.hosts brings the module, which VS Code runs once per hub, not once per host.
var hosts = sync.OnceValue(func() *set {
	module := read("host.js")
	meta := cbor.AppendText(cbor.AppendMapHead(nil, 1), "hosts")
	meta = cbor.AppendText(cbor.AppendArrayHead(meta, 1), ModuleHost)
	return newSet("hosts", []assets.Entry{{Hash: assets.Hash(module), Kind: viewsiface.ModuleKind, MediaType: viewsiface.ModuleMedia, Size: uint64(len(module)), Meta: meta}},
		map[string][]byte{"host.js": module})
})

func annotate(def *schema.Facet, s *set) {
	if def.Annotations == nil {
		def.Annotations = schema.Annotations{}
	}
	def.Annotations[assets.Annotation] = cbor.AppendBytes(nil, s.hash)
}

// hostAnnotations are the views and the navigation rookery.host authors, which a facet named host.<id> does not get
// from conform.Facet as one of the interface's own name does.
var hostAnnotations = sync.OnceValue(func() schema.Annotations {
	d, err := interfaces.Host.Described()
	if err != nil || d == nil {
		return nil
	}
	out := schema.Annotations{}
	for _, k := range []string{viewsiface.Annotation, viewsiface.NavigationAnnotation} {
		if v, ok := d.Annotations[k]; ok {
			out[k] = v
		}
	}
	return out
})

// AnnotateHost gives the definition of a host's facet its assets, and the views that embed them and the navigation
// of its workspace.
func AnnotateHost(def *schema.Facet) {
	annotate(def, host())
	for k, v := range hostAnnotations() {
		def.Annotations[k] = v
	}
}

// AnnotateHosts gives the definition of the rookery.hosts facet its assets.
func AnnotateHosts(def *schema.Facet) { annotate(def, hosts()) }

// Manifests are the host facet's manifest and the rookery.hosts facet's, decoded.
func Manifests() (hostManifest, hostsManifest *assets.Manifest) {
	h, _ := assets.Decode(host().manifest)
	g, _ := assets.Decode(hosts().manifest)
	return h, g
}

// Files are every file a hub serves for the assets by their names, which a hub's assets folder holds: the assets
// of both facets and their manifests.
func Files() map[string][]byte {
	out := map[string][]byte{}
	for _, s := range []*set{host(), hosts()} {
		for n, b := range s.files {
			out[n] = b
		}
	}
	return out
}

// WriteDir writes the files to dir, which a hub names as its assetsDir, each as a file named by the hash of its
// content, which is how the hub finds it. A file is never replaced by one of another build, so the assets of the
// builds this folder has seen stay, for the hosts that have not been updated to this one
// (rookery.hosts.host_clients.assets_kept).
func WriteDir(dir string) error { return writeFiles(dir, Files()) }

func writeFiles(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, b := range files {
		path := filepath.Join(dir, hex.EncodeToString(assets.Hash(b)))
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
			continue
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, b, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
		if err := os.Rename(tmp, path); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
	}
	return nil
}

// Source is the files as the source of a hub's assets, for a hub that holds them in memory.
func Source() assets.Source { return source{} }

type source struct{}

var byHash = sync.OnceValue(func() map[string][]byte {
	out := map[string][]byte{}
	for _, b := range Files() {
		out[string(assets.Hash(b))] = b
	}
	return out
})

func (source) Open(_ context.Context, hash []byte) ([]byte, bool) {
	b, ok := byHash()[string(hash)]
	return b, ok
}
