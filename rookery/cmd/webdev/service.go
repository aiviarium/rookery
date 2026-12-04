package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/provision"
)

// A dev service is a program webdev runs on web-1 as the service of a feature, the way rookeryd runs a
// feature's service after an apply (hostd/services.go): the program speaks Sparrow on its standard input
// and output, gets ROOKERY_FEATURE, ROOKERY_NODE and ROOKERY_CONFIG, and rookeryd publishes its facets under
// web-1's node. It is how a client's own service is tried against a real host before a plugin that ships
// the service can be applied. webdev only: no production path reads these flags.

// devService is what the flags name.
type devService struct {
	command []string
	facets  []string
	config  map[string]any
	// interfaces are interface documents (the files plugins bring) the hub holds, so that it accepts the
	// service's claim to implement them.
	interfaces [][]byte
}

// devServiceFlags are the flags that describe a dev service.
type devServiceFlags struct {
	command, facets, config string
	interfaces              fileList
}

// fileList is a flag that repeats.
type fileList []string

func (f *fileList) String() string     { return strings.Join(*f, ",") }
func (f *fileList) Set(v string) error { *f = append(*f, v); return nil }

// devServiceID is the plugin and feature the service runs as: host.<id>.svc.webdev.service.<facet>.
const (
	devServicePlugin  = "webdev"
	devServiceFeature = "service"
)

// parse reads the flags, or returns nil for none.
func (f devServiceFlags) parse() (*devService, error) {
	if f.command == "" {
		if f.facets != "" || f.config != "" || len(f.interfaces) > 0 {
			return nil, errors.New("-service-facets, -service-config and -interface go with -service")
		}
		return nil, nil
	}
	s := &devService{command: strings.Fields(f.command)}
	for _, n := range strings.Split(f.facets, ",") {
		if n = strings.TrimSpace(n); n != "" {
			s.facets = append(s.facets, n)
		}
	}
	if len(s.facets) == 0 {
		return nil, errors.New("-service needs -service-facets, the names of the facets the service publishes")
	}
	if f.config != "" {
		if err := json.Unmarshal([]byte(f.config), &s.config); err != nil {
			return nil, fmt.Errorf("-service-config is a JSON object: %w", err)
		}
	}
	for _, p := range f.interfaces {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		s.interfaces = append(s.interfaces, b)
	}
	return s, nil
}

// configFields declares a field for each key of the config: a string, a boolean, or a list of strings.
func configFields(cfg map[string]any) ([]schema.Field, map[string]any, error) {
	str := schema.Named(schema.TypeString)
	var fields []schema.Field
	values := map[string]any{}
	names := make([]string, 0, len(cfg))
	for k := range cfg {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		switch v := cfg[k].(type) {
		case string:
			fields = append(fields, plugindef.ConfigField(k, str, k, nil))
			values[k] = v
		case bool:
			fields = append(fields, plugindef.ConfigField(k, schema.Named(schema.TypeBool), k, nil))
			values[k] = v
		case []any:
			list := make([]any, 0, len(v))
			for _, x := range v {
				s, ok := x.(string)
				if !ok {
					return nil, nil, fmt.Errorf("-service-config: %s is a list of strings", k)
				}
				list = append(list, s)
			}
			fields = append(fields, plugindef.ConfigField(k, schema.Optional(schema.List(str)), k, nil))
			values[k] = list
		default:
			return nil, nil, fmt.Errorf("-service-config: %s is a string, a boolean or a list of strings", k)
		}
	}
	return fields, values, nil
}

// record is the feature as the host's record of its last apply holds it.
func (s *devService) record() (hostd.FeatureRecord, error) {
	fields, values, err := configFields(s.config)
	if err != nil {
		return hostd.FeatureRecord{}, err
	}
	f := plugindef.Feature{ID: devServiceFeature, Label: "Service under development", HostTypes: []string{"managed"},
		Facet:   plugindef.FeatureFacet(devServicePlugin+"."+devServiceFeature, "1.0.0", fields...),
		Service: &plugindef.Service{Command: s.command, Account: "agent", Facets: s.facets}}
	cfg, err := provision.EncodeConfig(f, values)
	if err != nil {
		return hostd.FeatureRecord{}, err
	}
	recs, err := hostd.FeatureRecords([]provision.AppliedFeature{{Plugin: devServicePlugin, Version: "dev", Feature: f, Config: cfg}})
	if err != nil {
		return hostd.FeatureRecord{}, err
	}
	return recs[0], nil
}

// addTo puts the service among the features web-1 is recorded to have applied.
func (s *devService) addTo(l hostd.Layout) error {
	rec, err := s.record()
	if err != nil {
		return err
	}
	r, err := hostd.ReadRecord(l)
	if err != nil {
		return err
	}
	r.Applied = append(r.Applied, rec)
	return hostd.WriteRecord(l, r)
}

// interfaceDocs adds interface documents to the hub's, as the plugin runtime does for enabled plugins.
type interfaceDocs [][]byte

func (interfaceDocs) Facets() []*node.Facet    { return nil }
func (interfaceDocs) Changed() <-chan struct{} { return make(chan struct{}) }
func (d interfaceDocs) Extensions(context.Context) (map[string][]byte, error) {
	l := cbor.AppendArrayHead(nil, len(d))
	for _, b := range d {
		l = cbor.AppendBytes(l, b)
	}
	return map[string][]byte{hub.InterfacesExtension: l}, nil
}
