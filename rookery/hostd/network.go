//go:build linux

package hostd

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
)

// ConnectTimeout bounds dialing a port or an endpoint.
const ConnectTimeout = 10 * time.Second

func interfaceAddrs() map[string][]string {
	out := map[string][]string{}
	ifs, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, i := range ifs {
		as, _ := i.Addrs()
		for _, a := range as {
			out[i.Name] = append(out[i.Name], a.String())
		}
	}
	return out
}

type sock struct {
	addr  netip.Addr
	port  uint16
	proto string
	inode string
}

// sockets reads the listening sockets from /proc/net.
func sockets() []sock {
	var out []sock
	for _, f := range []struct{ file, proto, state string }{{"tcp", "tcp", "0A"}, {"tcp6", "tcp", "0A"}, {"udp", "udp", "07"}, {"udp6", "udp", "07"}} {
		b, err := os.ReadFile("/proc/net/" + f.file)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n")[1:] {
			p := strings.Fields(l)
			if len(p) < 10 || p[3] != f.state {
				continue
			}
			h, port, ok := strings.Cut(p[1], ":")
			if !ok {
				continue
			}
			raw, err := hex.DecodeString(h)
			if err != nil {
				continue
			}
			// The kernel writes each 32-bit word in host order (little
			// endian here).
			for i := 0; i+4 <= len(raw); i += 4 {
				raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
			}
			a, ok := netip.AddrFromSlice(raw)
			if !ok {
				continue
			}
			n, _ := strconv.ParseUint(port, 16, 16)
			out = append(out, sock{addr: a.Unmap(), port: uint16(n), proto: f.proto, inode: p[9]})
		}
	}
	return out
}

// owners maps socket inodes to the names of the programs holding them.
func owners() map[string]string {
	out := map[string]string{}
	procs, _ := os.ReadDir("/proc")
	for _, p := range procs {
		if _, err := strconv.Atoi(p.Name()); err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", p.Name(), "fd"))
		if err != nil {
			continue
		}
		var comm string
		for _, fd := range fds {
			t, err := os.Readlink(filepath.Join("/proc", p.Name(), "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(t, "socket:[") {
				continue
			}
			if comm == "" {
				b, _ := os.ReadFile(filepath.Join("/proc", p.Name(), "comm"))
				comm = strings.TrimSpace(string(b))
			}
			out[strings.TrimSuffix(strings.TrimPrefix(t, "socket:["), "]")] = comm
		}
	}
	return out
}

func (d *Daemon) listeners(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	ss := sockets()
	who := owners()
	sort.Slice(ss, func(i, j int) bool {
		if ss[i].port != ss[j].port {
			return ss[i].port < ss[j].port
		}
		return ss[i].addr.Less(ss[j].addr)
	})
	out := []any{}
	seen := map[string]bool{}
	for _, s := range ss {
		k := fmt.Sprintf("%s/%s/%d", s.proto, s.addr, s.port)
		if seen[k] {
			continue
		}
		seen[k] = true
		f := map[string]any{"address": s.addr.String(), "port": uint64(s.port), "protocol": d.t.Enum("Protocol." + s.proto)}
		if p := who[s.inode]; p != "" {
			f["process"] = p
		}
		out = append(out, d.t.MustStruct("Listener", f))
	}
	return out, nil
}

// relay answers the call with a byte stream joined to conn: what the
// caller sends goes to conn, what conn sends comes back.
func (d *Daemon) relay(ctx context.Context, call *session.ServerCall, conn net.Conn, in any) (any, error) {
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if tok, ok := in.(value.Token); ok {
		go func() {
			r := call.Reader(uint64(tok))
			buf := make([]byte, readChunk)
			for {
				n, err := r.ReadContext(ctx, buf)
				if n > 0 {
					if _, werr := conn.Write(buf[:n]); werr != nil {
						cancel()
						return
					}
				}
				if err != nil {
					if tc, ok := conn.(*net.TCPConn); ok && err == io.EOF {
						_ = tc.CloseWrite()
					} else {
						cancel()
					}
					return
				}
			}
		}()
	}
	go func() {
		<-ctx.Done()
		_ = conn.SetDeadline(time.Now())
	}()
	// The output is a byte stream itself: token 0, no response first.
	w := call.Writer(ctx, 0)
	if _, err := io.Copy(w, conn); err != nil && ctx.Err() == nil {
		return nil, err
	}
	return nil, w.Close()
}

// forwardPort is a port an applied feature declares.
type forwardPort struct {
	feature string
	plugindef.Port
}

// forwardPorts are the ports the features of the last good apply
// declare, which Network.connect reaches.
func (d *Daemon) forwardPorts() []forwardPort {
	var out []forwardPort
	for _, a := range d.appliedFeatures() {
		for _, p := range a.f.Ports {
			out = append(out, forwardPort{feature: a.id(), Port: p})
		}
	}
	return out
}

func (d *Daemon) ports(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	out := []any{}
	for _, p := range d.forwardPorts() {
		out = append(out, d.t.MustStruct("ForwardPort", map[string]any{"feature": p.feature, "port": p.Port.Port, "name": p.Name,
			"label": p.Label, "protocol": p.Protocol}))
	}
	return out, nil
}

// connectPort joins the caller to a port on the loopback that a feature
// declares: a service there that listens on 127.0.0.1 only is reached
// by those with use on the host, through the hub, and by nobody else.
func (d *Daemon) connectPort(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "PortConnect")
	if err != nil {
		return nil, err
	}
	port := sval.Uint(f, "port")
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("%w: a port is from 1 to 65535", errInvalid)
	}
	declared := false
	for _, p := range d.forwardPorts() {
		declared = declared || p.Port.Port == port
	}
	if !declared {
		return nil, fmt.Errorf("%w: no feature applied on this host declares port %d (Network.ports lists those that do)", errDenied, port)
	}
	dctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	var dl net.Dialer
	conn, err := dl.DialContext(dctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.FormatUint(port, 10)))
	if err != nil {
		return nil, fmt.Errorf("%w: nothing answers on port %d: %v", errUnavailable, port, err)
	}
	return d.relay(ctx, call, conn, f["data"])
}

// dialable reports whether an address is on a network of the host's own
// interfaces, and not loopback, link-local (where cloud metadata is),
// multicast or unspecified.
func dialable(a netip.Addr) bool {
	a = a.Unmap()
	if a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified() ||
		a.IsInterfaceLocalMulticast() {
		return false
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := i.Addrs()
		for _, x := range as {
			pfx, err := netip.ParsePrefix(x.String())
			if err != nil {
				continue
			}
			bits := pfx.Bits()
			if pfx.Addr().Is4() && bits < 8 || pfx.Addr().Is6() && bits < 16 {
				continue
			}
			if pfx.Masked().Contains(a) {
				return true
			}
		}
	}
	return false
}

func (d *Daemon) dialEndpoint(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "EndpointDial")
	if err != nil {
		return nil, err
	}
	port := sval.Uint(f, "port")
	host := sval.String(f, "address")
	if port < 1 || port > 65535 || host == "" {
		return nil, fmt.Errorf("%w: an endpoint is an address and a port from 1 to 65535", errInvalid)
	}
	dctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(dctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("%w: %s does not resolve: %v", errUnavailable, host, err)
	}
	var target netip.Addr
	for _, a := range addrs {
		if dialable(a) {
			target = a
			break
		}
	}
	if !target.IsValid() {
		return nil, fmt.Errorf("%w: %s is not on a network of this host", errDenied, host)
	}
	var dl net.Dialer
	conn, err := dl.DialContext(dctx, "tcp", netip.AddrPortFrom(target, uint16(port)).String())
	if err != nil {
		return nil, fmt.Errorf("%w: %s:%d: %v", errUnavailable, host, port, err)
	}
	return d.relay(ctx, call, conn, f["data"])
}
