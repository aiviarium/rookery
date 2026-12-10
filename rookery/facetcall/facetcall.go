// Package facetcall finds a host's feature facets and reads an action
// method's input from NAME=VALUE words. The command line and rookery
// serve's action jobs use it, so the words a client types and the words a
// job carries mean the same.
package facetcall

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
)

// The one reader of K=V words: each value is read as the Sparrow type of
// its field in a struct type the peer's schema (or a plugin's stored
// definition) gives, so a profile's feature values, a machine's arguments
// and a feature method's input are typed the same way.

// KV reads NAME=VALUE words as a value of the struct st of facet f.
func KV(f *schema.Facet, st *schema.TypeDef, words []string) (value.Struct, error) {
	plain, err := Fields(f, st, words)
	if err != nil {
		return nil, err
	}
	s, err := sval.StructFromPlain(f, st, plain, "")
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Fields reads NAME=VALUE words as the fields they name of the struct st,
// each as its field's type, by field name: a profile's config or settings,
// which leave the other fields to their defaults.
func Fields(f *schema.Facet, st *schema.TypeDef, words []string) (map[string]any, error) {
	plain := map[string]any{}
	for _, w := range words {
		k, v, ok := strings.Cut(w, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%q is not NAME=VALUE", w)
		}
		fd := fieldNamed(st, k)
		if fd == nil {
			return nil, fmt.Errorf("%s takes no %s; it takes %s", structLabel(st), k, fieldNames(st))
		}
		x, err := sval.ParseText(f, fd.Type, v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		plain[k] = sval.ToPlain(f, fd.Type, x)
	}
	return plain, nil
}

// KVPlain is KV with the value by field name, as a ValueMap carries it.
func KVPlain(f *schema.Facet, st *schema.TypeDef, words []string) (map[string]any, error) {
	s, err := KV(f, st, words)
	if err != nil {
		return nil, err
	}
	m, _ := sval.ToPlain(f, schema.Named(st.ID), s).(map[string]any)
	return m, nil
}

func fieldNamed(st *schema.TypeDef, name string) *schema.Field {
	for i := range st.Fields {
		if st.Fields[i].Name == name && !st.Fields[i].Removed() {
			return &st.Fields[i]
		}
	}
	return nil
}

func fieldNames(st *schema.TypeDef) string {
	var out []string
	for _, f := range st.Fields {
		if !f.Removed() {
			out = append(out, f.Name)
		}
	}
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, ", ")
}

func structLabel(st *schema.TypeDef) string {
	if st.Name == "" {
		return "it"
	}
	return st.Name
}

// MethodOf finds a method of a facet by "Service.method" or by its name.
func MethodOf(f *schema.Facet, name string) (*schema.Method, string, error) {
	svc, m, qualified := strings.Cut(name, ".")
	if !qualified {
		m, svc = svc, ""
	}
	var found []string
	var out *schema.Method
	var outSvc string
	for i := range f.Services {
		s := &f.Services[i]
		if svc != "" && s.Name != svc {
			continue
		}
		for j := range s.Methods {
			if s.Methods[j].Name == m {
				out, outSvc = &s.Methods[j], s.Name
				found = append(found, s.Name+"."+m)
			}
		}
	}
	switch len(found) {
	case 0:
		var all []string
		for _, s := range f.Services {
			for _, x := range s.Methods {
				all = append(all, x.Name)
			}
		}
		return nil, "", fmt.Errorf("%s has no method %s; it has %s", f.Name, name, strings.Join(all, ", "))
	case 1:
		return out, outSvc, nil
	}
	return nil, "", fmt.Errorf("%s has %s; say which", f.Name, strings.Join(found, " and "))
}

// InputOf reads a method's input from words: K=V for a struct, nothing for
// Unit, one word for anything else.
func InputOf(f *schema.Facet, m *schema.Method, ws []string) (any, error) {
	t := m.Input
	if t.Kind == schema.RefNamed && t.ID == schema.TypeUnit {
		if len(ws) > 0 {
			return nil, fmt.Errorf("%s takes no input", m.Name)
		}
		return nil, nil
	}
	if t.Kind == schema.RefNamed {
		if td := typeDef(f, t.ID); td != nil && td.Kind == schema.KindStruct {
			return KV(f, td, ws)
		}
	}
	if len(ws) != 1 {
		return nil, fmt.Errorf("%s takes one value", m.Name)
	}
	v, err := sval.ParseText(f, t, ws[0])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", m.Name, err)
	}
	return v, nil
}

func typeDef(f *schema.Facet, id uint64) *schema.TypeDef {
	for i := range f.Types {
		if f.Types[i].ID == id {
			return &f.Types[i]
		}
	}
	return nil
}

// FeatureFacets are a host's feature facets, found by the interface they
// implement (rookery.applying.features.discover_by_interface).
func FeatureFacets(n *node.Node, hostFacet string) []*schema.Facet {
	s := n.Session()
	if s == nil {
		return nil
	}
	st := s.PeerSchema()
	if st == nil {
		return nil
	}
	hash := interfaces.Feature.Hash()
	sc := st.Schema()
	var out []*schema.Facet
	for i := range sc.Facets {
		f := &sc.Facets[i]
		if !bytes.Equal(f.Implements, hash) {
			continue
		}
		if f.Name != hostFacet && !strings.HasPrefix(f.Name, hostFacet+".") {
			continue
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// FeatureFacetOf finds a host's feature facet by the annotation that names
// its plugin/feature.
func FeatureFacetOf(n *node.Node, hostFacet, id string) *schema.Facet {
	for _, f := range FeatureFacets(n, hostFacet) {
		if plugindef.AnnotationText(f.Annotations, "rookery.feature") == id {
			return f
		}
	}
	return nil
}

// PeerFeatureFacet waits briefly for the hub to list a feature's facet.
func PeerFeatureFacet(n *node.Node, hostFacet, id, missing string) (*schema.Facet, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		if f := FeatureFacetOf(n, hostFacet, id); f != nil {
			return f, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s", missing)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
