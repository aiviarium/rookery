package pluginmanager_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
)

func manifest(t *testing.T, id string) *plugindef.Manifest {
	t.Helper()
	m, err := plugindef.ParseManifest([]byte(`{"id":"` + id + `","name":"X","version":"1.0.0","entry":{"definition":"plugin.heron"}}`))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The manager keeps records and counts each enabled plugin as running.
func TestManager(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st := pluginmanager.NewMemoryStore()
	m := pluginmanager.New(pluginmanager.Options{Store: st})

	if _, err := m.Install(ctx, pluginmanager.Install{Dir: t.TempDir(), Manifest: manifest(t, "board"), Definition: &plugindef.Definition{}}); err != nil {
		t.Fatal(err)
	}
	if got := m.Active(); !slices.Equal(got, []string{"board"}) {
		t.Fatalf("active after install: %v", got)
	}
	if _, err := m.SetEnabled(ctx, "board", false); err != nil || len(m.Active()) != 0 {
		t.Fatalf("after disable: %v, %v", m.Active(), err)
	}
	if _, err := m.SetEnabled(ctx, "board", true); err != nil || len(m.Active()) != 1 {
		t.Fatalf("after enable: %v, %v", m.Active(), err)
	}
	if err := m.Uninstall(ctx, "board"); err != nil || len(m.Active()) != 0 {
		t.Fatalf("uninstall: %v, %v", m.Active(), err)
	}
}
