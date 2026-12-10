package hosts

import (
	"context"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/rk"
)

// capabilities are what a client offers on a host and the service of the
// host's facet that serves each (rookery.hosts.capability).
var capabilities = []struct{ name, service string }{
	{"terminals", "Sessions"},
	{"files", "Files"},
	{"units", "Units"},
}

// capabilityFields adds a host's capabilities, read from the hub's live
// schema (rookery.hosts.capabilities_live), its machine, and the problem
// of a host whose machine failed before it joined
// (rookery.hosts.unjoined_machine_host).
func (h *hostsFacet) capabilityFields(ctx context.Context, x rk.Host, state string, f map[string]any) {
	m, _ := store.Store{P: h.d.State}.OfHost(ctx, x.ID)
	machineFailed := false
	if m != nil {
		f["machine"] = value.UUID(m.ID)
		st, _ := store.Standing(ctx, h.d.State, *m)
		machineFailed = st == store.Failed
	}
	var blocked *sval.Detail
	notJoinedFix := "join it with its invite (rookery host invite " + x.Name + "), or remove it"
	if machineFailed {
		notJoinedFix = "retry its machine, or remove the machine"
	}
	quarantined := ""
	if h.d.Nodes != nil {
		for _, q := range h.d.Nodes.Quarantined(NodeID(x.ID)) {
			if q.Facet == NodeID(x.ID) {
				quarantined = q.Reason
			}
		}
	}
	switch {
	case state == "pending":
		blocked = &sval.Detail{Reason: "host.not_joined", Message: x.Name + " has not joined yet", Fix: notJoinedFix}
		if machineFailed {
			f["problem"] = h.t.MustStruct("Precondition", sval.Detail{Reason: "host.machine_failed",
				Message: x.Name + " never joined: making its machine failed", Fix: notJoinedFix}.Fields())
		}
	case state == "offline":
		blocked = &sval.Detail{Reason: "host.offline", Message: x.Name + "'s rookeryd is not connected", Fix: "start the host, or check its network", Retryable: true}
	case quarantined != "":
		blocked = &sval.Detail{Reason: "host.quarantined", Message: "the hub quarantined " + x.Name + "'s facet: " + quarantined, Fix: "update its rookeryd (rookery host update " + x.Name + ")"}
	}
	var services map[string]bool
	if blocked == nil {
		n, err := h.d.HubNode()
		if err == nil && n.Session() != nil {
			if def := n.Session().PeerFacet(NodeID(x.ID)); def != nil {
				services = map[string]bool{}
				for _, s := range def.Services {
					services[s.Name] = true
				}
			}
		}
		if services == nil {
			blocked = &sval.Detail{Reason: "host.offline", Message: x.Name + "'s facet is not at the hub now", Fix: "wait a moment, or check the host's rookeryd", Retryable: true}
		}
	}
	out := make([]any, 0, len(capabilities))
	for _, c := range capabilities {
		cf := map[string]any{"name": h.t.Enum("Capability." + c.name), "ready": false}
		switch {
		case blocked != nil:
			cf["problem"] = h.t.MustStruct("Precondition", blocked.Fields())
		case !services[c.service]:
			cf["problem"] = h.t.MustStruct("Precondition", sval.Detail{Reason: "host.capability_missing",
				Message: x.Name + "'s rookeryd does not offer " + c.name, Fix: "update its rookeryd (rookery host update " + x.Name + ")"}.Fields())
		default:
			cf["ready"] = true
		}
		out = append(out, h.t.MustStruct("HostCapability", cf))
	}
	f["capabilities"] = out
}
