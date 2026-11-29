package hosts_test

import (
	"testing"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
)

func TestImplementsHostsInterface(t *testing.T) {
	f, err := hosts.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Hosts)
}
