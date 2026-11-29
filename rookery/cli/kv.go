package cli

import (
	"fmt"
	"strings"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// The one reader of K=V words: each value is read as the Sparrow type of
// its field in a struct type the peer's schema (or a plugin's stored
// definition) gives, so a profile's feature values, a machine's arguments
// and a feature method's input are typed the same way.

// parseKV reads NAME=VALUE words as a value of the struct st of facet f.
func parseKV(f *schema.Facet, st *schema.TypeDef, words []string) (value.Struct, error) {
	plain, err := parseFields(f, st, words)
	if err != nil {
		return nil, err
	}
	s, err := sval.StructFromPlain(f, st, plain, "")
	if err != nil {
		return nil, usageError{err}
	}
	return s, nil
}

// parseFields reads NAME=VALUE words as the fields they name of the
// struct st, each as its field's type, by field name: a profile's config
// or settings, which leave the other fields to their defaults.
func parseFields(f *schema.Facet, st *schema.TypeDef, words []string) (map[string]any, error) {
	plain := map[string]any{}
	for _, w := range words {
		k, v, ok := strings.Cut(w, "=")
		if !ok || k == "" {
			return nil, usagef("%q is not NAME=VALUE", w)
		}
		fd := fieldNamed(st, k)
		if fd == nil {
			return nil, usagef("%s takes no %s; it takes %s", structLabel(st), k, fieldNames(st))
		}
		x, err := sval.ParseText(f, fd.Type, v)
		if err != nil {
			return nil, usagef("%s: %v", k, err)
		}
		plain[k] = sval.ToPlain(f, fd.Type, x)
	}
	return plain, nil
}

// parseKVPlain is parseKV with the value by field name, as a ValueMap
// carries it.
func parseKVPlain(f *schema.Facet, st *schema.TypeDef, words []string) (map[string]any, error) {
	s, err := parseKV(f, st, words)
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

// methodOf finds a method of a facet by "Service.method" or by its name.
func methodOf(f *schema.Facet, name string) (*schema.Method, string, error) {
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
