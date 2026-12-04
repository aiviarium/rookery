package profiles_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
)

func TestImplementsProfilesInterface(t *testing.T) {
	f, err := profiles.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Profiles)
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	p := platformfake.New().Open()
	h, err := p.Hosts().Create(ctx, api.Host{Name: "forge", Type: api.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	cur, err := s.Current(ctx, h)
	if err != nil || cur.Revision != 0 || cur.Profile.Type != "nest" {
		t.Fatalf("before any profile: %+v %v", cur, err)
	}
	one := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "docker/engine", Config: map[string]any{"sysbox": true}}}}
	if r, err := s.Put(ctx, h, 0, one, "user:ada"); err != nil || r.Revision != 1 {
		t.Fatalf("put 1: %+v %v", r, err)
	}
	if _, err := s.Put(ctx, h, 0, one, "user:ada"); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("a stale base: %v", err)
	}
	if _, err := s.Put(ctx, h, 1, provision.Profile{Type: "nest", Settings: map[string]any{"timezone": "Europe/Berlin"}}, "user:bo"); err != nil {
		t.Fatal(err)
	}
	hist, err := s.History(ctx, h, 0, 0)
	if err != nil || len(hist) != 2 || hist[0].Revision != 2 || hist[1].By != "user:ada" {
		t.Fatalf("history: %+v %v", hist, err)
	}
	r1, err := s.Revision(ctx, h, 1)
	if err != nil || r1.Profile.Features[0].Config["sysbox"] != true {
		t.Fatalf("revision 1: %+v %v", r1, err)
	}
	if _, err := s.Revision(ctx, h, 9); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("revision 9: %v", err)
	}
	if err := s.SetApplied(ctx, h.ID, profiles.Applied{Revision: 2, OK: true}); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Applied(ctx, h.ID); err != nil || a == nil || a.Revision != 2 {
		t.Fatalf("applied: %+v %v", a, err)
	}
	if err := s.Forget(ctx, h); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.Applied(ctx, h.ID); a != nil {
		t.Fatal("forgotten")
	}
}

func TestStoreSecrets(t *testing.T) {
	ctx := context.Background()
	p := platformfake.New().Open()
	h, err := p.Hosts().Create(ctx, api.Host{Name: "forge", Type: api.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	one := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "demo/thing", Config: map[string]any{}, Secrets: []string{"token"}}}}
	set := provision.SecretChange{Feature: "demo/thing", Field: "token", Value: "made-up-token"}
	if _, err := s.Put(ctx, h, 0, one, "user:ada", set); err != nil {
		t.Fatal(err)
	}
	// The record holds the name, and Unseal alone brings the value back.
	cur, err := s.Current(ctx, h)
	if err != nil || cur.Profile.Features[0].Config["token"] != nil {
		t.Fatalf("the stored profile: %+v %v", cur, err)
	}
	full, err := s.Unseal(ctx, h, cur.Profile)
	if err != nil || full.Features[0].Config["token"] != "made-up-token" {
		t.Fatalf("unseal: %+v %v", full, err)
	}
	// Another host does not see it.
	other, _ := p.Hosts().Create(ctx, api.Host{Name: "anvil", Type: api.HostNest})
	if _, err := s.Unseal(ctx, other, cur.Profile); err == nil {
		t.Fatal("another host's profile unsealed this host's secret")
	}
	// Forgetting the host forgets its secrets.
	if err := s.Forget(ctx, h); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Unseal(ctx, h, cur.Profile); err == nil {
		t.Fatal("a forgotten host's secret is still there")
	}
}
