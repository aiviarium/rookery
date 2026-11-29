// Command bench runs the Sparrow side of spike 4 inside the containers:
//
//	bench hub ADDR                      hub on ADDR:4433 (QUIC) and ADDR:4434 (WebSocket); prints its
//	                                    certificate hash, registers node "bench"; runs until killed
//	bench node URL HASH                 node "bench" dials in (https:// WebTransport, ws:// WebSocket)
//	bench client URL HASH N MB [CREDIT] N unary calls and an MB MiB download through the hub; one JSON line
//	bench sink ADDR                     accept TCP on ADDR and send MB MiB to each connection (the baseline)
//	bench fetch ADDR MB                 read MB MiB from ADDR; one JSON line
//
// Flags come from the environment: QUIC_INITIAL (InitialPacketSize, 0 for quic-go's default, 1280).
package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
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

const (
	adminToken = "admin-token"
	aliceToken = "alice-token"
	nodeCred   = "bench-cred"
)

func quicConfig() *quic.Config {
	n, _ := strconv.Atoi(os.Getenv("QUIC_INITIAL"))
	return &quic.Config{InitialPacketSize: uint16(n), HandshakeIdleTimeout: 5 * time.Second,
		MaxIdleTimeout: 30 * time.Second, KeepAlivePeriod: 5 * time.Second}
}

func auth(scheme, tok string) *wire.Auth {
	return &wire.Auth{Scheme: scheme, Credentials: cbor.AppendText(nil, tok)}
}

func dialOpts(hash string) node.DialOptions {
	h, err := hex.DecodeString(hash)
	must(err)
	return node.DialOptions{CertHashes: [][]byte{h}, QUICConfig: quicConfig(), FallbackAfter: time.Hour}
}

func main() {
	ctx := context.Background()
	switch os.Args[1] {
	case "hub":
		addr := os.Args[2]
		dir, _ := os.MkdirTemp("", "hub")
		store, err := admin.OpenStore(dir)
		must(err)
		h, err := hub.New(hub.Options{Store: store,
			Bootstrap: []hub.Credential{{Token: adminToken, Principal: "user:admin"}},
			Tokens:    []hub.Credential{{Token: aliceToken, Principal: "user:alice"}},
			Logger:    slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))})
		must(err)
		cert, hash, err := webtransport.SelfSigned(addr)
		must(err)
		srv := webtransport.NewServer(webtransport.ServerOptions{TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}},
			CheckOrigin: func(*http.Request) bool { return true }, QUICConfig: quicConfig()})
		mux := http.NewServeMux()
		mux.Handle("/sparrow/wt", h.WebTransportHandler(srv))
		srv.WT.H3.Handler = mux
		pc, err := net.ListenPacket("udp", addr+":4433")
		must(err)
		go func() { must(srv.Serve(pc)) }()
		ln, err := net.Listen("tcp", addr+":4434")
		must(err)
		go func() { _ = http.Serve(ln, h.WebSocketHandler(func(*http.Request) bool { return true })) }()
		// Register node "bench" over WebSocket on loopback.
		n := node.New(node.Options{Auth: auth("bearer", adminToken)})
		must(n.Dial(ctx, "ws://"+addr+":4434/", node.DialOptions{}))
		c, err := admin.NewClient(n.Session(), "")
		must(err)
		must(c.SetSecret(ctx, "bench-1", []byte(nodeCred)))
		snap, err := c.Get(ctx)
		must(err)
		_, err = c.Commit(ctx, snap.Revision, &admin.Config{
			Nodes:      map[string]*admin.NodeConfig{"bench": {Link: admin.DialIn("bench-1")}},
			Extensions: map[string][]byte{hub.PolicyExtension: hub.EncodeGrants([]hub.Grant{{Principal: "user:alice", Facet: "bench", Level: hub.LevelUse}})},
		}, 0)
		must(err)
		n.Close()
		fmt.Println(hex.EncodeToString(hash))
		select {}
	case "node":
		n := benchNode()
		start := time.Now()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := n.Dial(ctx, os.Args[2], dialOpts(os.Args[3]))
		cancel()
		if err != nil {
			fmt.Printf("{\"dial\":%q}\n", err.Error())
			os.Exit(1)
		}
		fmt.Printf("{\"dial\":\"ok\",\"ms\":%d}\n", time.Since(start).Milliseconds())
		_ = n.Wait(context.Background())
	case "sink":
		ln, err := net.Listen("tcp", os.Args[2])
		must(err)
		buf := make([]byte, 256<<10)
		for {
			c, err := ln.Accept()
			must(err)
			go func() {
				defer c.Close()
				var mb int64
				_, _ = fmt.Fscan(c, &mb)
				for left := mb << 20; left > 0; left -= int64(len(buf)) {
					if _, err := c.Write(buf[:min(left, int64(len(buf)))]); err != nil {
						return
					}
				}
			}()
		}
	case "fetch":
		mb, _ := strconv.Atoi(os.Args[3])
		start := time.Now()
		c, err := net.Dial("tcp", os.Args[2])
		must(err)
		fmt.Fprintf(c, "%d\n", mb)
		n, err := io.Copy(io.Discard, c)
		must(err)
		el := time.Since(start)
		fmt.Printf("{\"mib\":%d,\"s\":%.3f,\"mib_s\":%.1f}\n", n>>20, el.Seconds(), float64(n)/(1<<20)/el.Seconds())
	case "client":
		url, hash := os.Args[2], os.Args[3]
		count, _ := strconv.Atoi(os.Args[4])
		mb, _ := strconv.Atoi(os.Args[5])
		var credit uint64
		if len(os.Args) > 6 {
			credit, _ = strconv.ParseUint(os.Args[6], 10, 64)
		}
		cli := node.New(node.Options{Auth: auth("bearer", aliceToken)})
		dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := cli.Dial(dctx, url, dialOpts(hash))
		cancel()
		must(err)
		fmt.Println(measure(ctx, cli, count, int64(mb)<<20, credit))
		cli.Close()
	}
}

func measure(ctx context.Context, cli *node.Node, n int, size int64, credit uint64) string {
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := cli.Call(ctx, "bench", "echo", []byte("x")); err == nil {
			break
		} else if time.Now().After(deadline) {
			must(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	lat := make([]time.Duration, 0, n)
	msg := make([]byte, 64)
	for range n {
		s := time.Now()
		_, err := cli.Call(ctx, "bench", "echo", msg)
		must(err)
		lat = append(lat, time.Since(s))
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	start := time.Now()
	var o *session.CallOptions
	if credit > 0 {
		o = &session.CallOptions{Credit: credit}
	}
	cc, err := cli.Open(ctx, "bench", "download", uint64(size), o)
	must(err)
	hs := sha256.New()
	got, err := io.Copy(hs, cc.Reader(0))
	must(err)
	must(cc.Wait(ctx))
	if got != size {
		must(fmt.Errorf("download: %d bytes", got))
	}
	el := time.Since(start)
	b, _ := json.Marshal(map[string]any{
		"p50_us": lat[n/2].Microseconds(), "p99_us": lat[n*99/100].Microseconds(),
		"mib": size >> 20, "s": el.Seconds(), "mib_s": float64(size) / (1 << 20) / el.Seconds()})
	return string(b)
}

func benchNode() *node.Node {
	b := node.NewFacet("bench", "1.0.0")
	svc := b.Service("Bench")
	svc.Method("echo", node.Bytes, node.Bytes, func(ctx context.Context, c *session.ServerCall) (any, error) { return c.Input() })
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
	n := node.New(node.Options{ID: "bench", Auth: auth("link", nodeCred)})
	_, err := n.Add(context.Background(), b.MustBuild())
	must(err)
	return n
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}
