package main

import (
	"context"
	"github.com/aiviarium/rookery/platform/api"
	"io"
	"log/slog"
	"net/netip"
	"path/filepath"
	"strings"

	"github.com/aiviarium/sparrow/go/transport"

	"github.com/aiviarium/rookery/rookery/dockerhost/dockerfake"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
)

// startNode adds forge-1, a nest whose rookeryd offers Incus containers
// and Docker containers from the engine fakes, so the console's machines
// and provisioners have something to show. Its machines run nothing: a
// command in one answers with what it would have run, and one made to
// become a host fails to join, as nothing here is a mesh.
func startNode(ctx context.Context, p api.Platform, dir string, dial func(context.Context) (transport.Conn, error), log *slog.Logger) (<-chan struct{}, error) {
	x, err := p.Hosts().Create(ctx, rk.Host{Name: "forge-1", Type: rk.HostNest, Labels: map[string]string{"env": "dev"}})
	if err != nil {
		return nil, err
	}
	nodeID := authority.HostNode(x.ID)
	link, err := hubctl.EnsureLink(ctx, p, nodeID)
	if err != nil {
		return nil, err
	}
	if _, err := p.Mesh().Allocate(ctx, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: strings.TrimPrefix(nodeID, "host.")},
		rk.MeshRange{First: netip.MustParseAddr("10.42.1.11"), Last: netip.MustParseAddr("10.42.1.11")}); err != nil {
		return nil, err
	}
	hdir := filepath.Join(dir, "forge-1")
	l := hostd.SingleLayout(hdir)
	// As if an apply with docker/engine and incus/server had run.
	plugins, err := provision.Builtin()
	if err != nil {
		return nil, err
	}
	features, err := provision.Features(provision.Profile{Type: provision.TypeNest,
		Features: []provision.FeatureUse{{Feature: "docker/engine"}, {Feature: "incus/server"}}}, plugins)
	if err != nil {
		return nil, err
	}
	applied, err := hostd.FeatureRecords(features)
	if err != nil {
		return nil, err
	}
	rec := hostd.Record{Type: provision.TypeNest, Applied: applied}
	if err := hostd.WriteRecord(l, rec); err != nil {
		return nil, err
	}
	in, dk := fakeincus.New(filepath.Join(hdir, "incus")), fakedocker.New(filepath.Join(hdir, "docker"))
	in.Hook, dk.Hook = fakeRun, fakeRun
	machine.Self = func() ([]byte, error) { return []byte("#!/bin/sh\necho webdev\n"), nil }
	ic := incus.NewContainers()
	ic.Connect = func() (incus.Engine, error) { return in, nil }
	dp := docker.New()
	dp.Connect = func() (docker.Engine, error) { return dk, nil }
	d, err := hostd.New(hostd.Options{Layout: l, Version: "webdev", Log: log, Dial: dial, Credential: link.Credential,
		Identity:     &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: "forge-1"},
		Ansible:      &fakeansible.Ansible{},
		Provisioners: map[string]machine.Provisioner{incus.TypeContainer: ic, docker.Type: dp},
		// Never the docker command of the machine running webdev.
		Docker: dockerfake.New(filepath.Join(hdir, "dockerd")), Holder: holders(ctx, log)})
	if err != nil {
		return nil, err
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = d.Run(ctx)
	}()
	return stopped, nil
}

// fakeRun answers every command in a fake machine; none runs here.
func fakeRun(_ context.Context, _ string, cmd []string, _ []byte, stdout, stderr io.Writer) (int, bool) {
	switch {
	case len(cmd) > 0 && cmd[0] == "systemctl":
		_, _ = io.WriteString(stdout, "running\n")
		return 0, true
	case len(cmd) > 2 && cmd[0] == machine.BinaryPath && cmd[1] == "host" && cmd[2] == "join":
		_, _ = io.WriteString(stderr, "webdev's machines join no mesh: make one without a host\n")
		return 1, true
	case len(cmd) > 0 && cmd[0] == "sha256sum":
		return 1, true
	}
	_, _ = io.WriteString(stdout, "webdev runs nothing; this would run: "+strings.Join(cmd, " ")+"\n")
	return 0, true
}
