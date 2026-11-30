package dockerhost_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/dockerhost"
	"github.com/aiviarium/rookery/rookery/dockerhost/dockerfake"
)

const proj = "0123456789abcdef0123456789abcdef"

const compose = `name: rookery-0123456789abcdef0123456789abcdef
services:
  app:
    image: nginx:1.27
    ports:
      - target: 80
        published: "8080"
        host_ip: 127.0.0.1
        protocol: tcp
    volumes:
      - type: volume
        source: web-data
        target: /data
    labels:
      rookery.service: 0123456789abcdef0123456789abcdef
volumes:
  web-data:
    name: web-data
    external: true
`

func engine(t *testing.T) (*dockerhost.Engine, *dockerfake.Fake) {
	t.Helper()
	f := dockerfake.New(t.TempDir())
	var chowned []string
	e := &dockerhost.Engine{Dir: t.TempDir(), Runner: f, Now: func() time.Time { return time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC) },
		Chown: func(p string, uid, gid int) error { chowned = append(chowned, p); return nil }}
	t.Cleanup(func() { _ = chowned })
	return e, f
}

func TestDeployWritesTheFolderAndBringsItUp(t *testing.T) {
	ctx := context.Background()
	e, f := engine(t)
	if _, err := e.CreateVolume(ctx, "web-data", nil, "101:101"); err != nil {
		t.Fatal(err)
	}
	var log []string
	err := e.Deploy(ctx, dockerhost.Deploy{Project: proj, Compose: compose, Env: map[string]string{"TOKEN": "s3cret $x \"q\""},
		Files: []dockerhost.File{{Path: "files/0-site.conf", Content: []byte("server {}"), Mode: 0o644}}, Name: "web", Revision: 3},
		func(_ bool, l string) { log = append(log, l) })
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.Dir, proj)
	for p, mode := range map[string]os.FileMode{"": 0o700, "compose.yaml": 0o600, "secrets.env": 0o600, "files/0-site.conf": 0o644, "meta.json": 0o600} {
		st, err := os.Stat(filepath.Join(dir, p))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%s: %v", p, st.Mode().Perm())
		}
	}
	for _, c := range f.Calls() {
		if strings.Contains(strings.Join(c.Args, " "), "s3cret") {
			t.Fatalf("a secret is on the command line: %v", c.Args)
		}
	}
	ctr := f.Containers()["rookery-"+proj+"-app-1"]
	if ctr.State != "running" || len(ctr.Env) != 1 || ctr.Env[0] != `TOKEN=s3cret $x "q"` {
		t.Fatalf("%+v", ctr)
	}
	if len(log) == 0 || !strings.Contains(log[0], "Started") {
		t.Errorf("log: %v", log)
	}

	st, err := e.Status(ctx, proj)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Deployed || st.Meta == nil || st.Meta.Revision != 3 || len(st.Containers) != 1 {
		t.Fatalf("%+v", st)
	}
	c := st.Containers[0]
	if c.Service != "app" || c.State != "running" || c.Health != "none" || len(c.Ports) != 1 || c.Ports[0].Host != 8080 || c.Ports[0].Address != "127.0.0.1" {
		t.Fatalf("%+v", c)
	}

	// A file the next deploy does not have goes.
	if err := e.Deploy(ctx, dockerhost.Deploy{Project: proj, Compose: compose}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "files/0-site.conf")); !os.IsNotExist(err) {
		t.Fatal("the old file stayed")
	}

	// Stop, and the secrets go with the command again.
	if err := e.Act(ctx, proj, dockerhost.Stop, false, nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.Status(ctx, proj); st.Containers[0].State != "exited" || st.Containers[0].ExitCode == nil {
		t.Fatalf("%+v", st.Containers[0])
	}

	vs, err := e.Volumes(ctx, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 1 || vs[0].Name != "web-data" || len(vs[0].Containers) != 1 || vs[0].Projects[0] != proj || vs[0].SizeBytes == nil {
		t.Fatalf("%+v", vs)
	}
	if err := e.RemoveVolume(ctx, "web-data"); !errors.Is(err, dockerhost.ErrInUse) {
		t.Fatal(err)
	}
	ps, err := e.Projects(ctx)
	if err != nil || len(ps) != 1 || ps[0].Project != proj {
		t.Fatalf("%v %+v", err, ps)
	}

	if err := e.Act(ctx, proj, dockerhost.Down, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("down left the folder")
	}
	if err := e.RemoveVolume(ctx, "web-data"); err != nil {
		t.Fatal(err)
	}
	if err := e.Act(ctx, proj, dockerhost.Start, false, nil); !errors.Is(err, dockerhost.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestDeployFailsWithComposesWords(t *testing.T) {
	e, _ := engine(t)
	err := e.Deploy(context.Background(), dockerhost.Deploy{Project: proj, Compose: compose}, nil)
	if !errors.Is(err, dockerhost.ErrFailed) || !strings.Contains(err.Error(), "external volume") {
		t.Fatal(err)
	}
}

func TestDeployRefusesBadInput(t *testing.T) {
	e, _ := engine(t)
	ctx := context.Background()
	for _, d := range []dockerhost.Deploy{
		{Project: "web", Compose: compose},
		{Project: proj},
		{Project: proj, Compose: compose, Files: []dockerhost.File{{Path: "../x"}}},
		{Project: proj, Compose: compose, Files: []dockerhost.File{{Path: "/etc/x"}}},
		{Project: proj, Compose: compose, Files: []dockerhost.File{{Path: "secrets.env"}}},
		{Project: proj, Compose: compose, Env: map[string]string{"A=B": "x"}},
	} {
		if err := e.Deploy(ctx, d, nil); !errors.Is(err, dockerhost.ErrInvalid) {
			t.Errorf("%+v: %v", d, err)
		}
	}
}

func TestVolumes(t *testing.T) {
	ctx := context.Background()
	e, f := engine(t)
	f.AddVolume("theirs", map[string]string{})
	v, err := e.CreateVolume(ctx, "mine", map[string]string{"team": "web"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !v.Rookery() || v.Labels["team"] != "web" || v.CreatedAt == nil {
		t.Fatalf("%+v", v)
	}
	if _, err := e.CreateVolume(ctx, "mine", nil, ""); !errors.Is(err, dockerhost.ErrExists) {
		t.Fatal(err)
	}
	if _, err := e.CreateVolume(ctx, "x", nil, "root"); !errors.Is(err, dockerhost.ErrInvalid) {
		t.Fatal(err)
	}
	f.SetSize("mine", 1234)
	got, err := e.Volume(ctx, "mine")
	if err != nil || got.SizeBytes == nil || *got.SizeBytes != 1234 {
		t.Fatalf("%v %+v", err, got)
	}
	ours, _ := e.Volumes(ctx, false, false)
	all, _ := e.Volumes(ctx, true, false)
	if len(ours) != 1 || len(all) != 2 || ours[0].SizeBytes != nil {
		t.Fatalf("%+v %+v", ours, all)
	}
	if _, err := e.Volume(ctx, "nope"); !errors.Is(err, dockerhost.ErrNotFound) {
		t.Fatal(err)
	}
	if err := e.RemoveVolume(ctx, "nope"); !errors.Is(err, dockerhost.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestLogs(t *testing.T) {
	ctx := context.Background()
	e, _ := engine(t)
	plain := strings.ReplaceAll(compose, "    volumes:\n      - type: volume\n        source: web-data\n        target: /data\n", "")
	plain = plain[:strings.Index(plain, "volumes:\n  web-data")]
	if err := e.Deploy(ctx, dockerhost.Deploy{Project: proj, Compose: plain}, nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := e.Logs(ctx, proj, 10, false, "", func(c, s string) { got = append(got, c+": "+s) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "rookery-"+proj+"-app-1: hello from app" {
		t.Fatalf("%q", got)
	}
	fctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := e.Logs(fctx, proj, 10, true, "", func(string, string) {}); err != nil {
		t.Fatal(err)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]uint64{"0B": 0, "12.5kB": 12500, "1.2MB": 1200000, "3GB": 3e9, "2KiB": 2048} {
		if got, ok := dockerhost.ParseSize(in); !ok || got != want {
			t.Errorf("%s: %d %v", in, got, ok)
		}
	}
	if _, ok := dockerhost.ParseSize("N/A"); ok {
		t.Error("N/A")
	}
}
