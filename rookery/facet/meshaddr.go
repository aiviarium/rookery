package facet

import (
	"context"
	"encoding/hex"
	"net/netip"
	"sync"
	"time"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
)

// hostAddrs keeps the addresses hosts reported for themselves. An address
// does not change while the host keeps its certificate, so it is asked once.
var hostAddrs sync.Map // [16]byte → netip.Addr

// HostMeshAddress is a host's address on the mesh: its allocation, or, for
// a host with none on record (the server's own host holds the control
// address), what its rookeryd says while it is connected. The zero Addr
// when neither knows.
func (d Deps) HostMeshAddress(ctx context.Context, id [16]byte) netip.Addr {
	if d.Platform != nil {
		owner := api.MeshOwner{Kind: api.MeshOwnerHost, ID: hex.EncodeToString(id[:])}
		if a, err := d.Platform.Mesh().Address(ctx, owner); err == nil && a.Address.IsValid() {
			return a.Address
		}
	}
	if v, ok := hostAddrs.Load(id); ok {
		return v.(netip.Addr)
	}
	a := d.askHostAddress(ctx, id)
	if a.IsValid() {
		hostAddrs.Store(id, a)
	}
	return a
}

func (d Deps) askHostAddress(ctx context.Context, id [16]byte) netip.Addr {
	n, err := d.HubNode()
	if err != nil {
		return netip.Addr{}
	}
	nodeID := authority.HostNode(id)
	s := n.Session()
	if s == nil {
		return netip.Addr{}
	}
	pf := s.PeerFacet(nodeID)
	if pf == nil {
		return netip.Addr{}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := n.Call(ctx, nodeID, "Mesh.status", nil)
	if err != nil {
		return netip.Addr{}
	}
	f, err := sval.New(pf).Fields("MeshStatus", out)
	if err != nil {
		return netip.Addr{}
	}
	a := sval.String(f, "address")
	if p, err := netip.ParsePrefix(a); err == nil {
		return p.Addr()
	}
	if ad, err := netip.ParseAddr(a); err == nil {
		return ad
	}
	return netip.Addr{}
}
