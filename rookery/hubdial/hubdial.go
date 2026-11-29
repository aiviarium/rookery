// Package hubdial is how rookery serve reaches its hub: it reads the hub's
// endpoints file, prefers the loopback endpoint (both run on the server),
// and dials WebTransport first, then WebSocket, checking the certificate
// by its pin. Each try has its own short deadline.
package hubdial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/transport/websocket"
	"github.com/aiviarium/sparrow/go/transport/webtransport"

	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

// TryTimeout bounds one dial of one endpoint.
const TryTimeout = 5 * time.Second

// FromDataDir returns a Dial that reads the endpoints file of the hub's
// data directory at each dial, so a hub restart with new ports is found.
func FromDataDir(dataDir string) hubctl.Dial {
	return New(func() (*hubserver.Endpoints, error) {
		e, err := hubserver.ReadEndpoints(dataDir)
		if err != nil {
			return nil, fmt.Errorf("the hub's endpoints (%s): %w; is rookery-hub running?", dataDir, err)
		}
		return e, nil
	})
}

// New returns a Dial over the endpoints endpoints returns at each dial. It
// tries the endpoint that worked last first, so a path that does not work
// (UDP blocked, say) costs one timeout, not one per connection.
func New(endpoints func() (*hubserver.Endpoints, error)) hubctl.Dial {
	var mu sync.Mutex
	var last string
	return func(ctx context.Context) (transport.Conn, error) {
		e, err := endpoints()
		if err != nil {
			return nil, err
		}
		mu.Lock()
		prefer := last
		mu.Unlock()
		c, u, err := dial(ctx, e, prefer)
		if err == nil {
			mu.Lock()
			last = u
			mu.Unlock()
		}
		return c, err
	}
}

// Dial dials the endpoints, loopback first, WebTransport before WebSocket.
func Dial(ctx context.Context, e *hubserver.Endpoints) (transport.Conn, error) {
	c, _, err := dial(ctx, e, "")
	return c, err
}

// dial tries prefer first, then loopback before others and WebTransport
// before WebSocket. Each try gets TryTimeout, or its share of what is left
// of ctx, so a blocked UDP path leaves time for the WebSocket.
func dial(ctx context.Context, e *hubserver.Endpoints, prefer string) (transport.Conn, string, error) {
	pin, err := tlspin.Parse(e.Pin)
	if err != nil {
		return nil, "", fmt.Errorf("the hub's pin: %w", err)
	}
	type try struct {
		url  string
		dial func(ctx context.Context, u string) (transport.Conn, error)
	}
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: tlspin.Config(pin), TLSHandshakeTimeout: TryTimeout}}
	var tries []try
	for _, u := range order(e.WebTransport) {
		tries = append(tries, try{u, func(ctx context.Context, u string) (transport.Conn, error) {
			return webtransport.Dial(ctx, u, &webtransport.DialOptions{TLSConfig: tlspin.Config(pin)})
		}})
	}
	for _, u := range order(e.WebSocket) {
		tries = append(tries, try{u, func(ctx context.Context, u string) (transport.Conn, error) {
			return websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: hc})
		}})
	}
	sort.SliceStable(tries, func(i, j int) bool { return tries[i].url == prefer && tries[j].url != prefer })
	var errs []error
	for i, t := range tries {
		d := TryTimeout
		if dl, ok := ctx.Deadline(); ok {
			if share := time.Until(dl) / time.Duration(len(tries)-i); share < d {
				d = share
			}
		}
		tctx, cancel := context.WithTimeout(ctx, d)
		c, err := t.dial(tctx, t.url)
		cancel()
		if err == nil {
			return c, t.url, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", t.url, err))
		if ctx.Err() != nil {
			break
		}
	}
	return nil, "", fmt.Errorf("cannot reach the hub: %w", errors.Join(errs...))
}

// order puts loopback URLs first, keeping the rest in order.
func order(urls []string) []string {
	out := append([]string(nil), urls...)
	sort.SliceStable(out, func(i, j int) bool { return loopback(out[i]) && !loopback(out[j]) })
	return out
}

func loopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
