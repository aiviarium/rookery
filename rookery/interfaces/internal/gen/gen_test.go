package gen

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
)

// TestFresh fails when the generated files differ from what the definitions
// generate. Run go run ./cmd/gen in interfaces/ to update them.
func TestFresh(t *testing.T) {
	want, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	have, err := Read("../..")
	if err != nil {
		t.Fatal(err)
	}
	if stale := Stale(want, have); len(stale) > 0 {
		t.Fatalf("generated files are stale; run go run ./cmd/gen in interfaces/:\n  %s", strings.Join(stale, "\n  "))
	}
}

func TestCompatibleCatchesBreaks(t *testing.T) {
	want, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	if err := Compatible(want); err != nil {
		t.Fatalf("the current files are not compatible with themselves: %v", err)
	}
	gone := map[string][]byte{"vectors/rookery.gone@1.json": []byte("{}")}
	if err := Compatible(gone); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("a dropped interface passes: %v", err)
	}
}

// An interface whose vectors are gone passes only when the same name is
// there at a higher major.
func TestCompatibleAllowsAHigherMajor(t *testing.T) {
	for path, ok := range map[string]bool{
		"vectors/rookery.documents@1.json": true,  // rookery.documents is at 2
		"vectors/rookery.documents@3.json": false, // and not at 4
		"vectors/rookery.gone@1.json":      false,
	} {
		if err := Compatible(map[string][]byte{path: []byte("{}")}); (err == nil) != ok {
			t.Errorf("%s: %v, want ok %v", path, err, ok)
		}
	}
}

func TestDiag(t *testing.T) {
	for _, c := range []struct {
		hex  []byte
		want string
	}{
		{[]byte{0x83, 0x01, 0x20, 0x61, 0x61}, `[1, -1, "a"]`},
		{[]byte{0xa1, 0x01, 0xf5}, `{1: true}`},
		{[]byte{0xc1, 0x1a, 0x00, 0x00, 0x00, 0x01}, `1(1)`},
		{[]byte{0xf6}, `null`},
	} {
		got, err := Diag(c.hex)
		if err != nil || got != c.want {
			t.Errorf("Diag(%x) = %q, %v; want %q", c.hex, got, err, c.want)
		}
	}
}

// TestVectorsCheck reads the vectors back the way another implementation
// would, with Sparrow's decoders and checks.
func TestVectorsCheck(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	d := cbor.NewDecoder(files["vectors/interfaces.cbor"])
	n, err := d.ArrayHead()
	if err != nil || n != len(interfaces.All()) {
		t.Fatalf("interfaces.cbor: %d items, %v", n, err)
	}
	for i := 0; i < n; i++ {
		b, err := d.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		iface, err := schema.DecodeInterface(b)
		if err == nil {
			err = iface.Validate()
		}
		if err != nil {
			t.Fatalf("interfaces.cbor item %d: %v", i, err)
		}
	}
	for _, def := range interfaces.All() {
		var f File
		if err := json.Unmarshal(files[vectorPath(def)], &f); err != nil {
			t.Fatal(err)
		}
		var iface *schema.Interface
		for _, v := range f.Vectors {
			raw, _ := hex.DecodeString(v.CBOR)
			switch v.Type {
			case "interface":
				iface, err = schema.DecodeInterface(raw)
				if err != nil {
					t.Fatal(err)
				}
				h, _ := iface.Hash()
				if hex.EncodeToString(h) != v.Hash {
					t.Fatalf("%s: hash differs", v.Name)
				}
			case "facet":
				fc, err := schema.DecodeFacet(raw)
				if err != nil {
					t.Fatal(err)
				}
				if got := schema.Conforms(fc, iface) == nil; got != *v.Conforms {
					t.Fatalf("%s: conforms %v, want %v", v.Name, got, *v.Conforms)
				}
			}
		}
	}
}

// An interface that takes a method out lists its ID as retired, and its
// earlier documents stay compatible predecessors, so hosts that implement
// them still link: an earlier rookery.host@1 that had one more method (ID
// 420, retired now) is one.
func TestRetiredIDsKeepPredecessors(t *testing.T) {
	cur := interfaces.Host
	old := cur.Interface().Clone()
	old.Version = "1.0.0"
	svc := &old.Services[0]
	svc.Methods = append(svc.Methods, schema.Method{ID: 420, Name: "gone", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeUnit), Annotations: schema.Annotations{}})
	if err := schema.Compatible(asFacet(old, nil), asFacet(cur.Interface(), cur.Retired())); err != nil {
		t.Fatalf("with its retired IDs: %v", err)
	}
	if err := schema.Compatible(asFacet(old, nil), asFacet(cur.Interface(), nil)); err == nil {
		t.Fatal("dropping a method without retiring it passes")
	}
}

// The site's markup reads angle brackets, square brackets and ${ as markup,
// so a page escapes them, except in a code span.
func TestPageEscapesMarkup(t *testing.T) {
	got := escSite("host.<id> says [82, x] and ${NAME}, but `a<b` stays")
	want := "host.&lt;id> says &#91;82, x&#93; and $&#123;NAME}, but `a<b` stays"
	if got != want {
		t.Fatalf("escSite = %q, want %q", got, want)
	}
}

// Every interface has a page of its own on the site, listed in the order of
// the reference, with ids that start with its slug.
func TestPagesCoverEveryInterface(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	list := string(files[siteDir+"/interfaces/index.spar"])
	for _, d := range interfaces.All() {
		page := string(files[pagePath(d)])
		if !strings.HasPrefix(page, "# "+d.ID()+" {#"+slug(d)+"}\n") {
			t.Errorf("%s: the page does not open with its id", d.ID())
		}
		if !strings.Contains(list, "\"./"+slug(d)+".spar.md\"") {
			t.Errorf("%s: not in the list of pages", d.ID())
		}
		if !strings.Contains(string(files[siteDir+"/interfaces.spar.md"]), "(#"+slug(d)+")") {
			t.Errorf("%s: not in the index page", d.ID())
		}
	}
}
