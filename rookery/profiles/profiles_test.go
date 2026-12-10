package profiles_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestImplementsProfilesInterface(t *testing.T) {
	f, err := profiles.Build(facet.Deps{State: statetest.New(t)})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Profiles)
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	p := statetest.New(t)
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest})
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
	if _, err := s.Put(ctx, h, 0, one, "user:ada"); !errors.Is(err, rk.ErrConflict) {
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
	if _, err := s.Revision(ctx, h, 9); !errors.Is(err, rk.ErrNotFound) {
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

// TestRestore: a restore stores the earlier profile as the next revision,
// made by the caller, and answers not found for a revision it has not got.
func TestRestore(t *testing.T) {
	ctx := context.Background()
	p := statetest.New(t)
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	one := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "docker/engine", Config: map[string]any{"sysbox": true}}}}
	if _, err := s.Put(ctx, h, 0, one, "user:ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, h, 1, provision.Profile{Type: "nest", Settings: map[string]any{"timezone": "Europe/Berlin"}}, "user:bo"); err != nil {
		t.Fatal(err)
	}
	old, err := s.Revision(ctx, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Restore(ctx, h, 1, "user:cy")
	if err != nil || r.Revision != 3 || r.By != "user:cy" || !reflect.DeepEqual(r.Profile, old.Profile) {
		t.Fatalf("restore: %+v %v", r, err)
	}
	cur, err := s.Current(ctx, h)
	if err != nil || cur.Revision != 3 || !reflect.DeepEqual(cur.Profile, old.Profile) {
		t.Fatalf("current after restore: %+v %v", cur, err)
	}
	if _, err := s.Restore(ctx, h, 9, "user:cy"); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a revision it has not got: %v", err)
	}
	if cur, err := s.Current(ctx, h); err != nil || cur.Revision != 3 {
		t.Fatalf("current after a failed restore: %+v %v", cur, err)
	}
}

// TestRestoreSecrets: a restore keeps the secret values of the features it
// still lists and forgets those of the features it drops.
func TestRestoreSecrets(t *testing.T) {
	ctx := context.Background()
	p := statetest.New(t)
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	one := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "demo/thing", Config: map[string]any{}}}}
	if _, err := s.Put(ctx, h, 0, one, "user:ada"); err != nil {
		t.Fatal(err)
	}
	two := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "demo/thing", Config: map[string]any{}}, {Feature: "demo/other", Config: map[string]any{}}}}
	if _, err := s.Put(ctx, h, 1, two, "user:ada"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(ctx, h, "demo/thing", "token", "made-up-token", "user:ada", []string{"token"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(ctx, h, "demo/other", "key", "made-up-key", "user:ada", []string{"key"}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Restore(ctx, h, 1, "user:bo")
	if err != nil || r.Revision != 3 {
		t.Fatalf("restore: %+v %v", r, err)
	}
	full, err := s.Unseal(ctx, h, r.Profile)
	if err != nil || full.Features[0].SecretValues["token"] != "made-up-token" {
		t.Fatalf("the secret of a feature it still lists: %+v %v", full, err)
	}
	if names, err := s.SecretNames(ctx, h, "demo/other"); err != nil || len(names) != 0 {
		t.Fatalf("the secret of a feature it dropped is still there: %v %v", names, err)
	}
}

// TestPrune: the newest 50 revisions and the one last applied are kept.
func TestPrune(t *testing.T) {
	ctx := context.Background()
	p := statetest.New(t)
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	for rev := uint64(1); rev <= 55; rev++ {
		if _, err := s.Put(ctx, h, rev-1, provision.Profile{Type: "nest"}, "user:ada"); err != nil {
			t.Fatalf("put %d: %v", rev, err)
		}
		if rev == 2 {
			if err := s.SetApplied(ctx, h.ID, profiles.Applied{Revision: 2, OK: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, rev := range []uint64{1, 3, 4, 5} {
		if _, err := s.Revision(ctx, h, rev); !errors.Is(err, rk.ErrNotFound) {
			t.Fatalf("revision %d: %v", rev, err)
		}
	}
	for _, rev := range []uint64{2, 6, 55} {
		if _, err := s.Revision(ctx, h, rev); err != nil {
			t.Fatalf("revision %d: %v", rev, err)
		}
	}
	hist, err := s.History(ctx, h, 0, 0)
	if err != nil || len(hist) != 51 || hist[0].Revision != 55 || hist[len(hist)-1].Revision != 2 {
		t.Fatalf("history: %+v %v", hist, err)
	}
}

func TestStoreSecrets(t *testing.T) {
	ctx := context.Background()
	p := statetest.New(t)
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	one := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "demo/thing", Config: map[string]any{}}}}
	if _, err := s.Put(ctx, h, 0, one, "user:ada"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(ctx, h, "demo/thing", "token", "made-up-token", "user:ada", []string{"token"}); err != nil {
		t.Fatal(err)
	}
	// The record holds no value, and Unseal alone brings it back.
	cur, err := s.Current(ctx, h)
	if err != nil || cur.Profile.Features[0].Config["token"] != nil {
		t.Fatalf("the stored profile: %+v %v", cur, err)
	}
	full, err := s.Unseal(ctx, h, cur.Profile)
	if err != nil || full.Features[0].SecretValues["token"] != "made-up-token" {
		t.Fatalf("unseal: %+v %v", full, err)
	}
	if names, err := s.SecretNames(ctx, h, "demo/thing"); err != nil || !reflect.DeepEqual(names, []string{"token"}) {
		t.Fatalf("the names: %v %v", names, err)
	}
	// A name the feature does not declare, and a feature the profile does
	// not list, are refused.
	if err := s.SetSecret(ctx, h, "demo/thing", "other", "x", "user:ada", []string{"token"}); !errors.Is(err, rk.ErrInvalid) {
		t.Fatalf("an undeclared name: %v", err)
	}
	if err := s.SetSecret(ctx, h, "demo/other", "token", "x", "user:ada", []string{"token"}); !errors.Is(err, rk.ErrPrecondition) {
		t.Fatalf("a feature the profile does not list: %v", err)
	}
	// Another host does not see it.
	other, _ := p.Hosts().Create(ctx, rk.Host{Name: "anvil", Type: rk.HostNest})
	otherFull, err := s.Unseal(ctx, other, cur.Profile)
	if err != nil || len(otherFull.Features[0].SecretValues) != 0 {
		t.Fatalf("another host's profile unsealed this host's secret: %+v %v", otherFull, err)
	}
	// Clearing forgets it, and so does forgetting the host.
	if err := s.ClearSecret(ctx, h, "demo/thing", "token", []string{"token"}); err != nil {
		t.Fatal(err)
	}
	if names, err := s.SecretNames(ctx, h, "demo/thing"); err != nil || len(names) != 0 {
		t.Fatalf("after clearing: %v %v", names, err)
	}
	if err := s.SetSecret(ctx, h, "demo/thing", "token", "made-up-token", "user:ada", []string{"token"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(ctx, h); err != nil {
		t.Fatal(err)
	}
	if names, err := s.SecretNames(ctx, h, "demo/thing"); err != nil || len(names) != 0 {
		t.Fatalf("a forgotten host's secret is still there: %v %v", names, err)
	}
}
