package hubctl_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

func listLen(t *testing.T, b []byte) int {
	t.Helper()
	n, err := cbor.NewDecoder(b).ArrayHead()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// With a long history of earlier documents, the published list holds the
// current ones and only the earlier ones a facet claims.
func TestPublishedListHoldsOnlyClaimedEarlierDocuments(t *testing.T) {
	base := interfaces.Host.Interface()
	var history []*schema.Interface
	hashes := map[int][]byte{}
	for i := range 300 {
		p := *base
		p.Version = fmt.Sprintf("1.0.%d", i)
		h, err := p.Hash()
		if err != nil {
			t.Fatal(err)
		}
		hashes[i] = h
		history = append(history, &p)
	}
	all := interfaces.All()

	none, err := hubctl.PublishedList(all, history, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := listLen(t, none); n != len(all) {
		t.Fatalf("with no claims the list holds %d documents, want the %d current ones", n, len(all))
	}

	claimed := hubctl.Claims{}
	claimed.Add(hashes[7])
	claimed.Add(hashes[250])
	claimed.Add([]byte("a hash of no document"))
	got, err := hubctl.PublishedList(all, history, claimed)
	if err != nil {
		t.Fatal(err)
	}
	if n := listLen(t, got); n != len(all)+2 {
		t.Fatalf("the list holds %d documents, want the current ones and 2", n)
	}
	d := cbor.NewDecoder(got)
	n, _ := d.ArrayHead()
	versions := map[string]bool{}
	for range n {
		b, err := d.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		doc, err := interfaces.DecodeList(append(cbor.AppendArrayHead(nil, 1), cbor.AppendBytes(nil, b)...))
		if err != nil {
			t.Fatal(err)
		}
		versions[doc[0].Version] = true
	}
	if !versions["1.0.7"] || !versions["1.0.250"] || versions["1.0.8"] {
		t.Fatalf("documents published: claimed ones missing or others present")
	}
}

// With no node linked, the document the bootstrap commits fits in one
// message of the least size a peer must take.
func TestBootstrapCommitFitsAMessage(t *testing.T) {
	e := testenv.New(t)
	p := e.Backend.Open()
	if _, err := hubctl.EnsureLink(e.Ctx, p, hubctl.RookeryNode); err != nil {
		t.Fatal(err)
	}
	d, err := hubctl.Desired(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	size := len(admin.EncodeValidateRequest(0, d))
	t.Logf("the bootstrap commit is %d bytes of %d", size, wire.DefaultMaxMessageSize)
	// Room is left for the earlier documents of the hosts that will link.
	if limit := wire.DefaultMaxMessageSize / 2; size > limit {
		t.Fatalf("the bootstrap commit is %d bytes, over half of the %d a message may hold", size, wire.DefaultMaxMessageSize)
	}
}
