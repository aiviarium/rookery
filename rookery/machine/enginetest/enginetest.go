// Package enginetest holds the contract of the engine fakes: the same
// cases run against machine/incus/fakeincus and machine/docker/fakedocker
// in the unit tests, and against a real Incus and Docker with
// `make engine-contract`, so the fakes the in-process tests use behave as
// the engines do where the provisioners depend on it.
package enginetest

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
)

// Incus runs the Incus cases. name is the instance to make (rk5a-…),
// image a local alias whose image runs systemd and sh.
func Incus(t *testing.T, e incus.Engine, name, image string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	_ = e.SetState(ctx, name, "stop", true)
	_ = e.Delete(ctx, name)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = e.SetState(ctx, name, "stop", true)
		_ = e.Delete(ctx, name)
	})
	if s, err := e.Server(ctx); err != nil || s.Version == "" {
		t.Fatalf("server: %+v %v", s, err)
	}
	if _, err := e.Instance(ctx, name); !incus.IsNotFound(err) {
		t.Fatalf("an instance not there: %v", err)
	}
	if _, err := e.Profile(ctx, "rk5a-contract-none"); !incus.IsNotFound(err) {
		t.Fatalf("a profile not there: %v", err)
	}
	err := e.Create(ctx, incus.NewInstance{Name: name, Type: incus.Container, Source: incus.Source{Alias: image},
		Config: map[string]string{"user.rookery-resource": "contract", "security.nesting": "true"}, Profiles: []string{"default"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Create(ctx, incus.NewInstance{Name: name, Type: incus.Container, Source: incus.Source{Alias: image}, Profiles: []string{"default"}}); err == nil {
		t.Fatal("a second instance of the same name was made")
	}
	in, err := e.Instance(ctx, name)
	if err != nil || in.Running() || in.Config["user.rookery-resource"] != "contract" || in.Type != incus.Container {
		t.Fatalf("made: %+v %v", in, err)
	}
	// A file is pushed before the first start.
	if err := e.Push(ctx, name, "/usr/local/bin/rk-contract", 0o755, strings.NewReader("#!/bin/sh\necho pushed \"$@\"\n")); err != nil {
		t.Fatal(err)
	}
	if err := e.SetState(ctx, name, "start", false); err != nil {
		t.Fatal(err)
	}
	all, err := e.Instances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, i := range all {
		if i.Name == name {
			found = i.Running()
		}
	}
	if !found {
		t.Fatalf("instances: %+v", all)
	}
	st, err := e.State(ctx, name)
	if err != nil || st.Status != "Running" {
		t.Fatalf("state: %+v %v", st, err)
	}
	var out, errb bytes.Buffer
	code, err := e.Exec(ctx, name, []string{"rk-contract", "a", "b"}, incus.ExecIO{Stdout: &out, Stderr: &errb})
	if err != nil || code != 0 || out.String() != "pushed a b\n" {
		t.Fatalf("exec: %d %q %q %v", code, out.String(), errb.String(), err)
	}
	out.Reset()
	code, err = e.Exec(ctx, name, []string{"cat"}, incus.ExecIO{Stdin: strings.NewReader("from stdin"), Stdout: &out})
	if err != nil || code != 0 || out.String() != "from stdin" {
		t.Fatalf("exec with stdin: %d %q %v", code, out.String(), err)
	}
	out.Reset()
	errb.Reset()
	code, err = e.Exec(ctx, name, []string{"sh", "-c", "echo out; echo err >&2; exit 3"}, incus.ExecIO{Stdout: &out, Stderr: &errb})
	if err != nil || code != 3 || out.String() != "out\n" || errb.String() != "err\n" {
		t.Fatalf("exec exit 3: %d %q %q %v", code, out.String(), errb.String(), err)
	}
	if _, err := e.Exec(ctx, name, []string{"rk-no-such-program"}, incus.ExecIO{}); err == nil {
		code, _ := e.Exec(ctx, name, []string{"rk-no-such-program"}, incus.ExecIO{})
		if code == 0 {
			t.Fatal("a program that is not there ran")
		}
	}
	if err := e.SetState(ctx, name, "stop", true); err != nil {
		t.Fatal(err)
	}
	if in, err := e.Instance(ctx, name); err != nil || in.Running() {
		t.Fatalf("stopped: %+v %v", in, err)
	}
	if err := e.Delete(ctx, name); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Instance(ctx, name); !incus.IsNotFound(err) {
		t.Fatalf("deleted: %v", err)
	}
	if _, err := e.Exec(ctx, name, []string{"true"}, incus.ExecIO{}); err == nil {
		t.Fatal("exec in an instance that is gone")
	}
}

// Docker runs the Docker cases. name is the container to make (rk5a-…),
// image one that has sh and cat and keeps running with Cmd.
func Docker(t *testing.T, e docker.Engine, name, image string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_ = e.Remove(ctx, name)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = e.Remove(ctx, name)
	})
	if v, err := e.Version(ctx); err != nil || v == "" {
		t.Fatalf("version: %q %v", v, err)
	}
	if ok, err := e.HasImage(ctx, image); err != nil || !ok {
		t.Fatalf("the image %s: %v %v", image, ok, err)
	}
	if ok, err := e.HasImage(ctx, "rk5a-no-such-image:never"); err != nil || ok {
		t.Fatalf("an image not there: %v %v", ok, err)
	}
	if _, err := e.Inspect(ctx, name); !docker.IsNotFound(err) {
		t.Fatalf("a container not there: %v", err)
	}
	id, err := e.Create(ctx, docker.NewContainer{Name: name, Image: image, Cmd: []string{"sh", "-c", "trap \"exit 0\" TERM; sleep infinity & wait"}, Hostname: name, StopSignal: "SIGTERM",
		Labels: map[string]string{"rookery-resource": "contract"}})
	if err != nil || id == "" {
		t.Fatalf("create: %q %v", id, err)
	}
	if _, err := e.Create(ctx, docker.NewContainer{Name: name, Image: image}); err == nil {
		t.Fatal("a second container of the same name was made")
	}
	c, err := e.Inspect(ctx, name)
	if err != nil || c.ID != id || c.Running() || c.Labels["rookery-resource"] != "contract" {
		t.Fatalf("made: %+v %v", c, err)
	}
	if err := e.Copy(ctx, id, "/usr/local/bin/rk-contract", 0o755, []byte("#!/bin/sh\necho pushed \"$@\"\n")); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(ctx, id); err != nil {
		t.Fatalf("starting a running container: %v", err)
	}
	listed, err := e.Containers(ctx, map[string]string{"rookery-resource": "contract"})
	if err != nil || len(listed) != 1 || listed[0].Name != name || !listed[0].Running() {
		t.Fatalf("listed: %+v %v", listed, err)
	}
	if none, err := e.Containers(ctx, map[string]string{"rookery-resource": "rk5a-other"}); err != nil || len(none) != 0 {
		t.Fatalf("listed by another label: %+v %v", none, err)
	}
	var out, errb bytes.Buffer
	code, err := e.Exec(ctx, id, []string{"rk-contract", "a", "b"}, nil, &out, &errb)
	if err != nil || code != 0 || out.String() != "pushed a b\n" {
		t.Fatalf("exec: %d %q %q %v", code, out.String(), errb.String(), err)
	}
	out.Reset()
	code, err = e.Exec(ctx, id, []string{"cat"}, strings.NewReader("from stdin"), &out, nil)
	if err != nil || code != 0 || out.String() != "from stdin" {
		t.Fatalf("exec with stdin: %d %q %v", code, out.String(), err)
	}
	out.Reset()
	errb.Reset()
	code, err = e.Exec(ctx, id, []string{"sh", "-c", "echo out; echo err >&2; exit 3"}, nil, &out, &errb)
	if err != nil || code != 3 || out.String() != "out\n" || errb.String() != "err\n" {
		t.Fatalf("exec exit 3: %d %q %q %v", code, out.String(), errb.String(), err)
	}
	if err := e.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if c, err := e.Inspect(ctx, id); err != nil || c.Running() {
		t.Fatalf("stopped: %+v %v", c, err)
	}
	if err := e.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Inspect(ctx, id); !docker.IsNotFound(err) {
		t.Fatalf("removed: %v", err)
	}
	if err := e.Remove(ctx, id); !docker.IsNotFound(err) {
		t.Fatalf("removing one that is gone: %v", err)
	}
}
