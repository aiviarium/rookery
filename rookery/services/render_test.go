package services

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func lit(s string) EnvValue { return EnvValue{Literal: &s} }

// full is a spec with every field set.
func full() Spec {
	return Spec{
		Image:      "nginx:1.27",
		Digest:     "sha256:" + strings.Repeat("ab", 32),
		Command:    []string{"nginx", "-g", "daemon off;"},
		Entrypoint: []string{"/docker-entrypoint.sh"},
		Env: []EnvVar{
			{Name: "GREETING", Value: lit("hello $USER")},
			{Name: "API_TOKEN", Value: EnvValue{Secret: &SecretRef{Name: "web-token"}}},
		},
		Ports: []Port{
			{Container: 80},
			{Container: 443, Host: 8443, Protocol: "tcp", Bind: BindPublic},
			{Container: 53, Protocol: "udp", Bind: BindLocal},
		},
		Mounts: []Mount{
			{Kind: MountNamed, Target: "/data", Volume: "web-data"},
			{Kind: MountBind, Target: "/srv/static", Source: "/srv/www", ReadOnly: true},
			{Kind: MountTmpfs, Target: "/tmp", SizeBytes: 64 << 20},
		},
		Files: []File{
			{Path: "/etc/nginx/conf.d/site.conf", Content: "server { listen 80; }\n"},
			{Path: "/usr/local/bin/hook", Content: "#!/bin/sh\n", Mode: 0o755},
		},
		Restart:     RestartOnFailure,
		Health:      &Health{Command: []string{"curl", "-f", "http://localhost/"}, IntervalMs: 10000, TimeoutMs: 2500, Retries: 5, StartPeriodMs: 30000},
		CPUs:        1.5,
		MemoryBytes: 512 << 20,
		User:        "101:101",
		Workdir:     "/srv",
	}
}

const testID = "0123456789abcdef0123456789abcdef"

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs (go test -update rewrites it):\n%s", name, got)
	}
}

func TestRenderFull(t *testing.T) {
	r, err := Render(full(), Target{ID: testID})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "full.yaml", r.Compose)
	if r.Secrets["API_TOKEN"] != "web-token" || len(r.Secrets) != 1 {
		t.Errorf("secrets: %v", r.Secrets)
	}
	if strings.Contains(r.Compose, "web-token") {
		t.Error("the Compose file names the secret")
	}
	if len(r.Files) != 2 || r.Files[0].Path != "files/0-site.conf" || r.Files[0].Mode != 0o644 || r.Files[1].Mode != 0o755 {
		t.Errorf("files: %+v", r.Files)
	}
}

func TestRenderMinimal(t *testing.T) {
	r, err := Render(Spec{Image: "redis:7"}, Target{ID: testID})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "minimal.yaml", r.Compose)
}

func TestRenderRestartPolicies(t *testing.T) {
	for in, want := range map[string]string{"": "unless-stopped", RestartNo: `"no"`, RestartAlways: "always", RestartUnlessStopped: "unless-stopped"} {
		r, err := Render(Spec{Image: "redis:7", Restart: in}, Target{ID: testID})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(r.Compose, "restart: "+want+"\n") {
			t.Errorf("%q: %s", in, r.Compose)
		}
	}
}

func TestRenderShellHealthCheck(t *testing.T) {
	r, err := Render(Spec{Image: "redis:7", Health: &Health{Command: []string{"redis-cli ping | grep PONG"}}}, Target{ID: testID})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Compose, "- CMD-SHELL\n") || strings.Contains(r.Compose, "interval") {
		t.Error(r.Compose)
	}
}

func TestRenderRawCompose(t *testing.T) {
	raw := "services:\n  db:\n    image: postgres:17\n    environment:\n      POSTGRES_PASSWORD: ${PW}\n"
	s := Spec{Compose: raw, Env: []EnvVar{{Name: "PW", Value: EnvValue{Secret: &SecretRef{Name: "db"}}}},
		Files: []File{{Path: "/init.sql", Content: "select 1;"}}}
	r, err := Render(s, Target{ID: testID})
	if err != nil {
		t.Fatal(err)
	}
	if r.Compose != raw || r.Secrets["PW"] != "db" || len(r.Files) != 1 {
		t.Errorf("%+v", r)
	}
}

// An earlier release's mesh bind, and the default, publish on loopback.
func TestRenderMeshBindIsLoopback(t *testing.T) {
	r, err := Render(Spec{Image: "redis:7", Ports: []Port{{Container: 6379}, {Container: 6380, Bind: BindMesh}}}, Target{ID: testID})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(r.Compose, "host_ip: 127.0.0.1") != 2 {
		t.Fatal(r.Compose)
	}
}

func TestCheck(t *testing.T) {
	if p := Check(full()); len(p) != 0 {
		t.Fatal(p)
	}
	cases := map[string]Spec{
		"image":             {},
		"digest":            {Image: "x", Digest: "sha256:12"},
		"env.0.name":        {Image: "x", Env: []EnvVar{{Name: "1A", Value: lit("")}}},
		"env.0.value":       {Image: "x", Env: []EnvVar{{Name: "A"}}},
		"ports.0.container": {Image: "x", Ports: []Port{{Container: 70000}}},
		"ports.1.host":      {Image: "x", Ports: []Port{{Container: 80}, {Container: 81, Host: 80}}},
		"ports.0.bind":      {Image: "x", Ports: []Port{{Container: 80, Bind: "lan"}}},
		"mounts.0.target":   {Image: "x", Mounts: []Mount{{Kind: MountTmpfs, Target: "data"}}},
		"mounts.0.volume":   {Image: "x", Mounts: []Mount{{Kind: MountNamed, Target: "/d", Volume: "-x"}}},
		"mounts.0.source":   {Image: "x", Mounts: []Mount{{Kind: MountBind, Target: "/d", Source: "rel"}}},
		"files.0.path":      {Image: "x", Mounts: []Mount{{Kind: MountTmpfs, Target: "/a"}}, Files: []File{{Path: "/a"}}},
		"restart":           {Image: "x", Restart: "sometimes"},
		"health.command":    {Image: "x", Health: &Health{}},
		"memoryBytes":       {Image: "x", MemoryBytes: 1024},
		"env.0.name.secret": {Image: "x", Env: []EnvVar{{Name: "PATH", Value: EnvValue{Secret: &SecretRef{Name: "p"}}}}},
	}
	for want, s := range cases {
		want = strings.TrimSuffix(want, ".secret")
		p := Check(s)
		if len(p) == 0 || strings.Join(p[0].Path, ".") != want {
			t.Errorf("%s: %v", want, p)
		}
	}
}

func TestSpecPlainRoundTrip(t *testing.T) {
	s := full().Normalized()
	back, err := SpecFromPlain(s.Plain())
	if err != nil {
		t.Fatal(err)
	}
	a, b := s.Plain(), back.Plain()
	if len(a) != len(b) {
		t.Fatalf("%v\n%v", a, b)
	}
}
