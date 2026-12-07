package hostd

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/rk"
)

// TestProvisionerDefaultsFromFeatureConfig: the provisioner hostd builds
// from a feature's offer reads that feature's config on the host for the
// defaults of its arguments.
func TestProvisionerDefaultsFromFeatureConfig(t *testing.T) {
	d := &Daemon{o: Options{Version: "test"}}
	incusConfig := map[string]any{"pool": "tank", "bridge": "br0", "container_image": "images:debian/13",
		"vm_image": "images:debian/13/cloud", "vm_cpus": 4, "vm_memory": "8GiB"}
	container := d.provisioner(incus.TypeContainer, incusConfig)
	if container == nil {
		t.Fatal("no incus/container provisioner")
	}
	if got := machine.Defaults(container.Arguments(), rk.Values{}); got["image"] != "images:debian/13" || got["pool"] != "tank" || got["network"] != "br0" {
		t.Fatalf("incus/container: %v", got)
	}
	vm := d.provisioner(incus.TypeVM, incusConfig)
	if vm == nil {
		t.Fatal("no incus/vm provisioner")
	}
	if got := machine.Defaults(vm.Arguments(), rk.Values{}); got["image"] != "images:debian/13/cloud" || got["cpus"] != "4" || got["memory"] != "8GiB" {
		t.Fatalf("incus/vm: %v", got)
	}
	dock := d.provisioner(docker.Type, map[string]any{"image": "studio-machine:1", "sysbox": true})
	if dock == nil {
		t.Fatal("no docker/container provisioner")
	}
	if got := machine.Defaults(dock.Arguments(), rk.Values{}); got["image"] != "studio-machine:1" {
		t.Fatalf("docker/container: %v", got)
	}
}
