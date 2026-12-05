package pluginsfacet

import (
	"strings"
	"testing"

	"github.com/aiviarium/rookery/platform/api/plugindef"
)

// Each declaration the platform keeps is refused on its own.
func TestPlatformPartsOfADefinition(t *testing.T) {
	for _, c := range []struct {
		name string
		def  plugindef.Definition
	}{
		{"collections", plugindef.Definition{Collections: []plugindef.CollectionDef{{Name: "notes"}}}},
		{"settings", plugindef.Definition{Settings: "Settings"}},
		{"kinds of space", plugindef.Definition{SpaceKinds: []plugindef.SpaceKindDef{{ID: "board"}}}},
		{"migrateData", plugindef.Definition{MigratesData: true}},
	} {
		why := platformParts(&c.def)
		if !strings.Contains(why, c.name) || !strings.Contains(why, PlatformPartsReason) {
			t.Errorf("%s: %q", c.name, why)
		}
	}
	if why := platformParts(&plugindef.Definition{}); why != "" {
		t.Errorf("an empty definition: %q", why)
	}
}
