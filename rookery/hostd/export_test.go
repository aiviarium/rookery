//go:build linux

package hostd

import (
	"context"

	"github.com/aiviarium/sparrow/go/transport"
)

// DialHubForTest dials the hub of host.json once, for the fallback order
// test.
func (d *Daemon) DialHubForTest(ctx context.Context) (transport.Conn, error) { return d.dialHub(ctx) }
