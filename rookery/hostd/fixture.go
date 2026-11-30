//go:build linux

package hostd

import (
	"fmt"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/provision"
)

// WriteAppliedRecord writes a layout's record as if its last good apply
// applied these built-in features (plugin/feature) with their defaults,
// as a host of type typ. It is for tests of what needs a feature applied,
// such as the Docker service.
func WriteAppliedRecord(l Layout, typ string, features ...string) error {
	plugins, err := provision.Builtin()
	if err != nil {
		return err
	}
	var applied []provision.AppliedFeature
	for _, id := range features {
		pid, fid, _ := strings.Cut(id, "/")
		p := plugins[pid]
		if p == nil || p.Definition == nil {
			return fmt.Errorf("no built-in plugin %s", pid)
		}
		found := false
		for _, f := range p.Definition.Features {
			if f.ID != fid {
				continue
			}
			cfg, err := provision.EncodeConfig(f, nil)
			if err != nil {
				return err
			}
			applied = append(applied, provision.AppliedFeature{Plugin: pid, Version: p.Version, Feature: f, Config: cfg})
			found = true
		}
		if !found {
			return fmt.Errorf("no built-in feature %s", id)
		}
	}
	recs, err := FeatureRecords(applied)
	if err != nil {
		return err
	}
	r, err := ReadRecord(l)
	if err != nil {
		return err
	}
	good := &LastApply{Revision: 1, SHA256: strings.Repeat("0", 64), At: time.Now().UTC(), OK: true}
	r.Last, r.Good, r.Type, r.Applied = good, good, typ, recs
	return WriteRecord(l, r)
}
