//go:build linux

package hostd_test

import (
	"context"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

// edge serves the test hub on loopback as an edge would: QUIC on a UDP
// port and WebSocket on the TCP port of the same number, unless noQUIC
// leaves the UDP port bound but unserved, as a network that drops UDP
// does. It returns the hub's URL, its TCP port and the pin.
func edge(t *testing.T, e *testenv.Env, noQUIC bool) (string, string, string) {
	t.Helper()
	for range 20 {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := pc.LocalAddr().(*net.UDPAddr).Port
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoa(port)))
		if err != nil {
			_ = pc.Close()
			continue
		}
		var pin []byte
		if noQUIC {
			t.Cleanup(func() { _ = pc.Close() })
			dead, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			pin = e.ServeOver(ln, dead, "localhost")
		} else {
			pin = e.ServeOver(ln, pc, "localhost")
		}
		return "https://localhost:" + itoa(port), itoa(port), hex.EncodeToString(pin)
	}
	t.Fatal("no free port pair")
	return "", "", ""
}

func itoa(n int) string { return strconv.Itoa(n) }

// TestJoin: an admin invites a host through rookery.hosts; the host makes
// its key, redeems the invite at the hub's edge for its link credential
// (no mesh, no Nebula), Rookery takes the node the hub's enrolment added
// into its records, and rookeryd links over QUIC as host.<id>.
// rookery.hosts reports it online, and Host.status says how it links.
func TestJoin(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	hub, port, pin := edge(t, e, false)
	o := e.ServeOptions()
	o.EdgeURL = hub
	o.HubPin = func() (string, error) { return pin, nil }
	e.Serve(o, true)

	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees rookery.hosts", func() bool { return testenv.Sees(ada, "rookery.hosts") })
	ht := sval.New(ada.Session().PeerFacet("rookery.hosts"))
	ctx, cancel := context.WithTimeout(e.Ctx, 40*time.Second)
	defer cancel()
	res, err := ada.Call(ctx, "rookery.hosts", "Hosts.invite", ht.MustStruct("HostInviteRequest", map[string]any{"name": "studio",
		"type": ht.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{"env": "test"}}))
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ht.Fields("HostInvited", res)
	iv, _ := ht.Fields("Invite", inv["invite"])
	hi, _ := ht.Fields("HostInfo", inv["host"])
	token := sval.String(iv, "token")
	if ht.EnumName(hi["state"]) != "pending" || !strings.HasPrefix(token, "rkhost1.") {
		t.Fatalf("invited: %v %q", hi, token)
	}
	if js := sval.String(inv, "joinScript"); !strings.HasSuffix(js, " | sudo sh -s -- host "+token) {
		t.Fatalf("joinScript: %q", js)
	}

	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	link := hubclient.LinkOptions{WebSocketPort: port}
	start := time.Now()
	id, err := hostd.Join(ctx, token, hostd.JoinOptions{Layout: l, Hostname: "studio", Link: link})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("joined in %v", time.Since(start).Round(time.Millisecond))
	hid := hi["id"].(value.UUID)
	if id.Node() != "host."+hex.EncodeToString(hid[:]) || id.Hub != hub || id.Pin != pin {
		t.Fatalf("identity: %+v", id)
	}
	for _, f := range []string{l.Key, l.Credential, l.Identity} {
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if f != l.Identity && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s is %v", f, fi.Mode())
		}
	}
	if b, _ := os.ReadFile(l.Key); !strings.HasPrefix(string(b), "mldsa65-ed25519 ") {
		t.Fatal("the host's key is not mldsa65-ed25519")
	}
	if _, err := hostd.Join(ctx, token, hostd.JoinOptions{Layout: l, Link: link}); err == nil || !strings.Contains(err.Error(), "enrolled already") {
		t.Fatalf("an enrolled host joined again: %v", err)
	}
	// The token works once: a fresh machine with it is refused, and
	// leaves nothing behind.
	other := hostd.SingleLayout(t.TempDir())
	if _, err := hostd.Join(ctx, token, hostd.JoinOptions{Layout: other, Link: link}); err == nil {
		t.Fatal("a used invite enrolled a second machine")
	}
	if _, err := os.Stat(other.Identity); err == nil {
		t.Fatal("a failed join left host.json")
	}
	cred, _ := os.ReadFile(l.Credential)
	e.Eventually("Rookery records the enrolled host's link with its credential", func() bool {
		hl, err := e.State.HubLinks().Get(e.Ctx, id.Node())
		return err == nil && strings.HasPrefix(hl.SecretName, "enr-") && string(hl.Credential) == string(cred)
	})

	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: e.Log, Link: link,
		BackoffMin: 10 * time.Millisecond, BackoffMax: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	rctx, stop := context.WithCancel(e.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(rctx) }()
	defer func() { stop(); <-done }()
	e.Eventually("rookery.hosts says it is online", func() bool {
		res, err := ada.Call(ctx, "rookery.hosts", "Hosts.get", hid)
		f, _ := ht.Fields("HostInfo", res)
		return err == nil && ht.EnumName(f["state"]) == "online"
	})
	t.Logf("online %v after the invite", time.Since(start).Round(time.Millisecond))
	e.Eventually("ada sees the host", func() bool { return testenv.Sees(ada, id.Node()) })
	hf := sval.New(ada.Session().PeerFacet(id.Node()))
	res, err = ada.Call(ctx, id.Node(), "Host.status", nil)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := hf.Fields("HostStatus", res)
	lk, err := hf.Fields("HostLink", st["link"])
	if err != nil || lk["hub"] != hub || lk["transport"] != hubclient.TransportQUIC || sval.String(lk, "group") == "" {
		t.Fatalf("link: %v %v", lk, err)
	}
	// Commits after the enrolment keep the node.
	snap, err := e.Admin().Get(ctx)
	if err != nil || snap.Config.Nodes[id.Node()] == nil {
		t.Fatalf("the slice lost the enrolled node: %v", err)
	}
}

// TestLinkFallsBackToWebSocket: where UDP does not get through, the host
// links over WebSocket once QUIC has not connected in time, and says so in
// its status.
func TestLinkFallsBackToWebSocket(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	hub, port, pin := edge(t, e, true)
	pinBytes, _ := hex.DecodeString(pin)
	ctx, cancel := context.WithTimeout(e.Ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	l, err := hubclient.DialLink(ctx, hub, pinBytes, hubclient.LinkOptions{QUICTimeout: 300 * time.Millisecond, WebSocketPort: port})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Conn.Close(0, "done")
	if l.Transport != hubclient.TransportWebSocket || !strings.HasPrefix(l.URL, "wss://localhost:"+port+"/") {
		t.Fatalf("linked over %s at %s", l.Transport, l.URL)
	}
	if took := time.Since(start); took < 300*time.Millisecond {
		t.Fatalf("WebSocket before QUIC had its time: %v", took)
	}
	// A key that is not the pin is refused on both transports.
	wrong := make([]byte, 32)
	if _, err := hubclient.DialLink(ctx, hub, wrong, hubclient.LinkOptions{QUICTimeout: 300 * time.Millisecond, WebSocketPort: port}); err == nil || !strings.Contains(err.Error(), "pin") {
		t.Fatalf("a wrong pin: %v", err)
	}
}

// TestSingleMachineJoinsItself: a single-machine install takes the machine
// itself as its one host, with an invite that names the local hub, and
// refuses a second (rookery.topology.single_machine_hosts).
func TestSingleMachineJoinsItself(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	hub, port, pin := edge(t, e, false)
	o := e.ServeOptions()
	o.Single, o.HubURL = true, hub
	o.HubPin = func() (string, error) { return pin, nil }
	e.Serve(o, true)

	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees rookery.hosts", func() bool { return testenv.Sees(ada, "rookery.hosts") })
	ht := sval.New(ada.Session().PeerFacet("rookery.hosts"))
	ctx, cancel := context.WithTimeout(e.Ctx, 40*time.Second)
	defer cancel()
	invite := func(name string) (string, error) {
		res, err := ada.Call(ctx, "rookery.hosts", "Hosts.invite", ht.MustStruct("HostInviteRequest", map[string]any{"name": name,
			"type": ht.Enum("HostType.workstation"), "features": []any{}, "labels": map[string]any{}}))
		if err != nil {
			return "", err
		}
		inv, _ := ht.Fields("HostInvited", res)
		iv, _ := ht.Fields("Invite", inv["invite"])
		return sval.String(iv, "token"), nil
	}
	token, err := invite("studio")
	if err != nil {
		t.Fatal(err)
	}
	id, err := hostd.Join(ctx, token, hostd.JoinOptions{Layout: hostd.SingleLayout(t.TempDir()), Hostname: "studio",
		Link: hubclient.LinkOptions{WebSocketPort: port}})
	if err != nil {
		t.Fatal(err)
	}
	if id.Hub != hub || id.Pin != pin {
		t.Fatalf("the host enrolled at %s with the pin %s, not the local hub", id.Hub, id.Pin)
	}
	if _, err := invite("bench"); err == nil || !strings.Contains(err.Error(), "more hosts need a server install") {
		t.Fatalf("a second host's invite: %v", err)
	}
}
