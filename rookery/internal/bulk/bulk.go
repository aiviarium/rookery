// Package bulk is how Rookery's byte-stream calls (blobs, endpoints,
// pushed binaries) get enough flow-control credit to fill a long path such
// as the mesh. Sparrow's defaults, 64 KiB on the shared lane and 1 MiB on
// a leased stream, cap a stream at credit / RTT: about 20 MiB/s at a 50 ms
// round trip with 1 MiB. With Credit it is about 160 MiB/s.
package bulk

import (
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/wire"
)

// Credit is the initial credit of a byte stream, each way.
const Credit = 8 << 20

// CallOptions are the options of a byte-stream call: a leased stream, and
// Credit for what the callee sends.
func CallOptions() *session.CallOptions {
	return &session.CallOptions{Lane: session.LaneLeased, Credit: Credit}
}

// Configure raises a session's lease credit to Credit, for what the peer
// sends on a leased stream (an upload); it fits node.Options.Session.
// Other params are kept.
func Configure(c *session.Config) {
	if v, ok := c.Params.Get(wire.ParamLeaseCredit); !ok || v < Credit {
		c.Params.Set(wire.ParamLeaseCredit, Credit)
	}
}
