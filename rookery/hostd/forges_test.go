//go:build linux

package hostd_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/hostd"
)

// TestForges keeps the host's facet name and its registration: rookeryd
// serves host.<id>.forges, which answers through the agent's CLIs.
func TestForges(t *testing.T) {
	h := start(t)
	if got, want := hostd.ForgesFacet(h.name), h.name+".forges"; got != want {
		t.Fatalf("the facet's name: %q, want %q", got, want)
	}
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	if _, err := h.ada.Call(ctx, hostd.ForgesFacet(h.name), "Forges.accounts", nil); err != nil {
		t.Fatalf("Forges.accounts: %v", err)
	}
}
