package provisioners_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestImplementsProvisionersInterface(t *testing.T) {
	f, err := provisioners.Build(facet.Deps{State: statetest.New(t)})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Provisioners)
}
