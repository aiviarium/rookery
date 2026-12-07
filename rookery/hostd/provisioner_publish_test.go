//go:build linux

package hostd_test

import (
	"context"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

// configurable is a provisioner whose one argument's default the test sets,
// as the offering feature's config would.
type configurable struct {
	machine.Provisioner
	image string
}

func (p *configurable) Arguments() []schema.Field {
	return []schema.Field{machine.Arg("image", machine.Text, "Image", "", p.image)}
}

func (p *configurable) Check(context.Context) machine.Health {
	return machine.Health{State: machine.Ready}
}

// TestPublishReplacesAChangedProvisionerFacet: a provisioner's facet follows
// its arguments' defaults, so a changed definition must replace the published
// facet without a restart.
func TestPublishReplacesAChangedProvisionerFacet(t *testing.T) {
	p := &configurable{image: "images:one"}
	h := startWith(t, func(o *hostd.Options) {
		o.Ansible = &fakeansible.Ansible{}
		o.Provisioners = map[string]machine.Provisioner{"incus/container": p}
	})
	name := hostd.ProvisionerFacet(h.name, "incus/container")
	defaultImage := func() string {
		f := h.ada.Session().PeerFacet(name)
		if f == nil {
			return ""
		}
		args := machine.ArgumentsOf(f)
		if args == nil {
			return ""
		}
		for _, fd := range args.Fields {
			if fd.Name == "image" {
				return plugindef.AnnotationText(fd.Annotations, "rookery.ui.default")
			}
		}
		return ""
	}
	apply := func(rev uint64) {
		b := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{
			{Feature: "incus/server", Config: map[string]any{"virtual_machines": false}}}}, rev)
		res, err := h.applyBundle(t, b, b.Data, rev, false)
		if err != nil || res.result["ok"] != true {
			t.Fatalf("apply %d: %v %v", rev, res, err)
		}
		h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })
	}
	apply(1)
	if got := defaultImage(); got != "images:one" {
		t.Fatalf("the provisioner's default: %q", got)
	}
	p.image = "images:two"
	apply(2)
	if got := defaultImage(); got != "images:two" {
		t.Fatalf("after the definition changed: %q", got)
	}
}
