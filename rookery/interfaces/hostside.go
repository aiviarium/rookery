package interfaces

import "github.com/aiviarium/sparrow/go/schema"

// HostSide are the interfaces rookeryd implements. A host brings the
// documents of the interfaces it implements in-band, in the schema
// annotation sparrow.interfaceDocuments (node.Options.Interfaces), so a
// host built from an older release links with its own documents and the
// hub holds none of them.
func HostSide() []*Def { return []*Def{Host, Provisioner, Feature, Vcs, Forges, Packages} }

// Docs are the interface documents of defs, for node.Options.Interfaces.
func Docs(defs ...*Def) []*schema.Interface {
	out := make([]*schema.Interface, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.Interface())
	}
	return out
}
