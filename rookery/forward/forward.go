// Package forward joins local TCP connections to a port on a host's
// loopback through the hub: each connection is one call of the host's
// Network.connect (rookery.host@1), a byte stream each way. The hub lets
// the call through for those with use on the host, and rookeryd only to a
// port an applied feature declares.
package forward

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// CallTimeout bounds Network.ports.
const CallTimeout = 20 * time.Second

// Port is a port a host's features declare, as Network.ports lists it.
type Port struct {
	Feature, Name, Label, Protocol string
	Port                           uint64
}

// Ports lists the ports a host's facet reaches through Network.connect.
func Ports(ctx context.Context, n *node.Node, facet string) ([]Port, error) {
	t, err := types(n, facet)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(ctx, facet, "Network.ports", nil)
	if err != nil {
		return nil, err
	}
	l, _ := res.([]any)
	out := make([]Port, 0, len(l))
	for _, x := range l {
		f, _ := t.Fields("ForwardPort", x)
		out = append(out, Port{Feature: sval.String(f, "feature"), Name: sval.String(f, "name"), Label: sval.String(f, "label"),
			Protocol: sval.String(f, "protocol"), Port: sval.Uint(f, "port")})
	}
	return out, nil
}

func types(n *node.Node, facet string) (*sval.Types, error) {
	s := n.Session()
	if s == nil {
		return nil, errors.New("not connected to the hub")
	}
	f := s.PeerFacet(facet)
	if f == nil {
		return nil, fmt.Errorf("the hub lists no facet %s for you", facet)
	}
	return sval.New(f), nil
}

// Conn joins c to port on the host of facet until either side ends, and
// closes c. An error before any byte moved is the call's: the port is
// not declared, nothing listens on it, or the caller has no grant.
func Conn(ctx context.Context, n *node.Node, facet string, port uint64, c net.Conn) error {
	defer c.Close()
	t, err := types(n, facet)
	if err != nil {
		return err
	}
	in, err := t.Struct("PortConnect", map[string]any{"port": port, "data": value.Token(1)})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The call lasts as long as the connection: its context is ctx.
	cc, err := n.Open(ctx, facet, "Network.connect", in, nil)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		// What the local side sends, then its end; a failed write means
		// the call ended, which the read below reports.
		w := cc.Writer(ctx, 1)
		if _, err := io.Copy(w, c); err == nil {
			_ = w.Close()
		}
	}()
	// The output is a byte stream itself, token 0.
	_, err = io.Copy(c, cc.Reader(0))
	if tc, ok := c.(*net.TCPConn); ok && err == nil {
		_ = tc.CloseWrite()
	}
	cancel()
	_ = c.SetDeadline(time.Now())
	wg.Wait()
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// Serve accepts connections on ln and joins each to port on the host of
// facet, until ctx ends or ln is closed. failed hears of each connection
// that could not be joined.
func Serve(ctx context.Context, ln net.Listener, n *node.Node, facet string, port uint64, failed func(error)) error {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go func() {
			if err := Conn(ctx, n, facet, port, c); err != nil && failed != nil && ctx.Err() == nil {
				failed(err)
			}
		}()
	}
}

// Denied reports whether err is the host's or the hub's refusal.
func Denied(err error) bool {
	c := session.Code(err)
	return c == status.PermissionDenied || c == status.Unauthenticated
}
