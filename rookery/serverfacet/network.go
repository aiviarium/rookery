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
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/relay"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// NetworkKind is the job that changes where the server is reached: its
// edge address, or its mesh's removal.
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

// removeMesh removes the mesh an earlier release set up, through the
// upgrade unit; without force only once every host has moved.
func (f *serverFacet) removeMesh(ctx context.Context, call *session.ServerCall) (any, error) {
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
	r, err := f.t.Fields("RemoveMesh", in)
	if err != nil {
		return nil, err
	}
	force, _ := r["force"].(bool)
	if f.d.Mesh == nil || f.d.Mesh() == nil {
		return f.t.Struct("RemoveMeshResult", map[string]any{"notMoved": []any{}})
	}
	notMoved, err := f.notMoved(ctx)
	if err != nil {
		return nil, err
	}
	if len(notMoved) > 0 && !force {
		return nil, &session.Error{Code: status.FailedPrecondition, Message: "these hosts haven't moved to the edge yet: " + strings.Join(notMoved, ", ") +
			"; remove the mesh anyway with force, and point each at the edge as root on it (rookery host rehome --hub URL)"}
	}
	if f.unitChannel() == nil {
		return nil, rk.Fail(9, "server.no_upgrade_unit", "this server cannot remove its mesh itself: run `rookery server install` on it once")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	job, err := f.enqueueNetwork(ctx, who.Principal, upgrade.ActionRemoveMesh, "")
	if err != nil {
		return nil, err
	}
	names := make([]any, 0, len(notMoved))
	for _, n := range notMoved {
		names = append(names, n)
	}
	return f.t.Struct("RemoveMeshResult", map[string]any{"notMoved": names, "job": job})
}

// notMoved are the hosts still on the mesh, not moved to a direct link:
// none without a mesh, and every host before the first look at them.
func (f *serverFacet) notMoved(ctx context.Context) ([]string, error) {
	if f.d.Mesh == nil || f.d.Mesh() == nil {
		return nil, nil
	}
	var notMoved []string
	if f.d.MeshMove != nil {
		notMoved = f.d.MeshMove().NotMoved()
	}
	if notMoved == nil {
		hosts, err := allHosts(ctx, f.d)
		if err != nil {
			return nil, err
		}
		for _, x := range hosts {
			notMoved = append(notMoved, x.Name)
		}
	}
	return notMoved, nil
}

// networkJob asks the upgrade unit to set the edge address or remove the
// mesh, and follows it until the server restarts.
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
	what := "remove the mesh"
	if action == upgrade.ActionEdge {
		what = "set the edge address to " + address
	}
	logf := func(level, text string) { _ = run.Log(ctx, rk.LogLine{Level: level, Text: text}) }
	logf(rk.LogInfo, "asked the upgrade unit to "+what)
	st, err := followUnit(ctx, ch, id, "network", logf)
	if err != nil {
		return nil, err
	}
	return rk.Values{"to": st.To, "state": st.State}, nil
}

// network is ServerInfo's network: the edge, the desktop app's link, and
// how the hosts are moving off the mesh.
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
	if f.d.MeshMove != nil {
		if m := f.d.MeshMove(); m != nil {
			waiting := []any{}
			for _, w := range m.Waiting {
				waiting = append(waiting, f.t.MustStruct("HostWaiting", map[string]any{"host": w.Host, "reason": w.Reason}))
			}
			moved := []any{}
			for _, h := range m.Moved {
				moved = append(moved, h)
			}
			mm := map[string]any{"moved": moved, "waiting": waiting}
			if m.Blocked != "" {
				mm["blocked"] = m.Blocked
			}
			n["mesh"] = f.t.MustStruct("MeshMove", mm)
		}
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

// meshProblem is the problem a server that keeps a mesh but has no edge
// reports: its hosts can't move until it has one.
func (f *serverFacet) meshProblem() (any, bool) {
	if f.d.MeshMove == nil {
		return nil, false
	}
	m := f.d.MeshMove()
	if m == nil || m.Blocked == "" {
		return nil, false
	}
	return f.t.MustStruct("ServerProblem", map[string]any{"at": time.Now().UTC().Truncate(time.Millisecond), "level": "warn", "message": m.Blocked,
		"attrs": map[string]any{"fix": "rookery server edge ADDRESS"}}), true
}
