package serve

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/state/statetest"
	"github.com/aiviarium/rookery/rookery/webbuild"
	"github.com/aiviarium/rookery/rookery/webfacet"
)

// A marker an upgrade left for another version is ignored, and removed:
// this start is not the one it was written for.
func TestWebMarkForAnotherVersionIsIgnored(t *testing.T) {
	dir := t.TempDir()
	marker, err := json.Marshal(webfacet.FollowMarker{Version: "2019.1.0", By: "user:ada", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(webfacet.FollowMarkerPath(dir), marker, 0o600); err != nil {
		t.Fatal(err)
	}
	st := &webbuild.Store{Dir: t.TempDir()}
	s := New(Options{State: statetest.New(t), Web: st, StateDir: dir, Version: "2.0.0"})
	s.followWebAfterUpgrade(context.Background())
	if _, err := os.Stat(webfacet.FollowMarkerPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("the marker is still there: %v", err)
	}
	if cur, err := st.Current(); err != nil || cur != "" {
		t.Fatalf("the hub serves %q (%v)", cur, err)
	}
}
