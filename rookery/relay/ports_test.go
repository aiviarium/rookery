package relay

import (
	"slices"
	"testing"
)

// The hub port is forwarded once, also when it is 80 or 443, which are
// forwarded anyway.
func TestPortsListenedOnce(t *testing.T) {
	for _, c := range []struct {
		hub  int
		want []int
	}{
		{7443, []int{80, 443, 7443}},
		{80, []int{80, 443}},
		{443, []int{80, 443}},
	} {
		o := Options{HubPort: c.hub}
		o.defaults()
		if !slices.Equal(o.TCPPorts, c.want) {
			t.Errorf("hub port %d: TCP ports %v, want %v", c.hub, o.TCPPorts, c.want)
		}
	}
}
