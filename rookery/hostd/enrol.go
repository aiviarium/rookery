//go:build linux

package hostd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/aiviarium/sparrow/go/keyauth"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/enrol"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/meshleftover"
)

// JoinOptions configure Join.
type JoinOptions struct {
	Layout Layout
	// Agent is the account sessions and files act as (default agent).
	Agent string
	// Hostname is the host's name (default the system's).
	Hostname string
	Out      io.Writer
	Log      *slog.Logger
	// ServerFile, when it exists, says this machine is the Rookery
	// server, which never joins as a host of its own ("" skips the check).
	ServerFile string
	// Link tunes the dial to the hub (tests).
	Link hubclient.LinkOptions
}

// Join enrols this host with a host invite, the end of every way in
// (rookery host add over SSH, the join line, a first-boot document): it
// makes the host's key here, redeems the invite's token at the hub's edge
// for the host's link credential, and only then writes the key, the
// credential, rookeryd's record when it names the agent, and host.json.
// Starting rookeryd is the caller's (rookery.hosts.enrolment).
func Join(ctx context.Context, invite string, o JoinOptions) (*Identity, error) {
	l := o.Layout
	if meshleftover.Control(l.Mesh) || o.ServerFile != "" && exists(o.ServerFile) {
		return nil, errors.New("this is the Rookery server: it never joins as a host of its own; make it a nest with `rookery server install --nest` instead")
	}
	if exists(l.Identity) {
		return nil, fmt.Errorf("this host is enrolled already (%s); remove it from Rookery and delete that file to enrol it again", l.Identity)
	}
	inv, err := enrol.ParseInvite(invite)
	if err != nil {
		return nil, err
	}
	key, err := keyauth.GenerateType(keyauth.MLDSA65Ed25519)
	if err != nil {
		return nil, err
	}
	name := o.Hostname
	if name == "" {
		name, _ = os.Hostname()
	}
	if o.Out != nil {
		fmt.Fprintf(o.Out, "Enrolling as %s at %s...\n", inv.Node(), inv.Hub)
	}
	cred, err := enrol.Redeem(ctx, inv, key, enrol.RedeemOptions{Link: o.Link, Description: name})
	if err != nil {
		return nil, err
	}
	for _, d := range []string{filepath.Dir(l.Identity), filepath.Dir(l.Credential), filepath.Dir(l.Key)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if err := key.Save(l.Key); err != nil {
		return nil, fmt.Errorf("keeping the host's key: %w", err)
	}
	if err := config.WriteFile(l.Credential, []byte(cred), 0o600); err != nil {
		return nil, err
	}
	if o.Agent != "" {
		r, err := ReadRecord(l)
		if err != nil {
			return nil, err
		}
		r.Agent = o.Agent
		if err := WriteRecord(l, r); err != nil {
			return nil, err
		}
	}
	id := &Identity{ID: inv.Host, Name: name, Hub: inv.Hub, Pin: inv.Pin}
	// host.json last: its presence says the host is enrolled.
	if err := config.Write(l.Identity, id, 0o644); err != nil {
		return nil, err
	}
	return id, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
