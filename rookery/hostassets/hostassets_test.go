package hostassets_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/assets"
	"github.com/aiviarium/sparrow/go/bridge"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/hostassets/internal/bundle"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// The host facet's views embed the assets its manifest lists
// (rookery.hosts.host_clients.host_views): a view names an asset of its own
// facet, and every asset of the host is drawn by a view. The views are written
// in rookery/interfaces/heron/rookery.host/index.spar, which generate.sh and
// `go run ./cmd/gen` in rookery/interfaces turn into the facet document
// AnnotateHost reads.
func TestHostViewsEmbedHostAssets(t *testing.T) {
	d, err := interfaces.Host.Described()
	if err != nil || d == nil {
		t.Fatalf("the described facet of rookery.host: %v", err)
	}
	views := viewsiface.Authored(d.Annotations)
	hostManifest, _ := hostassets.Manifests()
	have := map[string]bool{}
	for _, c := range viewsiface.CodeAssets(hostManifest) {
		have[c.Name] = true
	}
	drawn := map[string]bool{}
	for _, name := range []string{hostassets.DesktopAsset, hostassets.TerminalAsset} {
		raw, ok := views[name]
		if !ok {
			t.Fatalf("rookery.host authors no view %q: write the views desktop and terminal in rookery/interfaces/heron/rookery.host/index.spar (rookery.hosts.host_clients.host_views), run rookery/interfaces/heron/generate.sh and `go run ./cmd/gen` in rookery/interfaces", name)
		}
		v, err := viewsiface.Decode(raw)
		if err != nil {
			t.Fatalf("view %q: %v", name, err)
		}
		embeds := embeddedBy(v.Body)
		if len(embeds) == 0 {
			t.Errorf("view %q embeds no asset", name)
		}
		for _, e := range embeds {
			if !have[e.Web] {
				t.Errorf("view %q embeds %q, which the host's manifest does not list", name, e.Web)
			}
			if len(e.Fallback) == 0 {
				t.Errorf("view %q embeds %q with no fallback for a client that does not run code", name, e.Web)
			}
			drawn[e.Web] = true
		}
	}
	for name := range have {
		if !drawn[name] {
			t.Errorf("the host brings %q, which no view embeds", name)
		}
	}
}

// embeddedBy lists the embed elements of a view's body, in sections and tabs too.
func embeddedBy(body []viewsiface.Element) []viewsiface.Embed {
	var out []viewsiface.Embed
	for _, e := range body {
		switch e.Tag {
		case viewsiface.ElementEmbed:
			out = append(out, e.Embed)
		case viewsiface.ElementSection:
			out = append(out, embeddedBy(e.Section.Body)...)
		case viewsiface.ElementTabs:
			for _, s := range e.Tabs {
				out = append(out, embeddedBy(s.Body)...)
			}
		}
	}
	return out
}

// The manifests are what a hub accepts, and each asset is the bytes its entry names.
func TestManifests(t *testing.T) {
	hostManifest, hostsManifest := hostassets.Manifests()
	if hostManifest == nil || hostsManifest == nil {
		t.Fatal("a manifest is not valid")
	}
	files := hostassets.Files()
	byHash := map[string][]byte{}
	for _, b := range files {
		byHash[string(assets.Hash(b))] = b
	}
	for _, m := range []*assets.Manifest{hostManifest, hostsManifest} {
		if len(viewsiface.CodeAssets(m)) != len(m.Assets) {
			t.Errorf("a manifest has entries that are not code a client runs: %+v", m.Assets)
		}
		for _, e := range m.Assets {
			b, ok := byHash[string(e.Hash)]
			if !ok || uint64(len(b)) != e.Size || e.Size > assets.MaxAsset {
				t.Errorf("the entry %q (%d bytes) is not the bytes the package serves", e.Name, e.Size)
			}
		}
	}
	module := viewsiface.CodeAssets(hostsManifest)
	if len(module) != 1 || module[0].Kind != viewsiface.ModuleKind || !slices.Equal(module[0].Hosts, []string{hostassets.ModuleHost}) {
		t.Errorf("rookery.hosts brings %+v, not one module for %s", module, hostassets.ModuleHost)
	}
}

// A web asset is one document that loads nothing: the frame it runs in may not reach other origins.
func TestWebAssetsAreSelfContained(t *testing.T) {
	loads := regexp.MustCompile(`(?i)<(script|link|img|iframe)\b[^>]*\b(src|href)\s*=\s*["']?(https?:|//)`)
	external := regexp.MustCompile(`(?m)^\s*import\s[^"']*["']https?:`)
	for _, name := range []string{"desktop.html", "terminal.html"} {
		b := hostassets.Files()[name]
		if loads.Match(b) || external.Match(b) {
			t.Errorf("%s loads from another origin", name)
		}
		if !bytes.Contains(b, []byte("<script type=\"module\">")) {
			t.Errorf("%s has no script", name)
		}
	}
	// The module runs in VS Code's extension host, whose own modules are all it may import.
	for _, m := range regexp.MustCompile(`(?m)^import\s[^"']*["']([^"']+)["']`).FindAllSubmatch(hostassets.Files()["host.js"], -1) {
		if !strings.HasPrefix(string(m[1]), "node:") {
			t.Errorf("host.js imports %s", m[1])
		}
	}
}

// The assets are what a hub's assets folder holds, each found by the hash of its content.
func TestWriteDirServesEveryAsset(t *testing.T) {
	dir := t.TempDir()
	for range 2 { // writing again changes nothing
		if err := hostassets.WriteDir(dir); err != nil {
			t.Fatal(err)
		}
	}
	d := &assets.Dir{Path: dir}
	for name, b := range hostassets.Files() {
		got, ok := d.Open(context.Background(), assets.Hash(b))
		if !ok || !bytes.Equal(got, b) {
			t.Errorf("the folder does not serve %s by its hash", name)
		}
	}
}

// Every method a source calls is named as a client resolves a code asset's call: as Service.method, or as the bare
// method where one method of the facet has that name (sparrow.views.code.bridge_section.method_names). A name that
// two services share fails in a client, which cannot tell which is meant.
func TestSourcesNameMethodsAsClientsResolveThem(t *testing.T) {
	// A call that names a facet is made on a host's facet; one that doesn't is on the facet the asset runs in,
	// which is rookery.hosts for the module and rookery.host for the views of a host.
	own := map[string]string{"hosts.ts": "rookery.hosts", "module.ts": "rookery.hosts"}
	names := map[string]map[string]*bridge.Method{}
	for iface, f := range calledFacets() {
		names[iface] = callNames(bridge.For(f))
	}
	files, err := filepath.Glob("src/*.ts")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources in src: %v", err)
	}
	site := regexp.MustCompile(`\b(?:bridge|this\.bridge)\.(?:call|stream)\(\s*'([^']+)'`)
	seen := 0
	for _, file := range files {
		base := filepath.Base(file)
		if strings.HasSuffix(base, ".test.ts") || base == "testing.ts" || base == "fakevscode.ts" {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range site.FindAllSubmatchIndex(src, -1) {
			name := string(src[m[2]:m[3]])
			facet := "rookery.host"
			if own[base] != "" {
				facet = own[base]
			}
			if argCount(src[m[3]+1:]) >= 3 {
				facet = "rookery.host"
			}
			seen++
			if names[facet][name] == nil {
				t.Errorf("%s calls %q on %s, which names no method or more than one: write it as Service.method", base, name, facet)
			}
		}
	}
	if seen < 20 {
		t.Fatalf("found %d calls in the sources, which is too few to be all of them", seen)
	}
}

// argCount counts the arguments of a call from after its first, up to the parenthesis that closes it,
// plus that first one: src starts at the character after the first argument.
func argCount(src []byte) int {
	n, depth := 1, 0
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return n
			}
			depth--
		case ',':
			if depth == 0 {
				n++
			}
		case '\'', '"', '`':
			q := src[i]
			for i++; i < len(src) && src[i] != q; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		}
	}
	return n
}

// The JavaScript is tested as messages: each source's tests are bundled with esbuild and run by Node's own runner,
// against a bridge that checks every call against the schemas of the facets (src/testing.ts).
func TestSourcesInNode(t *testing.T) {
	skip := func(why string) {
		if os.Getenv("CI") != "" {
			t.Fatal(why)
		}
		t.Skip(why)
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		skip("node is not installed: the assets' tests need it")
	}
	sparrow := os.Getenv("SPARROW_DIR")
	helper := filepath.Join(sparrow, "packages", "client", "src", "code.ts")
	if _, err := os.Stat(helper); err != nil {
		skip("SPARROW_DIR has no packages/client/src/code.ts (the client helper)")
	}

	tests, err := filepath.Glob("src/*.test.ts")
	if err != nil || len(tests) == 0 {
		t.Fatalf("no tests in src: %v", err)
	}
	var list []bundle.Asset
	for _, f := range tests {
		list = append(list, bundle.Asset{Name: strings.TrimSuffix(filepath.Base(f), ".ts") + ".mjs", Entry: filepath.ToSlash(f)})
	}
	root, _ := os.Getwd()
	built, err := bundle.Build(context.Background(), bundle.Config{Root: root, Helper: helper, Trees: map[string]*bundle.Tree{}, Assets: list})
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := bundle.Write(out, built); err != nil {
		t.Fatal(err)
	}
	schemaFile := filepath.Join(out, "schemas.json")
	b, err := json.Marshal(schemas())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(schemaFile, b, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := []string{"--test", "--test-reporter=spec", "--test-timeout=30000", "--test-force-exit"}
	for _, a := range list {
		args = append(args, filepath.Join(out, a.Name))
	}
	cmd := exec.CommandContext(ctx, nodeBin, args...)
	cmd.Env = append(os.Environ(), "HOSTASSETS_SCHEMA="+schemaFile)
	o, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node --test: %v\n%s", err, o)
	}
	t.Logf("%s", o)
}

type methodSchema struct {
	// Fields are the names of the input's fields where it is a struct.
	Fields []string `json:"fields,omitempty"`
	// Streams are the JSON pointers of the input's byte streams.
	Streams []string `json:"streams"`
}

// calledFacets are the facets the assets call, by the interface they implement.
func calledFacets() map[string]*schema.Facet {
	return map[string]*schema.Facet{
		"rookery.host":  conform.Facet(interfaces.Host, "host.test"),
		"rookery.hosts": conform.Facet(interfaces.Hosts, ""),
	}
}

// callNames are the names a code asset may call the methods of a facet by (sparrow.views.code.bridge_section
// .method_names): each as Service.method, and as the bare method where one method of the facet has that name.
func callNames(bf *bridge.Facet) map[string]*bridge.Method {
	bare := map[string][]*bridge.Method{}
	for _, m := range bf.Methods {
		bare[m.Def.Name] = append(bare[m.Def.Name], m)
	}
	out := map[string]*bridge.Method{}
	for _, m := range bf.Methods {
		out[m.Service.Name+"."+m.Def.Name] = m
		if len(bare[m.Def.Name]) == 1 {
			out[m.Def.Name] = m
		}
	}
	return out
}

// schemas are the methods of the facets the assets call, by each name they may call them by, with the fields
// of their inputs and where their byte streams are.
func schemas() map[string]map[string]methodSchema {
	out := map[string]map[string]methodSchema{}
	for iface, f := range calledFacets() {
		bf := bridge.For(f)
		methods := map[string]methodSchema{}
		for name, m := range callNames(bf) {
			ms := methodSchema{Streams: []string{}}
			if st := bf.Struct(m.Input); st != nil {
				ms.Fields = []string{}
				for _, fld := range st.Fields {
					if fld.Removed() {
						continue
					}
					t := fld.Type
					if t.Kind == schema.RefOptional {
						t = *t.Elem
					}
					if t.Kind == schema.RefByteStream {
						ms.Streams = append(ms.Streams, "/"+fld.Name)
						continue
					}
					ms.Fields = append(ms.Fields, fld.Name)
				}
			}
			methods[name] = ms
		}
		out[iface] = methods
	}
	return out
}
