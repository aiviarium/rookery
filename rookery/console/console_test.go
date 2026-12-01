package console_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/websign"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/console"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

func TestImplementsConsoleInterface(t *testing.T) {
	f, err := console.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Console)
	if _, ok := f.Def.Annotations[web.AnnModules]; ok {
		t.Fatal("web.modules without a publisher")
	}
}

// The module is built and embedded: an ES module with a default export.
func TestModuleIsEmbedded(t *testing.T) {
	for _, m := range []facet.WebModule{console.WebModule(), console.EditorModule(), console.CollabModule(), console.CodeModule()} {
		if m.Version == "" || len(m.File) < 1000 {
			t.Fatalf("module: %s %q, %d bytes; run make web-bundle", m.ID, m.Version, len(m.File))
		}
	}
	if console.WebModule().ID != "rookery.console.web" || console.EditorModule().ID != "rookery.console.editor" {
		t.Fatal("module ids")
	}
}

func load(eager bool) string {
	if eager {
		return "eager"
	}
	return "lazy"
}

// rootSigner signs as the web root does (platform/plugins.Signer.SignOwn,
// which webmod's test covers), with a key of its own.
type rootSigner struct {
	root ed25519.PrivateKey
	got  []facet.WebModule
}

func (s *rootSigner) Publish(m facet.WebModule) (cbor.Raw, error) {
	s.got = append(s.got, m)
	hash := websign.FileHash(m.File)
	wm := &websign.Module{ID: m.ID, Version: m.Version, Hash: hash, Fields: map[string]cbor.Raw{
		"id": cbor.AppendText(nil, m.ID), "version": cbor.AppendText(nil, m.Version), "hash": cbor.AppendBytes(nil, hash),
		"url": cbor.AppendText(nil, web.FileName(hash, "js")), "deps": cbor.AppendArrayHead(nil, 0),
		"hostApi": cbor.AppendText(nil, m.HostAPI), "load": cbor.AppendText(nil, load(m.Eager)),
	}}
	if err := websign.SignModule(wm, s.root); err != nil {
		return nil, err
	}
	return wm.Encode()
}

// Through the hub, a client sees rookery.console with the module in
// web.modules, signed by the root key, and the overview of its hosts and
// jobs.
func TestConsoleThroughTheHub(t *testing.T) {
	e := testenv.New(t)
	p := e.Backend.Open()
	for _, name := range []string{"zeta", "alpha"} {
		if _, err := p.Hosts().Create(e.Ctx, api.Host{Name: name, Type: api.HostManaged}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Jobs().Enqueue(e.Ctx, api.NewJob{Kind: "test.waits"}); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := &rootSigner{root: priv}
	o := e.ServeOptions()
	o.Web = signer
	e.Serve(o, true)

	ada := e.Client(testenv.AdminToken)
	e.Eventually("an admin sees rookery.console", func() bool { return testenv.Sees(ada, console.Name) })
	f := ada.Session().PeerFacet(console.Name)
	entries, err := web.FacetEntries(f)
	if err != nil || len(entries) != 4 {
		t.Fatalf("web.modules: %v, %d entries", err, len(entries))
	}
	en := entries[0]
	if en.ID() != console.ModuleID || en.Load != "eager" {
		t.Fatalf("entry: %s %s", en.ID(), en.Load)
	}
	if co := entries[2]; co.ID() != console.CollabModuleID || co.Load != "lazy" || !co.Module.VerifyFile(console.CollabModule().File) {
		t.Fatalf("collab module: %s %s", co.ID(), co.Load)
	}
	if cd := entries[3]; cd.ID() != console.CodeModuleID || cd.Load != "lazy" || !cd.Module.VerifyFile(console.CodeModule().File) {
		t.Fatalf("the code module's entry: %s %s", cd.ID(), cd.Load)
	}
	if ed := entries[1]; ed.ID() != console.EditorModuleID || ed.Load != "lazy" || !ed.Module.VerifyFile(console.EditorModule().File) {
		t.Fatalf("the editor's entry: %s %s", ed.ID(), ed.Load)
	}
	v := &websign.Verifier{Roots: [][]byte{pub}, Now: time.Now().Unix()}
	if r := v.Verify(en.Module); r != websign.ReasonOK {
		t.Fatalf("the module's signature: %s", r)
	}
	if len(signer.got) == 0 || !en.Module.VerifyFile(signer.got[0].File) || !en.Module.VerifyFile(console.WebModule().File) {
		t.Fatal("the signed hash is not the embedded module's")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if r := (&websign.Verifier{Roots: [][]byte{other}, Now: time.Now().Unix()}).Verify(en.Module); r == websign.ReasonOK {
		t.Fatal("accepted under another root")
	}

	ty := sval.New(conform.Facet(interfaces.Console, console.Name))
	out, err := ada.Call(e.Ctx, console.Name, "Console.overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := ty.Fields("Overview", out)
	if err != nil {
		t.Fatal(err)
	}
	hosts := sval.List(ov, "hosts")
	if len(hosts) != 2 {
		t.Fatalf("hosts: %+v", ov)
	}
	first, _ := ty.Fields("HostSummary", hosts[0])
	if first["name"] != "alpha" || ty.EnumName(first["state"]) != "pending" {
		t.Fatalf("first host: %+v", first)
	}
	counts, _ := ov["hostCounts"].(cbor.Map)
	if len(counts) != 1 || counts[0].Key != "pending" || counts[0].Value != uint64(2) {
		t.Fatalf("counts: %+v", ov["hostCounts"])
	}
	if len(sval.List(ov, "running")) != 1 {
		t.Fatalf("running: %+v", ov["running"])
	}
	id, _ := first["id"].(value.UUID)
	page, err := ada.Call(e.Ctx, console.Name, "Console.hostPage", id)
	if err != nil {
		t.Fatal(err)
	}
	hp, _ := ty.Fields("HostPage", page)
	if ty.EnumName(hp["level"]) != "manage" {
		t.Fatalf("host page: %+v", hp)
	}
	if _, err := ada.Call(e.Ctx, console.Name, "Console.hostPage", value.UUID{1}); err == nil {
		t.Fatal("the page of a missing host")
	}

	// A member sees the facet (desired.go grants group:member use), and
	// only their own jobs.
	mo := e.Client(testenv.MemberToken)
	e.Eventually("a member sees rookery.console", func() bool { return testenv.Sees(mo, console.Name) })
	out, err = mo.Call(e.Ctx, console.Name, "Console.overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ov, _ := ty.Fields("Overview", out); len(sval.List(ov, "running")) != 0 {
		t.Fatalf("a member sees others' jobs: %+v", ov["running"])
	}
}
