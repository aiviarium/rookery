package scale

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/wire"
)

// Sizes runs the test for each node count in SPIKE_NODES (default 300).
func sizes() []int {
	s := os.Getenv("SPIKE_NODES")
	if s == "" {
		s = "300"
	}
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

const (
	adminTok = "admin"
	opsTok   = "ops"   // group:ops, sees every facet
	aliceTok = "alice" // sees the first 10 hosts
	opsN     = 20      // client sessions that see everything
	aliceN   = 20      // client sessions that see 10 hosts
)

func auth(scheme, tok string) *wire.Auth {
	return &wire.Auth{Scheme: scheme, Credentials: cbor.AppendText(nil, tok)}
}

func heap() float64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapInuse) / (1 << 20)
}

func ids(n int) []string {
	out := make([]string, n)
	for i := range out {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		out[i] = hex.EncodeToString(b)
	}
	return out
}

func TestScale(t *testing.T) {
	for _, n := range sizes() {
		t.Run(fmt.Sprintf("nodes=%d", n), func(t *testing.T) { run(t, n) })
	}
}

func run(t *testing.T, n int) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	base := heap()
	dir := t.TempDir()
	store, err := admin.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := hub.New(hub.Options{
		Store:     store,
		Bootstrap: []hub.Credential{{Token: adminTok, Principal: "user:admin"}},
		Tokens: []hub.Credential{
			{Token: opsTok, Principal: "user:ops", Groups: []string{"group:ops"}},
			{Token: aliceTok, Principal: "user:alice"},
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(5 * time.Second)
	dial := func(n *node.Node, trusted bool) error {
		c, s := mem.Pipe(mem.Options{})
		go h.ServeConn(ctx, s)
		return n.Connect(ctx, c, trusted)
	}

	adm := node.New(node.Options{Auth: auth("bearer", adminTok)})
	defer adm.Close()
	if err := dial(adm, false); err != nil {
		t.Fatal(err)
	}
	ac, err := admin.NewClient(adm.Session(), "")
	if err != nil {
		t.Fatal(err)
	}
	hosts := ids(n)
	start := time.Now()
	for i, id := range hosts {
		if err := ac.SetSecret(ctx, "host-"+strconv.Itoa(i), []byte("cred-"+id)); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d SetSecret calls: %v", n, time.Since(start).Round(time.Millisecond))

	grants := func(alice int) []hub.Grant {
		g := []hub.Grant{{Principal: "group:ops", Facet: "*", Level: hub.LevelManage}}
		for _, id := range hosts[:alice] {
			g = append(g, hub.Grant{Principal: "user:alice", Facet: "host." + id, Level: hub.LevelUse},
				hub.Grant{Principal: "user:alice", Facet: "host." + id + ".*", Level: hub.LevelUse})
		}
		return g
	}
	doc := func(alice int, extra ...hub.Grant) *admin.Config {
		nodes := map[string]*admin.NodeConfig{}
		for i, id := range hosts {
			nodes["host."+id] = &admin.NodeConfig{Link: admin.DialIn("host-" + strconv.Itoa(i))}
		}
		return &admin.Config{Nodes: nodes, Extensions: map[string][]byte{hub.PolicyExtension: hub.EncodeGrants(append(grants(alice), extra...))}}
	}
	commit := func(cfg *admin.Config) time.Duration {
		snap, err := ac.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s := time.Now()
		if _, err := ac.Commit(ctx, snap.Revision, cfg, 0); err != nil {
			t.Fatalf("commit: %v %v", err, admin.ProblemsOf(err))
		}
		return time.Since(s)
	}
	d := commit(doc(10))
	docBytes := doc(10).Encode()
	t.Logf("first commit (%d nodes, %d grants, document %d bytes): %v", n, len(grants(10)), len(docBytes), d.Round(time.Millisecond))

	// The nodes, built before they connect, so their own heap is known.
	h0 := heap()
	nodes := make([]*node.Node, n)
	for i, id := range hosts {
		nodes[i] = node.New(node.Options{ID: "host." + id, Auth: auth("link", "cred-"+id), Session: quiet})
		for _, f := range hostFacets(id) {
			if _, err := nodes[i].Add(ctx, f); err != nil {
				t.Fatal(err)
			}
		}
	}
	nodeHeap := heap() - h0
	sz, _ := nodes[0].Schema().Encode()
	t.Logf("one node's schema (3 facets): %d bytes; %d nodes built: %.1f MiB heap", len(sz), n, nodeHeap)

	start = time.Now()
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	errs := make(chan error, n)
	for _, nd := range nodes {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := dial(nd, true); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	t.Logf("%d nodes connected (32 at a time): %v", n, time.Since(start).Round(time.Millisecond))
	defer func() {
		for _, nd := range nodes {
			nd.Close()
		}
	}()
	hubNodes := heap() - base - nodeHeap
	t.Logf("heap with the hub and %d connected nodes, minus the nodes' own: %.1f MiB (%.0f KiB per node)", n, hubNodes, hubNodes*1024/float64(n))

	// Clients.
	h1 := heap()
	var ops, alice []*node.Node
	var hs []time.Duration
	for range opsN {
		c := node.New(node.Options{Auth: auth("bearer", opsTok), Session: quiet})
		s := time.Now()
		if err := dial(c, false); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { return c.Session().PeerFacet("host."+hosts[n-1]) != nil })
		hs = append(hs, time.Since(s))
		ops = append(ops, c)
		defer c.Close()
	}
	for range aliceN {
		c := node.New(node.Options{Auth: auth("bearer", aliceTok), Session: quiet})
		if err := dial(c, false); err != nil {
			t.Fatal(err)
		}
		alice = append(alice, c)
		defer c.Close()
	}
	sort.Slice(hs, func(i, j int) bool { return hs[i] < hs[j] })
	full, _ := ops[0].Session().PeerSchema().Schema().Encode()
	part, _ := alice[0].Session().PeerSchema().Schema().Encode()
	clientHeap := heap() - h1
	t.Logf("schema for a principal who sees everything: %d facets, %d bytes (%.1f KiB per node); alice (10 hosts): %d facets, %d bytes",
		len(ops[0].Session().PeerSchema().Schema().Facets), len(full), float64(len(full))/1024/float64(n), len(alice[0].Session().PeerSchema().Schema().Facets), len(part))
	t.Logf("handshake of an ops client to the full schema: p50 %v max %v", hs[len(hs)/2].Round(time.Microsecond), hs[len(hs)-1].Round(time.Microsecond))
	t.Logf("heap for %d ops and %d alice client sessions (both ends): %.1f MiB (%.0f KiB per ops session, roughly)", opsN, aliceN, clientHeap, clientHeap*1024/float64(opsN+aliceN))
	s := time.Now()
	sc, _ := h.SchemaFor("user:ops", []string{"group:ops"})
	b, _ := sc.Encode()
	t.Logf("hub.SchemaFor(ops) and Encode: %v, %d bytes", time.Since(s).Round(time.Microsecond), len(b))

	// Commits that change grants.
	seen := func(cs []*node.Node, id string, want bool) func() bool {
		return func() bool {
			for _, c := range cs {
				if (c.Session().PeerFacet("host."+id) != nil) != want {
					return false
				}
			}
			return true
		}
	}
	timed := func(label string, cfg *admin.Config, done func() bool) {
		s := time.Now()
		d := commit(cfg)
		waitFor(t, done)
		t.Logf("%-58s commit %8v, every session updated after %8v", label, d.Round(time.Microsecond), time.Since(s).Round(time.Microsecond))
	}
	timed("alice gets 10 more hosts (20 alice sessions change)", doc(20), seen(alice, hosts[19], true))
	timed("alice loses them again", doc(10), seen(alice, hosts[19], false))
	timed("a grant to bob, who has no session (no view changes)", doc(10, hub.Grant{Principal: "user:bob", Facet: "host." + hosts[0], Level: hub.LevelUse}), func() bool { return true })
	everythingBut := doc(10)
	var g []hub.Grant
	for _, id := range hosts[1:] {
		g = append(g, hub.Grant{Principal: "group:ops", Facet: "host." + id, Level: hub.LevelManage}, hub.Grant{Principal: "group:ops", Facet: "host." + id + ".*", Level: hub.LevelManage})
	}
	everythingBut.Extensions[hub.PolicyExtension] = hub.EncodeGrants(append(g, grants(10)[1:]...))
	timed(fmt.Sprintf("ops loses one host (%d grants; 20 ops sessions change)", len(g)+20), everythingBut, seen(ops, hosts[0], false))
	timed("ops gets it back (one '*' grant)", doc(10), seen(ops, hosts[0], true))

	// A node publishes a new facet; the hub relays it to every session
	// that sees it before acking the node.
	b2 := node.NewFacet("host."+hosts[5]+".svc.extra", "1.0.0")
	b2.Service("Extra").Method("ping", node.Unit, node.Unit, func(context.Context, *session.ServerCall) (any, error) { return nil, nil })
	s = time.Now()
	if _, err := nodes[5].Add(ctx, b2.MustBuild()); err != nil {
		t.Fatal(err)
	}
	t.Logf("a node adds a facet; acked after relaying to 20 ops and 20 alice sessions: %v", time.Since(s).Round(time.Microsecond))
	t.Logf("heap at the end: %.1f MiB, goroutines %d", heap()-base, runtime.NumGoroutine())
}

func quiet(c *session.Config) {}

func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(200 * time.Microsecond)
	}
}
