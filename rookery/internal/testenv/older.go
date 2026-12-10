package testenv

import (
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/interfaces"
)

// OlderInterface is an earlier document of d, as a release before this one
// had it: the same interface at version, without the methods in drop
// ("Service.method"). It is a compatible predecessor of d's document when
// only methods were added since, so a host built from that release links.
func OlderInterface(t testing.TB, d *interfaces.Def, version string, drop ...string) *schema.Interface {
	t.Helper()
	old := d.Interface()
	old.Version = version
	gone := map[string]bool{}
	for _, n := range drop {
		gone[n] = true
	}
	for i := range old.Services {
		s := &old.Services[i]
		var keep []schema.Method
		for _, m := range s.Methods {
			if !gone[s.Name+"."+m.Name] {
				keep = append(keep, m)
				delete(gone, s.Name+"."+m.Name)
				continue
			}
			delete(gone, s.Name+"."+m.Name)
		}
		s.Methods = keep
	}
	prune(old)
	if err := old.Validate(); err != nil {
		t.Fatalf("the earlier %s: %v", d.ID(), err)
	}
	if h, _ := old.Hash(); string(h) == string(d.Hash()) {
		t.Fatalf("the earlier %s has the current hash", d.ID())
	}
	return old
}

// OlderFacet is a facet as a host built from an earlier release publishes
// it: its own definition, claiming iface's hash, and bringing iface as its
// node's document (sparrow.interfaceDocuments).
func OlderFacet(t testing.TB, name string, iface *schema.Interface) *node.Facet {
	t.Helper()
	claim, err := iface.Hash()
	if err != nil {
		t.Fatal(err)
	}
	f, err := node.NewFacet(name, iface.Version).Build()
	if err != nil {
		t.Fatal(err)
	}
	f.Def = *(&schema.Facet{Name: name, Version: iface.Version, Types: iface.Types, Services: iface.Services, Sigils: iface.Sigils,
		Implements: claim, Retired: []schema.Retired{}, Annotations: schema.Annotations{}}).Canonical()
	f.Interface = iface
	return f
}

// prune drops the types and sigils no method reaches any more.
func prune(i *schema.Interface) {
	types := map[uint64]*schema.TypeDef{}
	for j := range i.Types {
		types[i.Types[j].ID] = &i.Types[j]
	}
	seenT, seenS := map[uint64]bool{}, map[uint64]bool{}
	var walk func(r schema.TypeRef)
	walk = func(r schema.TypeRef) {
		switch r.Kind {
		case schema.RefMap:
			walk(*r.Key)
			walk(*r.Elem)
			return
		case schema.RefList, schema.RefOptional, schema.RefStream:
			walk(*r.Elem)
			return
		case schema.RefByteStream:
			return
		}
		t := types[r.ID]
		if t == nil || seenT[r.ID] {
			return
		}
		seenT[r.ID] = true
		switch t.Kind {
		case schema.KindStruct, schema.KindUnion:
			for _, f := range t.Fields {
				if !f.Removed() {
					walk(f.Type)
				}
			}
		case schema.KindEnum:
			for _, v := range t.Values {
				seenS[v] = true
			}
		case schema.KindAlias:
			walk(t.Target)
		}
	}
	for _, s := range i.Services {
		for _, m := range s.Methods {
			walk(m.Input)
			walk(m.Output)
			for _, e := range m.Errors {
				seenS[e] = true
			}
		}
	}
	var ts []schema.TypeDef
	for _, t := range i.Types {
		if seenT[t.ID] {
			ts = append(ts, t)
		}
	}
	var ss []schema.Sigil
	for _, g := range i.Sigils {
		if seenS[g.ID] {
			ss = append(ss, g)
		}
	}
	i.Types, i.Sigils = ts, ss
}
