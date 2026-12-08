//go:build linux

package install

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func script(t *testing.T, path, version string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho rookery "+version+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// The container runs the programs an upgrade kept only while they are of
// a newer release than the image's (rookery.setup.docker.docker_newer_program),
// and an upgrade starts from a copy of the image's.
func TestDockerPrograms(t *testing.T) {
	ctx := context.Background()
	dir, image := t.TempDir(), filepath.Join(t.TempDir(), "rookery")
	old := DockerImageProgram
	DockerImageProgram = image
	t.Cleanup(func() { DockerImageProgram = old })
	script(t, image, "0.9.0")
	if r, s := DockerPrograms(ctx, dir); r != image || s != SparrowPath {
		t.Fatalf("with nothing kept: %s %s", r, s)
	}
	kept := func(v string) {
		script(t, filepath.Join(dir, "rookery"), v)
		if err := os.WriteFile(filepath.Join(dir, "sparrow"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	kept("0.9.1")
	if r, s := DockerPrograms(ctx, dir); r != filepath.Join(dir, "rookery") || s != filepath.Join(dir, "sparrow") {
		t.Fatalf("with a newer release kept: %s %s", r, s)
	}
	if err := SeedDockerPrograms(ctx, dir); err != nil {
		t.Fatal(err)
	}
	// A project moved to a newer image runs the image's.
	script(t, image, "0.10.0")
	if r, _ := DockerPrograms(ctx, dir); r != image {
		t.Fatalf("with a newer image: %s", r)
	}
	kept("broken")
	if r, _ := DockerPrograms(ctx, dir); r != image {
		t.Fatalf("with a kept program that prints no version: %s", r)
	}
}

// Seeding copies the image's programs into the folder an upgrade replaces
// them in.
func TestSeedDockerPrograms(t *testing.T) {
	ctx := context.Background()
	dir, imageDir := filepath.Join(t.TempDir(), "bin"), t.TempDir()
	old := DockerImageProgram
	DockerImageProgram = filepath.Join(imageDir, "rookery")
	t.Cleanup(func() { DockerImageProgram = old })
	script(t, DockerImageProgram, "0.9.0")
	if _, err := os.Stat(SparrowPath); err != nil {
		t.Skip("no hub program at " + SparrowPath + " to copy")
	}
	if err := SeedDockerPrograms(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if v := programVersion(ctx, filepath.Join(dir, "rookery")); v != "0.9.0" {
		t.Fatalf("the seeded program is %q", v)
	}
}
