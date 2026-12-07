package upgrade

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
)

// The edge and mesh-removal actions change server.json and install again
// from its answers, then wait for health; a failed install puts the edge
// change back.
func TestNetworkActions(t *testing.T) {
	w := newWorld(t)
	write := func(c config.Server) {
		t.Helper()
		if err := config.Write(w.l.ServerFile, c, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func() *config.Server {
		t.Helper()
		c, err := config.ReadServer(w.l.ServerFile)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	hub := config.Hub{Listen: []string{"127.0.0.1:7443"}, Bootstrap: config.Bootstrap{Principal: "user:rookery-bootstrap", CredentialFile: "/d/secrets/bootstrap"}}
	write(config.Server{DataDir: "/d", Hub: hub, Install: &config.Install{Address: "192.0.2.10", Private: true}, Mesh: &config.ServerMesh{Network: "10.42.0.0/16"}})
	var got []install.Answers
	removed := 0
	var fail error
	o := Options{Layout: w.l, Version: "1.0.0", System: w.sys, HealthEvery: 1,
		Healthy:    func(context.Context, string) error { return nil },
		RemoveMesh: func(context.Context) error { removed++; return nil },
		Reinstall: func(_ context.Context, a install.Answers, out io.Writer) error {
			got = append(got, a)
			fmt.Fprintln(out, "Rookery is installed.")
			return fail
		}}

	o.Request = Request{ID: "e1", Action: ActionEdge, EdgeAddress: "203.0.113.7"}
	st, err := Apply(context.Background(), o)
	if err != nil || st.State != Done {
		t.Fatalf("%+v %v", st, err)
	}
	c := read()
	if c.Install.EdgeAddress != "203.0.113.7" || c.Install.Private || len(got) != 1 || got[0].EdgeAddress != "203.0.113.7" || c.Mesh == nil {
		t.Fatalf("server.json %+v, installs %+v", c.Install, got)
	}

	// A failed install puts server.json back.
	fail = errors.New("the proxy did not start")
	o.Request = Request{ID: "e2", Action: ActionEdge, EdgeAddress: "198.51.100.9"}
	if st, _ := Apply(context.Background(), o); st.State != Failed {
		t.Fatalf("%+v", st)
	}
	if c := read(); c.Install.EdgeAddress != "203.0.113.7" {
		t.Fatalf("server.json kept %s", c.Install.EdgeAddress)
	}
	fail = nil

	o.Request = Request{ID: "m1", Action: ActionRemoveMesh}
	if st, err := Apply(context.Background(), o); err != nil || st.State != Done {
		t.Fatalf("%+v %v", st, err)
	}
	if c := read(); c.Mesh != nil || removed != 1 {
		t.Fatalf("mesh %+v, removed %d", c.Mesh, removed)
	}
	// Again: there is no mesh, and nothing is installed.
	n := len(got)
	if st, _ := Apply(context.Background(), o); st.State != Done || len(got) != n || removed != 1 {
		t.Fatalf("%+v installs %d removed %d", st, len(got), removed)
	}
	b, _ := os.ReadFile(w.l.LogFile())
	if len(b) == 0 {
		t.Fatal("no log")
	}
}

// The unit takes a network request only with an address for the edge.
func TestNetworkRequests(t *testing.T) {
	w := newWorld(t)
	if err := os.MkdirAll(w.l.RequestDir, 0o750); err != nil {
		t.Fatal(err)
	}
	c := Channel{L: w.l}
	for _, tc := range []struct {
		r  Request
		ok bool
	}{
		{Request{ID: "a", Action: ActionEdge, EdgeAddress: "203.0.113.7"}, true},
		{Request{ID: "b", Action: ActionEdge, EdgeAddress: "$(reboot)"}, false},
		{Request{ID: "c", Action: ActionRemoveMesh}, true},
		{Request{ID: "d", Action: "format-disk"}, false},
	} {
		if err := c.Ask(tc.r); err != nil {
			t.Fatal(err)
		}
		if _, err := readRequest(w.l); (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc.r, err)
		}
	}
}
