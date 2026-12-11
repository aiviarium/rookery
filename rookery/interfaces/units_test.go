package interfaces_test

import (
	"maps"
	"regexp"
	"slices"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// A number that measures something carries its unit
// (rookery.clients.views.numbers_carry_units), so a renderer draws bytes as
// sizes and milliseconds as durations. What is no measure is named here:
// versions and positions, ids, ports and permission bits, exit statuses,
// page sizes, the bounds a setting declares and a match's rank.
var notMeasures = map[string]bool{
	// versions and positions
	"revision": true, "rev": true, "base": true, "ifRev": true, "ifRevision": true, "profileRevision": true,
	"seq": true, "lastSeq": true, "readSeq": true, "before": true, "after": true, "version": true, "fence": true,
	"generation": true, "turn": true, "ordinal": true, "index": true, "logSize": true, "cursorRow": true, "cursorCol": true,
	// ids, ports and permission bits
	"id": true, "pid": true, "ppid": true, "uid": true, "port": true, "callbackPort": true, "mode": true,
	// results and paging
	"exit": true, "exitCode": true, "status": true, "priority": true, "limit": true, "next": true,
	// a rank and a setting's bounds, which are in the setting's own unit
	"score": true, "minimum": true, "maximum": true, "int": true, "float": true,
	// ports, and the steps of a progress in its own thing
	"PortSpec.container": true, "PortSpec.host": true, "PublishedPort.container": true, "PublishedPort.host": true,
	"Progress.done": true, "Progress.total": true,
}

// A unit is one that UCUM and OpenTelemetry write: bytes, seconds,
// milliseconds, a share of 100, a ratio, or a count in braces.
var unitText = regexp.MustCompile(`^(By|s|ms|%|1|\{[a-z]+\})$`)

func isNumber(types map[uint64]*schema.TypeDef, r schema.TypeRef) bool {
	switch builtin(types, r) {
	case schema.TypeInt, schema.TypeUint, schema.TypeFloat32, schema.TypeFloat64:
		return true
	}
	return false
}

func TestNumbersCarryTheirUnits(t *testing.T) {
	// The core library's error details are Sparrow's types, which a facet
	// carries as they are and no tree here describes.
	core := map[uint64]bool{}
	coreTypes, _ := interfaces.ErrorDetailTypes()
	for _, td := range coreTypes {
		core[td.ID] = true
	}
	used := map[string]bool{}
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		types := typesOf(f)
		for _, td := range f.Types {
			if core[td.ID] {
				continue
			}
			for _, fl := range td.Fields {
				if fl.Removed() || !isNumber(types, fl.Type) {
					continue
				}
				where := d.Name + "'s " + td.Name + "." + fl.Name
				unit := viewsiface.Unit(fl.Annotations)
				key := ""
				for _, k := range []string{td.Name + "." + fl.Name, fl.Name} {
					if notMeasures[k] {
						key = k
					}
				}
				switch {
				case unit != "":
					if !unitText.MatchString(unit) {
						t.Errorf("%s has the unit %q, which is no UCUM unit of bytes, time, a share, a ratio or a count", where, unit)
					}
				case key != "":
					used[key] = true
				default:
					t.Errorf("%s is a number with no @unit; give it one, or list it as no measure", where)
				}
			}
		}
	}
	for k := range notMeasures {
		if !used[k] {
			t.Errorf("%q is listed as no measure but no number of that name lacks a unit", k)
		}
	}
}

// What the units say, for the numbers a person reads most.
func TestUnitsOfWhatPeopleRead(t *testing.T) {
	want := map[string]map[string]string{
		"rookery.host": {
			"StorageStatus.freeBytes": "By", "StorageStatus.totalBytes": "By", "Memory.used": "By", "Filesystem.available": "By",
			"Stats.uptimeMs": "ms", "Stats.cpu": "1", "Stats.cpus": "{cpu}", "Process.cpu": "1", "Process.memory": "By",
			"ExecRequest.timeoutMs": "ms", "HostEvent.freeBytes": "By", "UnitCounts.failed": "{unit}",
		},
		"rookery.services": {"HealthSpec.intervalMs": "ms", "ServiceSpec.memoryBytes": "By", "Volume.sizeBytes": "By"},
		"rookery.jobs":     {"LeaseRequest.ttlMs": "ms", "Job.attempt": "{attempt}"},
		"rookery.messages": {"Attachment.size": "By", "Conversation.unread": "{message}"},
	}
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		got := map[string]string{}
		for _, td := range f.Types {
			for _, fl := range td.Fields {
				got[td.Name+"."+fl.Name] = viewsiface.Unit(fl.Annotations)
			}
		}
		for field, unit := range want[d.Name] {
			if got[field] != unit {
				t.Errorf("%s's %s has the unit %q, want %q", d.Name, field, got[field], unit)
			}
		}
		delete(want, d.Name)
	}
	if left := slices.Sorted(maps.Keys(want)); len(left) > 0 {
		t.Errorf("no interface %v", left)
	}
}
