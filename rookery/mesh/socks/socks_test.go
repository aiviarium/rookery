package socks_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/mesh/socks"
)

func TestProxiesByName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "hello "+r.Host) }))
	defer srv.Close()
	backend := strings.TrimPrefix(srv.URL, "http://")
	var asked string
	s, err := socks.Listen("127.0.0.1:0", func(ctx context.Context, network, addr string) (net.Conn, error) {
		asked = addr
		var d net.Dialer
		return d.DialContext(ctx, network, backend)
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pu, _ := url.Parse("socks5h://" + s.Addr())
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
	resp, err := c.Get("http://id.mesh.internal:8080/x")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "hello id.mesh.internal:8080" || asked != "id.mesh.internal:8080" {
		t.Fatalf("got %q, asked for %q", b, asked)
	}
}
