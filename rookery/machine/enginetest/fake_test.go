package enginetest_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/machine/enginetest"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
)

func TestFakeIncus(t *testing.T) {
	t.Parallel()
	f := fakeincus.New(t.TempDir())
	f.Aliases = []string{"rookery-machine"}
	enginetest.Incus(t, f, "rk5a-contract-incus", "rookery-machine")
}

func TestFakeDocker(t *testing.T) {
	t.Parallel()
	f := fakedocker.New(t.TempDir())
	f.Images = []string{"rookery-machine:latest"}
	enginetest.Docker(t, f, "rk5a-contract", "rookery-machine:latest")
}
