//go:build linux

package hostd_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/dockerhost/dockerfake"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machine"
)

const project = "0123456789abcdef0123456789abcdef"

const composeYAML = "services:\n  app:\n    image: redis:7\n    volumes:\n      - type: volume\n        source: cache\n        target: /data\n    labels:\n      rookery.service: " + project + "\nvolumes:\n  cache:\n    name: cache\n    external: true\n"

func dockerHost(t *testing.T, apply bool) (*host, *dockerfake.Fake) {
	t.Helper()
	fake := dockerfake.New(t.TempDir())
	h := startWith(t, func(o *hostd.Options) {
		o.Docker = fake
		o.Provisioners = map[string]machine.Provisioner{}
		if apply {
			if err := hostd.WriteAppliedRecord(o.Layout, "managed", "docker/engine"); err != nil {
				t.Fatal(err)
			}
		}
	})
	return h, fake
}

// stream calls a streaming method and answers its lines.
func (h *host) stream(t *testing.T, method string, in any) ([]string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, method, in, nil)
	if err != nil {
		return nil, err
	}
	var out []string
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, cc.Wait(ctx)
		}
		li := h.fields(t, "LogItem", v)
		out = append(out, sval.String(li, "text"))
	}
	return out, cc.Wait(ctx)
}

// dockerPages says whether the navigation of the host's facet, as the hub lists it, has the Docker pages.
func (h *host) dockerPages(t *testing.T) bool {
	t.Helper()
	f := h.ada.Session().PeerFacet(h.name)
	if f == nil {
		t.Fatalf("the hub lists no facet %s", h.name)
	}
	var ids []string
	for _, n := range viewsiface.AuthoredNodes(f.Annotations) {
		ids = append(ids, n.ID)
	}
	if len(ids) < 5 {
		t.Fatalf("the workspace has the pages %v", ids)
	}
	return slices.Contains(ids, "docker")
}

// The host's workspace has the Docker pages where docker/engine is applied,
// and not where it is not, since every call on them fails there.
func TestHostWorkspaceHasDockerOnlyWithTheFeature(t *testing.T) {
	for _, applied := range []bool{false, true} {
		t.Run(fmt.Sprint("docker/engine applied ", applied), func(t *testing.T) {
			h, _ := dockerHost(t, applied)
			if got := h.dockerPages(t); got != applied {
				t.Fatalf("the Docker pages are there: %v", got)
			}
		})
	}
}

// The host's workspace opens the files of the host's own facet at the agent's home, and offers the desktop only where
// workstation/desktop is applied.
func TestHostWorkspaceFilesAndDesktop(t *testing.T) {
	h, _ := dockerHost(t, false)
	f := h.ada.Session().PeerFacet(h.name)
	if f == nil {
		t.Fatalf("the hub lists no facet %s", h.name)
	}
	var root *viewsiface.FileRoot
	for _, n := range viewsiface.AuthoredNodes(f.Annotations) {
		if n.ID == "desktop" {
			t.Error("desktop page on a host without the desktop feature")
		}
		if n.ID == "host" && len(n.Files) == 1 {
			root = &n.Files[0]
		}
	}
	if root == nil || root.Facet == nil || root.Facet.Value.Text != h.name+".files" || root.Path == nil || !strings.HasPrefix(root.Path.Value.Text, "/") {
		t.Fatalf("the host's workspace opens its files at %+v", root)
	}
	raw, ok := viewsiface.Authored(f.Annotations)[""]
	if !ok {
		t.Fatalf("%s authors no main view", h.name)
	}
	v, err := viewsiface.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	conform.Each(v, func(e *viewsiface.Element) {
		if c := e.Common(); c != nil && c.ID == "desktop-link" {
			t.Errorf("the main view links to the desktop of a host with none")
		}
	})
}

func TestDockerNeedsTheFeature(t *testing.T) {
	h, _ := dockerHost(t, false)
	_, err := h.call("Docker.projects", nil)
	var se *session.Error
	if !errors.As(err, &se) || se.Code != status.FailedPrecondition || !strings.Contains(se.Message, "docker/engine") {
		t.Fatal(err)
	}
}

func TestDockerDeployAndVolumes(t *testing.T) {
	h, fake := dockerHost(t, true)
	v := h.fields(t, "DockerVolume", h.must(t, "Docker.createVolume", h.t.MustStruct("VolumeCreate", map[string]any{"name": "cache", "labels": map[string]any{}})))
	if sval.StringMap(v["labels"])["rookery.volume"] != "cache" {
		t.Fatalf("%v", v)
	}
	dep := h.t.MustStruct("ComposeDeploy", map[string]any{"project": project, "compose": composeYAML, "env": map[string]any{"PW": "hunter2"},
		"files": []any{h.t.MustStruct("ComposeFile", map[string]any{"path": "files/0-a.conf", "content": []byte("x")})}, "pull": true,
		"name": "cache", "revision": uint64(2)})
	lines, err := h.stream(t, "Docker.deploy", dep)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) < 2 || lines[0] != "Pulled" {
		t.Fatalf("%q", lines)
	}
	dir := filepath.Join(h.dir, "services", project)
	if st, err := os.Stat(filepath.Join(dir, "files/0-a.conf")); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v", st, err)
	}
	ps := h.fields(t, "ProjectStatus", h.must(t, "Docker.status", project))
	cs := sval.List(ps, "containers")
	if ps["deployed"] != true || ps["revision"] != uint64(2) || len(cs) != 1 {
		t.Fatalf("%v", ps)
	}
	c := h.fields(t, "ContainerInfo", cs[0])
	if h.t.EnumName(c["state"]) != "running" || c["service"] != "app" {
		t.Fatalf("%v", c)
	}
	vs := h.must(t, "Docker.volumes", h.t.MustStruct("VolumeQuery", map[string]any{"all": false, "sizes": true})).([]any)
	vf := h.fields(t, "DockerVolume", vs[0])
	if len(vs) != 1 || len(sval.List(vf, "projects")) != 1 {
		t.Fatalf("%v", vs)
	}
	_, err = h.call("Docker.removeVolume", "cache")
	var se *session.Error
	if !errors.As(err, &se) || se.Code != status.FailedPrecondition {
		t.Fatal(err)
	}
	logs, err := h.stream(t, "Docker.logs", h.t.MustStruct("ComposeLogs", map[string]any{"project": project, "follow": false}))
	if err != nil || len(logs) != 1 || logs[0] != "hello from app" {
		t.Fatalf("%v %q", err, logs)
	}
	if _, err := h.stream(t, "Docker.act", h.t.MustStruct("ComposeAction", map[string]any{"project": project, "verb": h.t.Enum("ComposeVerb.down"), "removeVolumes": false})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("down left the folder")
	}
	h.must(t, "Docker.removeVolume", "cache")
	for _, c := range fake.Calls() {
		if strings.Contains(strings.Join(c.Args, " "), "hunter2") {
			t.Fatal("a secret went on a command line")
		}
	}
	_, err = h.call("Docker.volume", "cache")
	if !errors.As(err, &se) || se.Code != status.NotFound {
		t.Fatal(err)
	}
}
