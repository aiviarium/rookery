package config

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
)

// An anonymous session is taken on a listener that doesn't sign in (loopback,
// and the mesh while it is kept) and refused on one that does (the edge, and
// a relay's source), for a server that keeps a mesh and one that doesn't
// (rookery.network.edge.no_anonymous_on_edge).
func TestAnonymousSessionsOnlyOffTheEdge(t *testing.T) {
	const edge = "192.0.2.10:7443"
	for _, mesh := range []bool{false, true} {
		name := "no mesh"
		if mesh {
			name = "mesh"
		}
		t.Run(name, func(t *testing.T) {
			// The install's hub section keeps anonymous sessions on for
			// the listeners that don't sign in (install serverConfig).
			h := &Hub{Listen: []string{"127.0.0.1:7443"}, Names: []string{"hub.example.test"}, Anonymous: true,
				Edge: &HubEdge{Name: "hub.example.test", Listen: []string{edge}, Relays: []string{"192.0.2.12"}}}
			if mesh {
				// The mesh's listener stands in for the overlay address,
				// where a mesh host joins.
				h.Listen = []string{"192.0.2.11:7443"}
			}
			s, err := h.Sparrow(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if !s.Anonymous {
				t.Fatal("anonymous sessions are off: the loopback and mesh listeners need them")
			}
			if len(s.SignInFrom) != 1 || s.SignInFrom[0] != "192.0.2.12" {
				t.Fatalf("signInFrom = %v: a relay's sessions must sign in", s.SignInFrom)
			}
			signedIn, open := 0, 0
			for _, l := range s.Listen {
				if want := l.Addr == edge; l.SignIn != want {
					t.Errorf("the listener at %s: signIn = %v, want %v", l.Addr, l.SignIn, want)
				}
				srv := newHubServer(t, l.SignIn)
				err := dialAnonymous(srv.URL)
				switch {
				case l.SignIn && err == nil:
					t.Errorf("an anonymous session got in on the sign-in listener at %s", l.Addr)
				case l.SignIn:
					signedIn++
				case err != nil:
					t.Errorf("anonymous on %s: %v", l.Addr, err)
				default:
					open++
				}
			}
			if signedIn == 0 || open == 0 {
				t.Fatalf("listeners %+v: %d sign in and %d don't", s.Listen, signedIn, open)
			}
		})
	}
}

// newHubServer serves a hub's WebSocket endpoint on a local address, signing
// in when signIn is set, as the sparrow hub does for a listener.
func newHubServer(t *testing.T, signIn bool) *httptest.Server {
	t.Helper()
	store, err := admin.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, err := hub.New(hub.Options{Store: store, Anonymous: true,
		Bootstrap: []hub.Credential{{Token: "adm", Principal: "user:admin"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(time.Second) })
	mux := http.NewServeMux()
	mux.Handle("/sparrow/ws", h.WebSocketHandler(nil))
	var handler http.Handler = mux
	if signIn {
		handler = hub.SignInOnly(handler)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

// dialAnonymous opens a session without a credential.
func dialAnonymous(base string) error {
	n := node.New(node.Options{})
	defer n.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return n.Dial(ctx, "ws://"+strings.TrimPrefix(base, "http://")+"/sparrow/ws", node.DialOptions{})
}

// A PROXY header is expected on an edge listener only when the edge takes
// one: the relay's link end sends it to the loopback listener it forwards
// to (rookery.network.relay.relayed_proxy_header).
func TestEdgeProxyProtocol(t *testing.T) {
	const edge = "127.0.0.2:7443"
	h := &Hub{Listen: []string{"127.0.0.1:7443"}, Names: []string{"hub.example.test"},
		Edge: &HubEdge{Name: "hub.example.test", Listen: []string{edge}, ProxyProtocol: true}}
	s, err := h.Sparrow(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var edgeSeen bool
	for _, l := range s.Listen {
		if want := l.Addr == edge; l.ProxyProtocol != want {
			t.Errorf("the listener at %s: proxyProtocol = %v, want %v", l.Addr, l.ProxyProtocol, want)
		}
		edgeSeen = edgeSeen || l.Addr == edge
	}
	if !edgeSeen {
		t.Fatalf("no edge listener: %+v", s.Listen)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"proxyProtocol":true`) {
		t.Fatalf("the edge listener has no proxyProtocol: %s", b)
	}
}
