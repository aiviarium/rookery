package spike

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/transport/webtransport"
	"github.com/aiviarium/sparrow/go/wire"
)

// Hub is an in-process Sparrow hub serving WebTransport on a packet
// connection and WebSocket on a stream listener, both on the overlay.
type Hub struct {
	H        *hub.Hub
	WT       *webtransport.Server
	WS       *http.Server
	CertHash []byte
	WTURL    string
	WSURL    string
	dir      string
}

const (
	AdminToken = "admin-token"
	AliceToken = "alice-token"
	NodeCred   = "bench-cred"
)

// StartHub starts a hub. host is the address put in the URLs.
func StartHub(pc net.PacketConn, ln net.Listener, host string, wtPort, wsPort int) (*Hub, error) {
	dir, err := os.MkdirTemp("", "spike-hub")
	if err != nil {
		return nil, err
	}
	store, err := admin.OpenStore(dir)
	if err != nil {
		return nil, err
	}
	h, err := hub.New(hub.Options{
		Store:     store,
		Bootstrap: []hub.Credential{{Token: AdminToken, Principal: "user:admin"}},
		Tokens:    []hub.Credential{{Token: AliceToken, Principal: "user:alice"}},
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		return nil, err
	}
	cert, hash, err := webtransport.SelfSigned(host)
	if err != nil {
		return nil, err
	}
	srv := webtransport.NewServer(webtransport.ServerOptions{
		TLSConfig:   &tls.Config{Certificates: []tls.Certificate{cert}},
		CheckOrigin: func(*http.Request) bool { return true },
		QUICConfig:  QUICConfig(),
	})
	mux := http.NewServeMux()
	mux.Handle("/sparrow/wt", h.WebTransportHandler(srv))
	srv.WT.H3.Handler = mux
	go func() { _ = srv.Serve(pc) }()
	ws := &http.Server{Handler: h.WebSocketHandler(func(*http.Request) bool { return true })}
	go func() { _ = ws.Serve(ln) }()
	return &Hub{H: h, WT: srv, WS: ws, CertHash: hash, dir: dir,
		WTURL: fmt.Sprintf("https://%s:%d/sparrow/wt", host, wtPort),
		WSURL: fmt.Sprintf("ws://%s:%d/", host, wsPort)}, nil
}

// Close stops the hub.
func (h *Hub) Close() {
	h.H.Close(2 * time.Second)
	_ = h.WT.Close()
	_ = h.WS.Close()
	_ = os.RemoveAll(h.dir)
}

// QUICConfig is the QUIC configuration of both ends. InitialPacketSize is
// what a 1280-byte link leaves for UDP: 1280 - 20 (IPv4) - 8 (UDP). quic-go
// starts at 1280 otherwise, which does not fit (see the README).
func QUICConfig() *quic.Config {
	return &quic.Config{InitialPacketSize: 1252, MaxIdleTimeout: 30 * time.Second, KeepAlivePeriod: 5 * time.Second}
}

// Dialer is how a node or client reaches the hub: over the user-space
// stack, or over the host's network (real Nebula with TUN).
type Dialer struct {
	DialUDP func(ctx context.Context, addr string) (net.PacketConn, net.Addr, error)
	DialTCP func(ctx context.Context, addr string) (net.Conn, error)
}

// Options returns node.DialOptions for url.
func (d Dialer) Options(h *Hub, binding string) (string, node.DialOptions) {
	o := node.DialOptions{CertHashes: [][]byte{h.CertHash}, QUICConfig: QUICConfig()}
	if d.DialUDP != nil {
		o.DialAddr = func(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			pc, ra, err := d.DialUDP(ctx, addr)
			if err != nil {
				return nil, err
			}
			c, err := quic.DialEarly(ctx, pc, ra, tc, qc)
			if err != nil {
				_ = pc.Close()
			}
			return c, err
		}
	}
	if d.DialTCP != nil {
		o.HTTPClient = &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) { return d.DialTCP(ctx, addr) },
		}}
	}
	if binding == "websocket" {
		return h.WSURL, o
	}
	return h.WTURL, o
}

// RegisterNode commits a document with dial-in node "bench" and grants
// alice use of it.
func (h *Hub) RegisterNode(ctx context.Context, d Dialer) error {
	url, o := d.Options(h, "websocket")
	n := node.New(node.Options{Auth: Bearer(AdminToken)})
	defer n.Close()
	if err := n.Dial(ctx, url, o); err != nil {
		return err
	}
	c, err := admin.NewClient(n.Session(), "")
	if err != nil {
		return err
	}
	if err := c.SetSecret(ctx, "bench-1", []byte(NodeCred)); err != nil {
		return err
	}
	snap, err := c.Get(ctx)
	if err != nil {
		return err
	}
	_, err = c.Commit(ctx, snap.Revision, &admin.Config{
		Nodes:      map[string]*admin.NodeConfig{"bench": {Link: admin.DialIn("bench-1")}},
		Extensions: map[string][]byte{hub.PolicyExtension: hub.EncodeGrants([]hub.Grant{{Principal: "user:alice", Facet: "bench", Level: hub.LevelUse}})},
	}, 0)
	return err
}

// BenchNode builds node "bench": echo (unary), and download (n bytes).
func BenchNode() (*node.Node, error) {
	b := node.NewFacet("bench", "1.0.0")
	svc := b.Service("Bench")
	svc.Method("echo", node.Bytes, node.Bytes, func(ctx context.Context, c *session.ServerCall) (any, error) {
		return c.Input()
	})
	chunk := make([]byte, 256<<10)
	for i := range chunk {
		chunk[i] = byte(i * 7)
	}
	svc.Method("download", node.Uint, node.ByteStream(), func(ctx context.Context, c *session.ServerCall) (any, error) {
		in, err := c.Input()
		if err != nil {
			return nil, err
		}
		w := c.Writer(ctx, 0)
		for left := int(in.(uint64)); left > 0; {
			k := min(left, len(chunk))
			if _, err := w.Write(chunk[:k]); err != nil {
				return nil, err
			}
			left -= k
		}
		return nil, w.Close()
	})
	n := node.New(node.Options{ID: "bench", Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, NodeCred)}})
	if _, err := n.Add(context.Background(), b.MustBuild()); err != nil {
		return nil, err
	}
	return n, nil
}

// Bearer is a bearer credential.
func Bearer(tok string) *wire.Auth {
	return &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, tok)}
}
