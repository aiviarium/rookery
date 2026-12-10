//go:build linux

package hostd_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

func TestComposeFeatureFixedRangesDropsConfigAndGuardsRetired(t *testing.T) {
	featFacet := (&schema.Facet{
		Name:    "demo.thing",
		Version: "0.8.1",
		Types: []schema.TypeDef{
			{
				ID:   128,
				Kind: schema.KindStruct,
				Name: "Config",
				Fields: []schema.Field{
					{Tag: 0, Name: "cfgOnly", Type: schema.Named(129), Annotations: schema.Annotations{}},
				},
				Annotations: schema.Annotations{},
			},
			{
				ID:          129,
				Kind:        schema.KindEnum,
				Name:        "ConfigOnlyEnum",
				Values:      []uint64{128},
				Annotations: schema.Annotations{},
			},
			{
				ID:          130,
				Kind:        schema.KindEnum,
				Name:        "ActionMode",
				Values:      []uint64{129, 130},
				Annotations: schema.Annotations{},
			},
			{
				ID:   131,
				Kind: schema.KindStruct,
				Name: "PingInput",
				Fields: []schema.Field{
					{Tag: 0, Name: "mode", Type: schema.Named(130), Annotations: schema.Annotations{}},
				},
				Annotations: schema.Annotations{},
			},
		},
		Sigils: []schema.Sigil{
			{ID: 128, Name: "ConfigOnlyEnum.unused", Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}},
			{ID: 129, Name: "ActionMode.fast", Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}},
			{ID: 130, Name: "ActionMode.safe", Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}},
		},
		Services: []schema.Service{
			{
				ID:   0,
				Name: "Actions",
				Methods: []schema.Method{
					{ID: 0, Name: "ping", Input: schema.Named(131), Output: schema.Named(schema.TypeString), Errors: []uint64{}, Annotations: schema.Annotations{}},
				},
				Annotations: schema.Annotations{},
			},
		},
		Retired: []schema.Retired{
			{Space: schema.SpaceType, ID: 132},
			{Space: schema.SpaceSigil, ID: 131},
			{Space: schema.SpaceService, ID: 1},
			{Space: schema.SpaceMethod, ID: 2},
		},
		Annotations: schema.Annotations{},
	}).Canonical()

	got, err := hostd.ComposeFeature("demo", plugindef.Feature{ID: "thing", Facet: featFacet}, "0.8.1")
	if err != nil {
		t.Fatal(err)
	}
	// Version equals plugin version cleanly; name uses the f2 segment.
	if got.Version != "0.8.1" {
		t.Fatalf("version = %q, want 0.8.1", got.Version)
	}
	if name := hostd.FeatureFacet("host.abc", "demo/thing"); name != "host.abc.f2.demo.thing" {
		t.Fatalf("FeatureFacet = %q", name)
	}

	// Config and Config-only helper types/sigils are omitted; only
	// interfaces.Feature plus Actions and reachable declarations remain.
	typesByName := map[string]uint64{}
	for _, td := range got.Types {
		typesByName[td.Name] = td.ID
	}
	if _, hasCfg := typesByName["Config"]; hasCfg {
		t.Fatalf("composed facet must drop Config, got types %+v", got.Types)
	}
	if _, hasHelper := typesByName["ConfigOnlyEnum"]; hasHelper {
		t.Fatalf("composed facet must drop unreachable ConfigOnlyEnum, got types %+v", got.Types)
	}
	wantTypes := map[string]uint64{
		"FeatureApply": 128,
		"FeatureState": 129,
		"ActionMode":   1002,
		"PingInput":    1003,
	}
	for name, wantID := range wantTypes {
		if typesByName[name] != wantID {
			t.Errorf("type %s = %d, want %d", name, typesByName[name], wantID)
		}
	}

	sigils := map[string]uint64{}
	for _, s := range got.Sigils {
		sigils[s.Name] = s.ID
	}
	if _, hasUnused := sigils["ConfigOnlyEnum.unused"]; hasUnused {
		t.Fatalf("composed facet must drop unreachable sigil, got %+v", got.Sigils)
	}
	if sigils["Level.view"] != 64 || sigils["ActionMode.fast"] != 1001 || sigils["ActionMode.safe"] != 1002 {
		t.Errorf("unexpected sigil IDs: %+v", sigils)
	}

	svcs := map[string]schema.Service{}
	for _, s := range got.Services {
		svcs[s.Name] = s
	}
	if svcs["Feature"].ID != 0 || svcs["Feature"].Methods[0].ID != 0 {
		t.Errorf("interface service moved: %+v", svcs["Feature"])
	}
	if svcs["Actions"].ID != 1000 || svcs["Actions"].Methods[0].ID != 1000 || svcs["Actions"].Methods[0].Input.ID != 1003 {
		t.Errorf("Actions service = %+v", svcs["Actions"])
	}
	for _, r := range []schema.Retired{
		{Space: schema.SpaceType, ID: 1004},
		{Space: schema.SpaceSigil, ID: 1003},
		{Space: schema.SpaceService, ID: 1001},
		{Space: schema.SpaceMethod, ID: 1002},
	} {
		if !got.IsRetired(r.Space, r.ID) {
			t.Errorf("missing remapped retired %+v in %+v", r, got.Retired)
		}
	}

	// Core-range retired types or sigils (< 128) in source facets are refused.
	for _, bad := range []schema.Retired{
		{Space: schema.SpaceType, ID: 79},
		{Space: schema.SpaceSigil, ID: 64},
	} {
		fBad := featFacet.Clone()
		fBad.Retired = []schema.Retired{bad}
		if _, err := hostd.ComposeFeature("demo", plugindef.Feature{ID: "thing", Facet: fBad}, "0.8.1"); err == nil || !strings.Contains(err.Error(), "below 128") {
			t.Errorf("expected error for core retired %+v, got %v", bad, err)
		}
	}
}

func TestFeatureConfigChangesAndLiveMajorBumpPublishCleanly(t *testing.T) {
	h := startWith(t, func(o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	mkBundle := func(version string, cfg map[string]any, featFacet *schema.Facet, fields ...schema.Field) *provision.Bundle {
		plugins, err := provision.Builtin()
		if err != nil {
			t.Fatal(err)
		}
		if featFacet == nil {
			featFacet = plugindef.FeatureFacet("shelf.books", version, fields...)
		}
		m, err := plugindef.ParseManifest([]byte(`{"id":"shelf","version":"` + version + `","name":"Shelf","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`))
		if err != nil {
			t.Fatal(err)
		}
		d := &plugindef.Definition{
			Features: []plugindef.Feature{
				{
					ID:        "books",
					Label:     "Books",
					HostTypes: []string{provision.TypeNest},
					Tasks:     "tasks/other.yml",
					Facet:     featFacet,
				},
			},
		}
		if _, err := d.Encode(); err != nil {
			t.Fatal(err)
		}
		pl, err := provision.NewPlugin(m, d, fstest.MapFS{
			"plugin.json":     {Data: m.Raw},
			"tasks/other.yml": {Data: []byte("---\n- name: Say so\n  ansible.builtin.debug:\n    msg: shelf books\n")},
		})
		if err != nil {
			t.Fatal(err)
		}
		plugins["shelf"] = pl
		p := provision.Profile{
			Type:     provision.TypeNest,
			Features: []provision.FeatureUse{{Feature: "shelf/books", Config: cfg}},
		}
		rev := uint64(2)
		switch version {
		case "0.9.1":
			rev = 3
		case "2.0.0":
			rev = 4
		}
		b, err := provision.Build(p, rev, plugins)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	// 1. Apply 0.8.1 with Config fields; then apply 0.9.1 removing and
	// retyping Config fields. Because Config is omitted from host.<id>.f2.*,
	// the minor upgrade succeeds on the hub without touching Config tombstones.
	b1 := mkBundle("0.8.1", map[string]any{"alpha": "v1"}, nil,
		plugindef.ConfigField("alpha", schema.Named(schema.TypeString), "Alpha", "v1"),
		plugindef.ConfigField("tail", schema.Named(schema.TypeString), "Tail", "old"),
	)
	if res, err := h.applyBundle(t, b1, b1.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply v1: %v %v", res, err)
	}
	name := hostd.FeatureFacet(h.name, "shelf/books")
	h.e.Eventually("ada sees 0.8.1 "+name, func() bool {
		f := h.ada.Session().PeerFacet(name)
		return f != nil && f.Version == "0.8.1"
	})

	b2 := mkBundle("0.9.1", map[string]any{"alpha": 7, "beta": true}, nil,
		plugindef.ConfigField("alpha", schema.Named(schema.TypeInt), "Alpha", 7),
		plugindef.ConfigField("beta", schema.Named(schema.TypeBool), "Beta", true),
	)
	if res, err := h.applyBundle(t, b2, b2.Data, 3, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply v2: %v %v", res, err)
	}
	h.e.Eventually("ada sees 0.9.1 "+name, func() bool {
		f := h.ada.Session().PeerFacet(name)
		return f != nil && f.Version == "0.9.1"
	})

	// 2. Live major version bump (0.9.1 -> 2.0.0) with a breaking Action
	// change must succeed without restarting rookeryd: publishFeatures
	// removes the previous major facet first so the node allocates a new ID.
	v3Facet := (&schema.Facet{
		Name:    "shelf.books",
		Version: "2.0.0",
		Types: []schema.TypeDef{
			{
				ID:   128,
				Kind: schema.KindStruct,
				Name: "Config",
				Fields: []schema.Field{
					plugindef.ConfigField("alpha", schema.Named(schema.TypeInt), "Alpha", 7),
				},
				Annotations: schema.Annotations{},
			},
			{
				ID:   129,
				Kind: schema.KindStruct,
				Name: "ScanInput",
				Fields: []schema.Field{
					{Tag: 0, Name: "fast", Type: schema.Named(schema.TypeBool), Annotations: schema.Annotations{}},
				},
				Annotations: schema.Annotations{},
			},
		},
		Services: []schema.Service{
			{
				ID:   0,
				Name: "Actions",
				Methods: []schema.Method{
					{ID: 0, Name: "scan", Input: schema.Named(129), Output: schema.Named(schema.TypeString), Errors: []uint64{}, Annotations: schema.Annotations{}},
				},
				Annotations: schema.Annotations{},
			},
		},
		Retired:     []schema.Retired{},
		Annotations: schema.Annotations{},
	}).Canonical()
	v3Facet.Types[0].Fields[0].Tag = 0

	b3 := mkBundle("2.0.0", map[string]any{"alpha": 9}, v3Facet)
	if res, err := h.applyBundle(t, b3, b3.Data, 4, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply v3 major bump: %v %v", res, err)
	}
	h.e.Eventually("ada sees 2.0.0 "+name, func() bool {
		f := h.ada.Session().PeerFacet(name)
		return f != nil && f.Version == "2.0.0"
	})

	ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
	defer cancel()
	stVal, err := h.ada.Call(ctx, name, "Feature.state", nil)
	if err != nil {
		t.Fatal(err)
	}
	ft := sval.New(h.ada.Session().PeerFacet(name))
	st, _ := ft.Fields("FeatureState", stVal)
	if st["version"] != "2.0.0" {
		t.Fatalf("FeatureState version = %v, want 2.0.0", st["version"])
	}
}

// TestFeatureStateActions checks the actions a feature's state lists,
// their availability, and the last account result.
func TestFeatureStateActions(t *testing.T) {
	scripts := t.TempDir()
	if err := os.WriteFile(filepath.Join(scripts, "demo-thing"), []byte(fakeansible.DemoScript), 0o755); err != nil {
		t.Fatal(err)
	}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = &fakeansible.Ansible{}; o.Scripts = scripts })
	b := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 1)
	if res, err := h.applyBundle(t, b, b.Data, 1, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	name := hostd.FeatureFacet(h.name, "demo/thing")
	h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })
	ft := sval.New(h.ada.Session().PeerFacet(name))
	state := func() map[string]any {
		t.Helper()
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		v, err := h.ada.Call(ctx, name, "Feature.state", nil)
		if err != nil {
			t.Fatal(err)
		}
		st, err := ft.Fields("FeatureState", v)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := state()
	var names []string
	for _, x := range sval.List(st, "actions") {
		a, err := ft.Fields("ActionState", x)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, sval.String(a, "name"))
		if a["available"] != true || sval.String(a, "reason") != "" {
			t.Fatalf("action %s: %v", sval.String(a, "name"), a)
		}
	}
	// The hidden helper is left out, and the account action is listed.
	if got := strings.Join(names, ","); got != "hello,boom,state,bad,big,account" {
		t.Fatalf("the actions: %s", got)
	}
	if _, ok := st["account"]; ok {
		t.Fatal("an account result before the account action ran")
	}
	ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
	defer cancel()
	if _, err := h.ada.Call(ctx, name, "Actions.account", nil); err != nil {
		t.Fatal(err)
	}
	st = state()
	seen, err := ft.Fields("AccountSeen", st["account"])
	if err != nil || sval.String(seen, "state") != "ok" || sval.String(seen, "summary") != "signed in as ada" {
		t.Fatalf("the account result: %v %v", seen, err)
	}
}

// TestFeatureStateMissingScript checks that a feature without its script
// marks every action unavailable, with the reason that says how to fix it.
func TestFeatureStateMissingScript(t *testing.T) {
	// Without the feature's script, every action is unavailable with the
	// reason that says how to fix it.
	plain := startWith(t, func(o *hostd.Options) { o.Ansible = &fakeansible.Ansible{}; o.Scripts = t.TempDir() })
	b := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 1)
	if res, err := plain.applyBundle(t, b, b.Data, 1, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	name := hostd.FeatureFacet(plain.name, "demo/thing")
	plain.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(plain.ada, name) })
	pt := sval.New(plain.ada.Session().PeerFacet(name))
	pctx, pcancel := context.WithTimeout(plain.e.Ctx, 10*time.Second)
	defer pcancel()
	v, err := plain.ada.Call(pctx, name, "Feature.state", nil)
	if err != nil {
		t.Fatal(err)
	}
	pst, err := pt.Fields("FeatureState", v)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range sval.List(pst, "actions") {
		a, err := pt.Fields("ActionState", x)
		if err != nil {
			t.Fatal(err)
		}
		if a["available"] != false || sval.String(a, "reason") != "the feature's script is missing: apply the host again" {
			t.Fatalf("action %s without a script: %v", sval.String(a, "name"), a)
		}
	}
}
