package hostd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/pipe"

	"github.com/aiviarium/rookery/rookery/internal/bulk"
)

// HandshakeTimeout bounds a local session's handshake.
const HandshakeTimeout = 10 * time.Second

func (d *Daemon) listenLocal() (*pipe.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(d.layout.Socket), 0o755); err != nil {
		return nil, err
	}
	// Anyone may connect; each connection is let in by its peer's uid.
	return pipe.Listen(d.layout.Socket, &pipe.ListenOptions{Mode: 0o666})
}

// localCaller is who a local peer is: root manages the host, the agent
// and the operator use it, and no one else gets in. In single mode the
// peer that runs as rookeryd's own account manages it.
func (d *Daemon) localCaller(cred pipe.PeerCred) (*caller, bool) {
	c := &caller{Local: true, UID: cred.UID, PID: cred.PID}
	if cred.UID == uint32(os.Getuid()) && (d.layout.Single || cred.UID == 0) {
		c.Principal, c.Manage = "local:"+accountByUID(cred.UID), true
		return c, true
	}
	if cred.UID == 0 {
		c.Principal, c.Manage = "local:root", true
		return c, true
	}
	for _, role := range []string{"agent", "operator"} {
		if a, err := d.resolve(role); err == nil && a.UID == cred.UID {
			c.Principal = "local:" + a.Name
			return c, true
		}
	}
	return nil, false
}

func (d *Daemon) serveLocal(ctx context.Context, ln *pipe.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() == nil {
				d.log.Warn("the local socket stopped", "err", err)
			}
			return
		}
		cred, ok := conn.Peer()
		var c *caller
		if ok {
			c, ok = d.localCaller(cred)
		}
		if !ok {
			d.log.Warn("refused a local connection", "uid", cred.UID, "pid", cred.PID)
			go func() {
				_ = conn.Close(status.PermissionDenied, "only root, the agent and the operator may use rookeryd's socket")
			}()
			continue
		}
		go d.serveConn(ctx, conn, c)
	}
}

// serveConn serves one local session: the host's facet for the peer, and
// the services the peer's program answers.
func (d *Daemon) serveConn(ctx context.Context, conn *pipe.Conn, c *caller) {
	f, err := d.facet(func(*session.ServerCall) (*caller, error) { return c, nil })
	if err != nil {
		d.log.Error("the local facet", "err", err)
		_ = conn.Close(status.Internal, "rookeryd cannot serve")
		return
	}
	n := node.New(node.Options{ID: d.Node(), SchemaName: d.Node() + "-local", Logger: d.log, Session: bulk.Configure, Version: d.o.Version})
	if _, err := n.Add(ctx, f); err != nil {
		d.log.Error("the local facet", "err", err)
		_ = conn.Close(status.Internal, "rookeryd cannot serve")
		return
	}
	hctx, cancel := context.WithTimeout(ctx, HandshakeTimeout)
	err = n.Serve(hctx, conn, nil)
	cancel()
	if err != nil {
		d.log.Debug("a local handshake failed", "err", err)
		return
	}
	sess := n.Session()
	if sess == nil {
		return
	}
	d.services.attach(ctx, sess, c)
	select {
	case <-sess.Done():
	case <-ctx.Done():
		n.Close()
	}
}

// DialLocal opens a session on rookeryd's socket, as box and services
// do, publishing facets (a service's). It checks that root, or the
// caller's own account, serves the socket.
func DialLocal(ctx context.Context, path string, facets ...*node.Facet) (*node.Node, error) {
	ctx, cancel := context.WithTimeout(ctx, HandshakeTimeout)
	defer cancel()
	conn, err := pipe.DialUnix(ctx, path, nil)
	if err != nil {
		return nil, fmt.Errorf("rookeryd's socket %s: %w; is rookeryd running? (systemctl status rookeryd)", path, err)
	}
	if cred, ok := conn.Peer(); ok && cred.UID != 0 && cred.UID != uint32(os.Getuid()) {
		_ = conn.Close(status.PermissionDenied, "unexpected server")
		return nil, fmt.Errorf("the socket %s is served by uid %d, not by root", path, cred.UID)
	}
	n := node.New(node.Options{Session: bulk.Configure})
	for _, f := range facets {
		if _, err := n.Add(ctx, f); err != nil {
			return nil, err
		}
	}
	// rookeryd is trusted: it names the principal of the calls it relays.
	if err := n.Connect(ctx, conn, true); err != nil {
		_ = conn.Close(status.Cancelled, "handshake failed")
		return nil, fmt.Errorf("rookeryd's socket %s ended the handshake: %w", path, err)
	}
	return n, nil
}

// LocalFacet is the host's facet on a session with rookeryd.
func LocalFacet(n *node.Node) string {
	s := n.Session()
	if s == nil {
		return ""
	}
	st := s.PeerSchema()
	if st == nil {
		return ""
	}
	for _, f := range st.Schema().Facets {
		if strings.HasPrefix(f.Name, "host.") && !strings.Contains(f.Name, ".svc.") {
			return f.Name
		}
	}
	return ""
}
