package hosts

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/aiviarium/rookery/rookery/enrol"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/rk"
)

// errNoEdge says why a server cannot invite hosts yet.
var errNoEdge = errors.New("this server has no edge address for hosts to link to yet: set one with rookery.server set_edge_address (`rookery server edge ADDRESS`)")

// HostInvite makes a host invite for a pending host: the hub's edge URL,
// the hub's pin, the host's id and a one-time token that the hub's
// enrolment minted for the host's node in Rookery's slice
// (rookery.hosts.enrolment.invite_token).
func HostInvite(ctx context.Context, d facet.Deps, x rk.Host, life time.Duration) (*enrol.Invite, time.Time, error) {
	hub := d.EdgeURL
	if d.Single {
		// The machine itself reaches the local hub where this server does
		// (rookery.topology.single_machine_hosts).
		hub = d.HubURL
	}
	if hub == "" {
		return nil, time.Time{}, errNoEdge
	}
	if d.HubPin == nil || d.Hub == nil {
		return nil, time.Time{}, errors.New("this server does not know its hub's pin")
	}
	pin, err := d.HubPin()
	if err != nil {
		return nil, time.Time{}, err
	}
	id := hex.EncodeToString(x.ID[:])
	tok, exp, err := enrol.Mint(ctx, d.Hub(), enrol.TokenRequest{Host: id, Life: life, Slice: hubctl.SliceID})
	if err != nil {
		return nil, time.Time{}, err
	}
	return &enrol.Invite{Hub: hub, Pin: pin, Host: id, Name: x.Name, Token: tok}, exp, nil
}
