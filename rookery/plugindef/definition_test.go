package plugindef_test

import (
	"os"
	"testing"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

// A definition stored before rookery.plugin@2, with the platform's fields
// (collections, webhooks and the rest, empty) still in it, decodes: the
// fields are tombstones now. testdata/docker-before-2.cbor is the docker
// plugin's definition as the release before evaluated it.
func TestDefinitionStoredBeforeDecodes(t *testing.T) {
	b, err := os.ReadFile("testdata/docker-before-2.cbor")
	if err != nil {
		t.Fatal(err)
	}
	d, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Feature("engine"); !ok {
		t.Fatalf("features: %+v", d.Features)
	}
	again, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugindef.DecodeDefinition(again); err != nil {
		t.Fatalf("encoded again: %v", err)
	}
}
