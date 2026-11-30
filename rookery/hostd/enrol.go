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

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/meshclient"
)

// JoinOptions configure Join.
type JoinOptions struct {
	Layout Layout
	// Agent is the account sessions and files act as (default agent).
	Agent string
	// Hostname is the host's name for its certificate (default the
	// system's).
	Hostname string
	Out      io.Writer
	Log      *slog.Logger
	// HostsFile, Listen and Timers go to Nebula: where the mesh's names
	// go, its UDP address, and short timers for tests.
	HostsFile string
	Listen    string
	Timers    int
}

// Join enrols this host with a host invite, the end of both ways in
// (rookery host add over SSH, and rookery host join in the host's shell):
// it joins the mesh with a key pair made here, keeps the certificate in
// the mesh directory, and writes host.json, the hub credential and, when
// it names the agent, rookeryd's record. Starting Nebula and rookeryd is
// the caller's.
func Join(ctx context.Context, token string, o JoinOptions) (*Identity, error) {
	l := o.Layout
	for _, d := range []string{l.Mesh, filepath.Dir(l.Identity), filepath.Dir(l.Credential)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if ControlHost(l.Mesh) {
		return nil, errors.New("this is the Rookery server, whose Nebula is the mesh's lighthouse: make it a nest of its own with `rookery server install --nest` instead")
	}
	if _, err := os.Stat(l.Identity); err == nil {
		return nil, fmt.Errorf("this host is enrolled already (%s); remove it from Rookery and delete that file to enrol it again", l.Identity)
	}
	j, err := meshclient.Join(ctx, token, l.Mesh, meshclient.JoinOptions{Hostname: o.Hostname, Log: o.Log, Out: o.Out, Role: "host",
		HostsFile: o.HostsFile, Listen: o.Listen, Timers: o.Timers})
	if err != nil {
		return nil, err
	}
	if j.Host == "" || len(j.Credential) == 0 {
		return nil, errors.New("this invite is for a person's machine, not a host: make a host invite with `rookery host invite NAME`")
	}
	_ = os.Remove(filepath.Join(l.Mesh, "unclaimed")) // a host's certificate is its own
	if err := config.WriteFile(l.Credential, j.Credential, 0o600); err != nil {
		return nil, err
	}
	name := o.Hostname
	if name == "" {
		name, _ = os.Hostname()
	}
	id := &Identity{ID: j.Host, Name: name, Hub: j.Client.Hub, Pin: j.Client.Pin}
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
	// host.json last: its presence says the host is enrolled.
	if err := config.Write(l.Identity, id, 0o644); err != nil {
		return nil, err
	}
	return id, nil
}
