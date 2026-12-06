package cli

import (
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/facetcall"
)

// The command line reads K=V words through facetcall, so a feature
// method's input is typed the same way on the command line and in the
// action jobs rookery serve runs. A bad word is a mistake on the command
// line here.

// parseFields reads NAME=VALUE words as the fields they name of the
// struct st, each as its field's type, by field name: a profile's config
// or settings, which leave the other fields to their defaults.
func parseFields(f *schema.Facet, st *schema.TypeDef, words []string) (map[string]any, error) {
	m, err := facetcall.Fields(f, st, words)
	if err != nil {
		return nil, usageError{err}
	}
	return m, nil
}

// parseKVPlain is parseKV with the value by field name, as a ValueMap
// carries it.
func parseKVPlain(f *schema.Facet, st *schema.TypeDef, words []string) (map[string]any, error) {
	m, err := facetcall.KVPlain(f, st, words)
	if err != nil {
		return nil, usageError{err}
	}
	return m, nil
}
