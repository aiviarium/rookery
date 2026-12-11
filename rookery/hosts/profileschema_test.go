package hosts_test

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// The facet rookery.featureconfig at the hub follows the plugins: a feature
// that a plugin brings is a variant of FeatureConfig until the plugin goes,
// and a client sets its config through the hub as that type.
func TestProfilesSchemaFollowsThePlugins(t *testing.T) {
	demo, err := fakeansible.Demo()
	if err != nil {
		t.Fatal(err)
	}
	builtin, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	with := map[string]*provision.Plugin{"demo": demo}
	for k, v := range builtin {
		with[k] = v
	}
	var installed atomic.Bool
	w := newWorldWith(t, func(o *serve.Options) {
		o.ProfilesEvery = 20 * time.Millisecond
		o.Plugins = func(context.Context) (map[string]*provision.Plugin, error) {
			if installed.Load() {
				return with, nil
			}
			return builtin, nil
		}
	})
	has := func() bool {
		f := w.ada.Session().PeerFacet(profiles.ConfigName)
		if f == nil {
			return false
		}
		u := sval.TypeOf(f, "FeatureConfig")
		if u == nil {
			return false
		}
		for _, v := range u.Fields {
			if v.Name == "demoThing" {
				return true
			}
		}
		return false
	}
	if has() {
		t.Fatal("demo/thing is typed before demo is installed")
	}
	w.e.Eventually("the feature config facet is in its first major version", func() bool {
		f := w.ada.Session().PeerFacet(profiles.ConfigName)
		return f != nil && f.Version == "1.0.0"
	})
	installed.Store(true)
	w.e.Eventually("the feature config facet holds demo/thing's config", has)
	h, err := w.p.Hosts().Create(w.e.Ctx, rk.Host{Name: "studio", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	ty := testenv.Types(w.ada, profiles.ConfigName)
	cfg := ty.MustUnion("FeatureConfig", "demoThing", ty.MustStruct("DemoThingConfig", map[string]any{"fail": true}))
	rev, err := w.ada.Call(w.e.Ctx, profiles.ConfigName, "FeatureConfig.set", ty.MustStruct("SetFeature", map[string]any{"host": value.UUID(h.ID), "config": cfg}))
	if err != nil || rev != uint64(1) {
		t.Fatalf("set through the hub: revision %v (%v)", rev, err)
	}
	major := func() int {
		f := w.ada.Session().PeerFacet(profiles.ConfigName)
		if f == nil {
			return 0
		}
		m, _ := strconv.Atoi(strings.TrimSuffix(f.Version, ".0.0"))
		return m
	}
	typed := major()
	installed.Store(false)
	w.e.Eventually("the feature config facet drops demo/thing's config", func() bool { return major() > 0 && !has() })
	// A feature that goes is no compatible successor, so the facet is in a later major version, a small number.
	if gone := major(); gone <= typed || gone > 9 {
		t.Fatalf("the feature config facet is in major version %d after %d, want a later, small one", gone, typed)
	}
}
