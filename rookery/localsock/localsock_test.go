package localsock_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/localsock"
)

func socketDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "rk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestAllowedPeer(t *testing.T) {
	te := testenv.New(t)
	o := te.ServeOptions()
	o.SocketPath = filepath.Join(socketDir(t), "rookery.sock")
	o.LocalUIDs = []uint32{uint32(os.Getuid())}
	te.Serve(o, true)
	n, err := localsock.Dial(context.Background(), o.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if n.Session().PeerFacet("rookery.local") == nil || n.Session().PeerFacet("rookery.hosts") == nil {
		t.Fatal("the local socket lacks rookery.local or rookery.hosts")
	}
}

func TestRefusedPeer(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root is always let in")
	}
	te := testenv.New(t)
	o := te.ServeOptions()
	o.SocketPath = filepath.Join(socketDir(t), "rookery.sock")
	te.Serve(o, true)
	start := time.Now()
	_, err := localsock.Dial(context.Background(), o.SocketPath)
	if err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("refusal took %v", d)
	}
}

func TestNoSocket(t *testing.T) {
	_, err := localsock.Dial(context.Background(), filepath.Join(socketDir(t), "none.sock"))
	if err == nil || !strings.Contains(err.Error(), "rookery serve running") {
		t.Fatalf("err %v", err)
	}
}

func TestStatus(t *testing.T) {
	te := testenv.New(t)
	o := te.ServeOptions()
	o.SocketPath = filepath.Join(socketDir(t), "rookery.sock")
	o.LocalUIDs = []uint32{uint32(os.Getuid())}
	te.Serve(o, true)
	st, err := localsock.GetStatus(context.Background(), o.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Leader || !st.Linked || st.Revision == 0 || st.Version != "test" || st.LeaderSince == nil {
		t.Fatalf("status %+v", st)
	}
}
