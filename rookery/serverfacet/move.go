package serverfacet

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/url"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// move tells every connected host this server's new hub address, with the
// current one as a fallback. The hosts it could not reach keep the old
// address and are named in the answer.
func (f *serverFacet) move(ctx context.Context, call *session.ServerCall) (any, error) {
	who, err := f.d.Who(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := facet.NeedAdmin(who); err != nil {
		return nil, err
	}
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("Move", in)
	if err != nil {
		return nil, err
	}
	to := sval.String(m, "to")
	if err := validHubURL(to); err != nil {
		return nil, &session.Error{Code: status.InvalidArgument, Message: err.Error()}
	}
	if f.d.HubURL == "" {
		return nil, unavailable("this server does not know its own hub address")
	}
	hosts, err := allHosts(ctx, f.d)
	if err != nil {
		return nil, err
	}
	var moved []any
	var unreached []any
	var connected []rk.Host
	for _, x := range hosts {
		id := "host." + hex.EncodeToString(x.ID[:])
		st, ok := "offline", false
		if f.d.Nodes != nil {
			var last time.Time
			st, last, ok = f.d.Nodes.Node(id)
			_ = last
		}
		if !ok || st != "connected" {
			unreached = append(unreached, x.Name)
			continue
		}
		connected = append(connected, x)
	}
	if len(connected) > 0 {
		n, err := f.d.HubNode()
		if err != nil {
			return nil, err
		}
		sess := n.Session()
		fallbacks := []any{}
		if f.d.HubURL != to {
			fallbacks = append(fallbacks, f.d.HubURL)
		}
		for _, x := range connected {
			id := "host." + hex.EncodeToString(x.ID[:])
			fc := sess.PeerFacet(id)
			if fc == nil {
				unreached = append(unreached, x.Name)
				continue
			}
			set := sval.New(fc).MustStruct("SetHub", map[string]any{"primary": to, "fallbacks": fallbacks})
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, err := n.Call(cctx, id, "Host.setHub", set)
			cancel()
			v := map[string]any{"host": x.Name, "ok": err == nil}
			if err != nil {
				v["error"] = err.Error()
			}
			moved = append(moved, f.t.MustStruct("HostMoved", v))
		}
	}
	return f.t.MustStruct("MoveResult", map[string]any{"hosts": moved, "notConnected": unreached}), nil
}

// allHosts lists every host in the state.
func allHosts(ctx context.Context, d facet.Deps) ([]rk.Host, error) {
	var out []rk.Host
	q := rk.HostQuery{Limit: 500}
	for {
		page, err := d.State.Hosts().List(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Hosts...)
		if page.Next == "" {
			return out, nil
		}
		q.After = page.Next
	}
}

// validHubURL refuses an address that can never be dialed.
func validHubURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("%q is not a hub URL, such as https://hub.example.com:7443", s)
	}
	return nil
}
