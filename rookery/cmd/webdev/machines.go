package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/sparrow/go/transport"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/provision"
)

// startNode adds forge-1, a node whose rookeryd offers Incus containers
// and Docker containers from the engine fakes, so the console's machines
// and provisioners have something to show. Its machines run nothing: a
// command in one answers with what it would have run, and one made to
// become a host fails to join, as nothing here is a mesh.
func startNode(ctx context.Context, p api.Platform, dir string, dial func(context.Context) (transport.Conn, error), log *slog.Logger) (<-chan struct{}, error) {
	x, err := p.Hosts().Create(ctx, api.Host{Name: "forge-1", Type: api.HostNode, Labels: map[string]string{"env": "dev"}})
	if err != nil {
		return nil, err
	}
	nodeID := authority.HostNode(x.ID)
	link, err := hubctl.EnsureLink(ctx, p, nodeID)
	if err != nil {
		return nil, err
	}
	hdir := filepath.Join(dir, "forge-1")
	l := hostd.SingleLayout(hdir)
	if err := os.MkdirAll(filepath.Dir(l.Settings), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(l.Settings, []byte(`{"roots":[]}`), 0o644); err != nil {
		return nil, err
	}
	// As if an apply with docker/engine and incus/server had run.
	applied, _ := json.Marshal(provision.Applied{Revision: 1, Type: provision.TypeNode, Features: []string{"docker/engine", "incus/server"},
		Offers: []provision.Offer{{Feature: "incus/server", Provisioners: []string{"container"}}, {Feature: "docker/engine", Provisioners: []string{"container"}}},
		Units:  []string{"docker", "incus"}})
	if err := os.WriteFile(filepath.Join(filepath.Dir(l.Identity), "applied.json"), applied, 0o644); err != nil {
		return nil, err
	}
	in, dk := fakeincus.New(filepath.Join(hdir, "incus")), fakedocker.New(filepath.Join(hdir, "docker"))
	in.Hook, dk.Hook = fakeRun, fakeRun
	machine.Self = func() ([]byte, error) { return []byte("#!/bin/sh\necho webdev\n"), nil }
	ic := incus.NewContainers()
	ic.Connect = func(machine.Config) (incus.Engine, error) { return in, nil }
	dp := docker.New()
	dp.Connect = func(machine.Config) (docker.Engine, error) { return dk, nil }
	d, err := hostd.New(hostd.Options{Layout: l, Version: "webdev", Log: log, Dial: dial, Credential: link.Credential,
		Identity:     &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: "forge-1", Type: "node"},
		Provisioners: map[string]machine.Provisioner{incus.TypeContainer: ic, docker.Type: dp}})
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
