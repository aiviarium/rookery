package profiles

import (
	"slices"
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
)

// A Docker install recommends the Docker engine for a nest, not the Incus
// server, which can't make machines there (mono#234).
func TestDockerRecommendsTheEngineForANest(t *testing.T) {
	plain, docker := &profilesFacet{}, &profilesFacet{d: facet.Deps{Docker: true}}
	if got := plain.recommended(incusServerFeature, []string{"nest"}); !slices.Equal(got, []string{"nest"}) {
		t.Errorf("a host install's Incus server: %v", got)
	}
	if got := plain.recommended(dockerEngineFeature, nil); len(got) != 0 {
		t.Errorf("a host install's Docker engine: %v", got)
	}
	if got := docker.recommended(incusServerFeature, []string{"nest"}); len(got) != 0 {
		t.Errorf("a Docker install's Incus server: %v", got)
	}
	if got := docker.recommended(dockerEngineFeature, nil); !slices.Equal(got, []string{"nest"}) {
		t.Errorf("a Docker install's Docker engine: %v", got)
	}
	if got := docker.recommended("ws/desktop", []string{"workstation"}); !slices.Equal(got, []string{"workstation"}) {
		t.Errorf("another feature: %v", got)
	}
}
