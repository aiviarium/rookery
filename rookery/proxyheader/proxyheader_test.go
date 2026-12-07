package proxyheader

import (
	"bufio"
	"net"
	"testing"
	"time"

	"github.com/pires/go-proxyproto"
)

// A header from a loopback source names the client.
func TestLoopbackHeaderNamesTheClient(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := Listen(raw)
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			got <- err.Error()
			return
		}
		defer c.Close()
		line, _ := bufio.NewReader(c).ReadString('\n')
		got <- c.RemoteAddr().String() + " " + line
	}()
	c, err := net.Dial("tcp", raw.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := Write(c, &net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 40000}); err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("hello\n"))
	select {
	case s := <-got:
		if s != "203.0.113.7:40000 hello\n" {
			t.Errorf("the listener saw %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was accepted")
	}
}

// A header is used from loopback and refused from any other source.
func TestOnlyLoopbackSendsHeaders(t *testing.T) {
	for _, tc := range []struct {
		from string
		want proxyproto.Policy
	}{
		{"127.0.0.1", proxyproto.USE},
		{"127.0.0.2", proxyproto.USE},
		{"::1", proxyproto.USE},
		{"192.0.2.10", proxyproto.REJECT},
		{"10.0.0.5", proxyproto.REJECT},
		{"2001:db8::5", proxyproto.REJECT},
	} {
		got, err := policy()(proxyproto.ConnPolicyOptions{Upstream: &net.TCPAddr{IP: net.ParseIP(tc.from), Port: 5000}})
		if err != nil || got != tc.want {
			t.Errorf("from %s: %v %v, want %v", tc.from, got, err, tc.want)
		}
	}
}

func TestTakesHeader(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.2:7443": true, "[::1]:7443": true, "192.0.2.1:7443": false,
		"hub.example:7443": false, "localhost:7443": false, "bad": false,
	} {
		if got := TakesHeader(addr); got != want {
			t.Errorf("TakesHeader(%q) = %v", addr, got)
		}
	}
}
