//go:build linux

package hostd_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/forward"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

// echo is a service on the loopback that answers each line in capitals.
func echo(t *testing.T) uint64 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if _, err := io.WriteString(c, strings.ToUpper(l)); err != nil {
						return
					}
				}
			}()
		}
	}()
	return uint64(ln.Addr().(*net.TCPAddr).Port)
}

// TestForward reaches a port a feature declares through the hub, as
// rookery forward does, and nothing else.
func TestForward(t *testing.T) {
	fake := &fakeansible.Ansible{}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = fake })
	port, other := echo(t), echo(t)

	// Before an apply declares it, the port is refused.
	ctx, cancel := context.WithTimeout(h.e.Ctx, 20*time.Second)
	defer cancel()
	if ps, err := forward.Ports(ctx, h.ada, h.name); err != nil || len(ps) != 0 {
		t.Fatalf("ports before an apply: %v %v", ps, err)
	}
	if err := roundTrip(ctx, h, port); session.Code(err) != status.PermissionDenied {
		t.Fatalf("an undeclared port: %v", err)
	}

	b := bundle(t, provision.Profile{Type: provision.TypeWorkstation, Features: []provision.FeatureUse{{Feature: "demo/other"}}}, 1)
	b.Features[0].Feature.Ports = []plugindef.Port{{Port: port, Name: "echo", Label: "Echo", Protocol: "tcp"}}
	if res, err := h.applyBundle(t, b, b.Data, 1, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	ps, err := forward.Ports(ctx, h.ada, h.name)
	if err != nil || len(ps) != 1 || ps[0] != (forward.Port{Feature: "demo/other", Name: "echo", Label: "Echo", Protocol: "tcp", Port: port}) {
		t.Fatalf("ports: %v %v", ps, err)
	}
	if err := roundTrip(ctx, h, port); err != nil {
		t.Fatal(err)
	}
	// The record keeps the ports over a restart.
	h.restart()
	h.e.Eventually("the host is back", func() bool {
		ps, err := forward.Ports(ctx, h.ada, h.name)
		return err == nil && len(ps) == 1
	})
	if err := roundTrip(ctx, h, port); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
	// Another port on the loopback stays out of reach.
	if err := roundTrip(ctx, h, other); session.Code(err) != status.PermissionDenied {
		t.Fatalf("an undeclared port: %v", err)
	}
	// Without a grant on the host there is no call at all.
	mo := h.e.Client(testenv.MemberToken)
	in := sval.New(h.ada.Session().PeerFacet(h.name)).MustStruct("PortConnect", map[string]any{"port": port})
	if _, err := mo.Call(ctx, h.name, "Network.connect", in); err == nil {
		t.Fatal("a member without a grant connected")
	}
}

// roundTrip forwards a local listener to port and sends a line through.
func roundTrip(ctx context.Context, h *host, port uint64) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	failed := make(chan error, 1)
	go func() {
		_ = forward.Serve(ctx, ln, h.ada, h.name, port, func(err error) { failed <- err })
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := io.WriteString(c, "through the hub\n"); err != nil {
		return err
	}
	got := make(chan string, 1)
	go func() {
		l, _ := bufio.NewReader(c).ReadString('\n')
		got <- l
	}()
	select {
	case l := <-got:
		if l != "THROUGH THE HUB\n" {
			select {
			case err := <-failed:
				return err
			case <-time.After(5 * time.Second):
				return io.ErrUnexpectedEOF
			}
		}
		return nil
	case err := <-failed:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
