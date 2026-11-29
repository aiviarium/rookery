package enginetest_test

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/enginetest"
	"github.com/aiviarium/rookery/rookery/machine/incus"
)

// The real engines, with make engine-contract (ROOKERY_ENGINE_CONTRACT=1).
// It needs the machine image (make machine-images).

func real(t *testing.T) {
	if os.Getenv("ROOKERY_ENGINE_CONTRACT") == "" {
		t.Skip("the real engines run with make engine-contract")
	}
}

func image() string {
	if n := os.Getenv("ROOKERY_MACHINE_IMAGE"); n != "" {
		return n
	}
	return "rookery-machine"
}

func TestRealIncus(t *testing.T) {
	real(t)
	c, err := incus.New(incus.Options{Socket: os.Getenv("ROOKERY_INCUS_SOCKET")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	imgs, err := c.Images(ctx)
	if err != nil {
		t.Fatalf("this Incus does not answer: %v", err)
	}
	if !slices.ContainsFunc(imgs, func(i incus.Image) bool { return slices.Contains(i.Aliases, image()) }) {
		t.Fatalf("this Incus has no image %s; make machine-images makes it", image())
	}
	enginetest.Incus(t, c, "rk5a-contract-incus", image())
}

func TestRealDocker(t *testing.T) {
	real(t)
	enginetest.Docker(t, docker.NewClient(os.Getenv("ROOKERY_DOCKER_SOCKET")), "rk5a-contract", image()+":latest")
}
