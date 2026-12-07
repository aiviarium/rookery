package config

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// A relayed edge, whose listener is on the loopback RelayBind address,
// takes PROXY headers; an edge reached directly does not. The setting is
// derived from the address, and an older server.json that stored it still
// reads (rookery.network.relay.relayed_proxy_header).
func TestEdgeProxyProtocol(t *testing.T) {
	for _, tc := range []struct {
		name string
		edge string
		old  bool
		want bool
	}{
		{"relayed", "127.0.0.2:7443", false, true},
		{"direct", "192.0.2.10:7443", false, false},
		{"stored in an older file", "127.0.0.2:7443", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			edge := map[string]any{"name": "hub.example.test", "listen": []string{tc.edge}}
			if tc.old {
				edge["proxyProtocol"] = true
			}
			b, err := json.Marshal(map[string]any{
				"dataDir": dir,
				"hub": map[string]any{
					"listen":    []string{"127.0.0.1:7443"},
					"bootstrap": map[string]string{"principal": "user:admin", "credentialFile": "cred"},
					"edge":      edge,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "server.json")
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := ReadServer(path)
			if err != nil {
				t.Fatal(err)
			}
			s, err := c.Hub.Sparrow(dir)
			if err != nil {
				t.Fatal(err)
			}
			var edgeSeen bool
			for _, l := range s.Listen {
				if l.Addr != tc.edge {
					continue
				}
				edgeSeen = true
				if l.ProxyProtocol != tc.want {
					t.Errorf("the listener at %s: proxyProtocol = %v, want %v", l.Addr, l.ProxyProtocol, tc.want)
				}
			}
			if !edgeSeen {
				t.Fatalf("no edge listener: %+v", s.Listen)
			}
		})
	}
}
