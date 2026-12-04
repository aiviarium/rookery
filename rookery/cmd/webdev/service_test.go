package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
)

func TestDevServiceFlags(t *testing.T) {
	if s, err := (devServiceFlags{}).parse(); s != nil || err != nil {
		t.Fatalf("no service: %v, %v", s, err)
	}
	for name, f := range map[string]devServiceFlags{
		"facets without a service":     {facets: "x"},
		"a service without facets":     {command: "prog"},
		"config that is not an object": {command: "prog", facets: "x", config: `[1]`},
		"a missing interface":          {command: "prog", facets: "x", interfaces: fileList{"/nonexistent/doc.cbor"}},
	} {
		if _, err := f.parse(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	doc := filepath.Join(t.TempDir(), "doc.cbor")
	if err := os.WriteFile(doc, []byte("doc"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := devServiceFlags{command: "prog --stdio  --x", facets: "a, b", config: `{"names": ["x"], "on": true, "ref": "main"}`, interfaces: fileList{doc}}.parse()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.command, []string{"prog", "--stdio", "--x"}) || !reflect.DeepEqual(s.facets, []string{"a", "b"}) || len(s.interfaces) != 1 {
		t.Fatalf("parsed: %+v", s)
	}
}

// The feature a dev service is recorded as decodes the way rookeryd decodes a feature of an apply, with
// the service's command and facets and the config it gets in ROOKERY_CONFIG.
func TestDevServiceRecord(t *testing.T) {
	s := &devService{command: []string{"prog", "--stdio"}, facets: []string{"a"}, config: map[string]any{"names": []any{"x", "y"}, "on": true, "ref": "main"}}
	rec, err := s.record()
	if err != nil {
		t.Fatal(err)
	}
	f, err := plugindef.DecodeFeature(rec.Definition)
	if err != nil {
		t.Fatal(err)
	}
	if f.Service == nil || !reflect.DeepEqual(f.Service.Command, s.command) || !reflect.DeepEqual(f.Service.Facets, s.facets) || f.Service.Account != "agent" {
		t.Fatalf("the service: %+v", f.Service)
	}
	cfg, err := provision.DecodeConfig(f, rec.Config, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, map[string]any{"names": []any{"x", "y"}, "on": true, "ref": "main"}) {
		t.Fatalf("the config: %v", cfg)
	}
	if _, err := (&devService{config: map[string]any{"n": 1.5}}).record(); err == nil || !strings.Contains(err.Error(), "string, a boolean or a list") {
		t.Fatalf("a number in the config: %v", err)
	}
}
