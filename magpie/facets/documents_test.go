package facets_test

import (
	"context"
	"testing"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/magpie/api"
	"github.com/aiviarium/rookery/magpie/api/apitest"
	"github.com/aiviarium/rookery/magpie/data"
	"github.com/aiviarium/rookery/magpie/documents"
	"github.com/aiviarium/rookery/magpie/facets"
	"github.com/aiviarium/rookery/magpie/interfaces"
	"github.com/aiviarium/rookery/magpie/interfaces/conform"
)

func TestDocumentsImplementsInterface(t *testing.T) {
	docs, err := documents.New(documents.Options{Platform: apitest.NewFake().Open(), Data: nopDocumentsData{}})
	if err != nil {
		t.Fatal(err)
	}
	fs, err := facets.Build(facets.Deps{Platform: apitest.NewFake().Open(), Documents: docs,
		Caller: func(context.Context, *session.ServerCall) api.Actor { return api.System }})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.Def.Name == "magpie.documents" {
			conform.AssertImplements(t, f, interfaces.Documents)
			return
		}
	}
	t.Fatal("no magpie.documents")
}

// nopDocumentsData installs the declarations and nothing else: the
// conformance test only builds the facet.
type nopDocumentsData struct{ data.Storage }

func (nopDocumentsData) Install(context.Context, string, data.Declarations) error { return nil }
