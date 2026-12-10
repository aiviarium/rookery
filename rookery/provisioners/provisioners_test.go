package provisioners_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

func TestImplementsProvisionersInterface(t *testing.T) {
	f, err := provisioners.Build(facet.Deps{State: storetest.New(t)})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Provisioners)
}
