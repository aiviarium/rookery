// Package proxyheader carries a relayed client's address in PROXY protocol
// version 2 headers (rookery.network.relay.relayed_proxy_header).
//
// A first-party relay's link end forwards every relayed TCP connection to
// the edge's loopback listeners and starts it with a header naming the
// client. rookery serve's listeners on ports 80 and 443 take such a header
// from a loopback source only, and refuse a connection that brings one
// from anywhere else (rookery.network.relay.relayed_web_source). A
// connection handed on to the hub's loopback listener starts with a header
// of its own, so the hub sees the client too
// (rookery.network.relay.relayed_web_to_hub).
package proxyheader

import (
	"net"
	"net/netip"
	"time"

	"github.com/pires/go-proxyproto"
)

// headerTimeout bounds the wait for a header on a loopback connection.
const headerTimeout = 10 * time.Second

// loopback are the sources a header is taken from.
var loopback = []string{"127.0.0.0/8", "::1/128"}

// Listen wraps l: a connection from a loopback source may start with a
// header, whose client address then is the connection's RemoteAddr; one
// from any other source that starts with a header is closed.
func Listen(l net.Listener) net.Listener {
	return &proxyproto.Listener{Listener: l, ConnPolicy: policy(), ReadHeaderTimeout: headerTimeout}
}

// policy uses a header from a loopback source and refuses one from any
// other.
func policy() proxyproto.ConnPolicyFunc {
	p, err := proxyproto.PolicyFromRanges(loopback, proxyproto.USE, proxyproto.REJECT)
	if err != nil {
		panic(err) // loopback is constant
	}
	return p
}

// TakesHeader says the listener at addr (host:port) takes headers: a
// literal loopback address, as the hub's listeners on the edge are when a
// relay carries it (sparrow.reference_server.proxy_protocol_loopback).
func TakesHeader(addr string) bool {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.IsLoopback()
}

// Write starts dst with a header naming client as the source.
func Write(dst net.Conn, client net.Addr) error {
	src, ok := client.(*net.TCPAddr)
	if !ok {
		ap, err := netip.ParseAddrPort(client.String())
		if err != nil {
			return err
		}
		src = net.TCPAddrFromAddrPort(ap)
	}
	_, err := proxyproto.HeaderProxyFromAddrs(2, src, dst.RemoteAddr()).WriteTo(dst)
	return err
}
