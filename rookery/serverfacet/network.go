package serverfacet

import (
	"context"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/relay"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// NetworkKind is the job that changes where the server is reached: its
// edge address.
const NetworkKind = "server.network"

// unitChannel is the upgrade unit, as the network job asks it.
func (f *serverFacet) unitChannel() facet.Restorer {
	if f.d.Restore != nil {
		return f.d.Restore
	}
	if f.d.Upgrade != nil {
		return f.d.Upgrade
	}
	return nil
}

// setEdgeAddress sets the edge address, through the upgrade unit, which
// installs the server again with it.
func (f *serverFacet) setEdgeAddress(ctx context.Context, call *session.ServerCall) (any, error) {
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
	address, _ := in.(string)
	ip, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil {
		return nil, invalid("the edge address is an IP address of this server, such as 203.0.113.7 or 100.101.102.103")
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() {
		return nil, invalid("the edge address " + ip.String() + " is not one people and hosts can reach")
	}
	if f.unitChannel() == nil {
		return nil, rk.Fail(9, "server.no_upgrade_unit", "this server cannot install itself again: run `rookery server install` on it once")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	return f.enqueueNetwork(ctx, who.Principal, upgrade.ActionEdge, ip.String())
}

func (f *serverFacet) enqueueNetwork(ctx context.Context, by, action, address string) (any, error) {
	j, err := f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: NetworkKind, Subject: "server://rookery", MaxAttempts: 1, CreatedBy: by,
		Params: rk.Values{"action": action, "address": address, "by": by}})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("JobRef", map[string]any{"id": value.UUID(j.ID), "kind": j.Kind, "subject": j.Subject}), nil
}

// networkJob asks the upgrade unit to set the edge address, and follows
// it until the server restarts.
func (f *serverFacet) networkJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	action, _ := job.Params["action"].(string)
	address, _ := job.Params["address"].(string)
	by, _ := job.Params["by"].(string)
	ch := f.unitChannel()
	if ch == nil {
		return nil, rk.Fail(9, "server.no_upgrade_unit", "this server cannot install itself again")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	id := upgrade.NewID()
	if err := ch.Ask(upgrade.Request{ID: id, Action: action, EdgeAddress: address, Job: hex.EncodeToString(job.ID[:]), By: by}); err != nil {
		return nil, rk.Fail(9, "server.network_asked", err.Error())
	}
	what := "set the edge address to " + address
	logf := func(level, text string) { _ = run.Log(ctx, rk.LogLine{Level: level, Text: text}) }
	logf(rk.LogInfo, "asked the upgrade unit to "+what)
	st, err := followUnit(ctx, ch, id, "network", logf)
	if err != nil {
		return nil, err
	}
	return rk.Values{"to": st.To, "state": st.State}, nil
}

// network is ServerInfo's network: the edge, the desktop app's link and
// the relay.
func (f *serverFacet) network() map[string]any {
	n := map[string]any{}
	if f.d.EdgeAddress != "" {
		n["edge"] = f.d.EdgeAddress
	}
	if f.d.EdgeURL != "" {
		n["hub"] = f.d.EdgeURL
		name := f.d.EdgeName
		if name == "" {
			name = f.d.EdgeURL
		}
		pin := ""
		if f.d.HubPin != nil {
			pin, _ = f.d.HubPin()
		}
		n["connect"] = install.DesktopLink(f.d.EdgeURL, name, pin)
	}
	if st := f.relayStatus(); st != nil {
		if st.Address == "" {
			// A relay carries the edge at its own address.
			st.Address = f.d.EdgeAddress
		}
		r := map[string]any{"address": st.Address, "up": st.Up}
		if !st.Since.IsZero() {
			r["since"] = st.Since.UTC().Truncate(time.Millisecond)
		}
		for k, v := range map[string]string{"transport": st.Transport, "version": st.Version, "error": st.Error} {
			if v != "" {
				r[k] = v
			}
		}
		n["relay"] = f.t.MustStruct("RelayStatus", r)
	}
	return n
}

// relayStatus is how the server's link to its relay runs, nil when no
// relay carries the edge. A link that has written no status yet is down.
func (f *serverFacet) relayStatus() *relay.Status {
	if f.d.RelayStatusFile == "" {
		return nil
	}
	st, err := relay.ReadStatus(f.d.RelayStatusFile)
	if errors.Is(err, os.ErrNotExist) {
		return &relay.Status{Error: "the link to the relay has not run (systemctl status " + install.RelayLinkUnit + ")"}
	}
	if err != nil {
		return &relay.Status{Error: err.Error()}
	}
	return st
}
