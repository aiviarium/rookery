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
	h, err := p.Hosts().Create(ctx, api.Host{Name: "forge", Type: api.HostNode})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	cur, err := s.Current(ctx, h)
	if err != nil || cur.Revision != 0 || cur.Profile.Type != "node" {
		t.Fatalf("before any profile: %+v %v", cur, err)
	}
	one := provision.Profile{Type: "node", Features: []provision.FeatureUse{{Feature: "docker/engine", Arguments: map[string]any{"sysbox": true}}}}
	if r, err := s.Put(ctx, h, 0, one, "user:ada"); err != nil || r.Revision != 1 {
		t.Fatalf("put 1: %+v %v", r, err)
	}
	if _, err := s.Put(ctx, h, 0, one, "user:ada"); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("a stale base: %v", err)
	}
	if _, err := s.Put(ctx, h, 1, provision.Profile{Type: "node", Settings: map[string]any{"timezone": "Europe/Berlin"}}, "user:bo"); err != nil {
		t.Fatal(err)
	}
	hist, err := s.History(ctx, h, 0, 0)
	if err != nil || len(hist) != 2 || hist[0].Revision != 2 || hist[1].By != "user:ada" {
		t.Fatalf("history: %+v %v", hist, err)
	}
	r1, err := s.Revision(ctx, h, 1)
	if err != nil || r1.Profile.Features[0].Arguments["sysbox"] != true {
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
