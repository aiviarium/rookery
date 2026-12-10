package gen

import (
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
)

// annText is the text of an annotation, "" when there is none.
func annText(a schema.Annotations, key string) string {
	v, ok := a[key]
	if !ok {
		return ""
	}
	x, err := cbor.Decode(v, cbor.Options{})
	if err != nil {
		return ""
	}
	s, _ := x.(string)
	return s
}
