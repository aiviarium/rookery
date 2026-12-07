// Package catalogue is the curated package catalogue: entries in groups
// such as office, graphics and cli, with a label, a description and an
// approximate installed size. It is embedded in the server, and facets
// add entries plugins bring (Source) before serving it.
package catalogue

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

//go:embed catalogue.json
var catalogueJSON []byte

// Entry is one package of the catalogue.
type Entry struct {
	// ID is <source>:<name>, such as apt:gimp or npm:@biomejs/biome.
	ID string `json:"id"`
	// Label is a short name for people.
	Label string `json:"label"`
	// Description says what it is, in one line.
	Description string `json:"description"`
	// Group is office, graphics, documents-ocr, build, cli, fonts, python
	// or node.
	Group string `json:"group"`
	// Size is its approximate installed size in bytes, when known.
	Size int64 `json:"size,omitempty"`
}

// Source answers entries a plugin adds. Rookery sets it while it builds
// its facets; nil means the catalogue alone.
type Source func() []Entry

// Plugin is where plugin entries come from; nil means there are none.
var Plugin Source

// groups is the catalogue's order of groups.
var groups = []string{"office", "graphics", "documents-ocr", "build", "cli", "fonts", "python", "node"}

var (
	coreOnce sync.Once
	core     []Entry
	coreErr  error
)

// Core is the catalogue embedded in the server, in file order. It is
// parsed once.
func Core() []Entry {
	coreOnce.Do(func() {
		var file struct {
			Entries []Entry `json:"entries"`
		}
		if coreErr = json.Unmarshal(catalogueJSON, &file); coreErr == nil {
			core = file.Entries
		}
	})
	if coreErr != nil {
		panic(fmt.Sprintf("catalogue.json: %v", coreErr))
	}
	return append([]Entry{}, core...)
}

// Merge adds the plugin entries to the core's. A plugin entry wins on
// the same id; the others come after the core's.
func Merge(core, plugin []Entry) []Entry {
	out := make([]Entry, 0, len(core)+len(plugin))
	at := make(map[string]int, len(core)+len(plugin))
	for _, e := range core {
		at[e.ID] = len(out)
		out = append(out, e)
	}
	for _, e := range plugin {
		if i, ok := at[e.ID]; ok {
			out[i] = e
			continue
		}
		at[e.ID] = len(out)
		out = append(out, e)
	}
	return out
}

// Match filters entries by text, group and sources, and orders them by
// group and then label. Text matches the id, label or description, case
// insensitive. An empty filter takes everything.
func Match(entries []Entry, text, group string, sources []string) []Entry {
	text = strings.ToLower(text)
	want := make(map[string]bool, len(sources))
	for _, s := range sources {
		want[s] = true
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if group != "" && e.Group != group {
			continue
		}
		if len(want) > 0 && !want[sourceOf(e.ID)] {
			continue
		}
		if text != "" && !strings.Contains(strings.ToLower(e.ID), text) &&
			!strings.Contains(strings.ToLower(e.Label), text) &&
			!strings.Contains(strings.ToLower(e.Description), text) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		gi, gj := groupRank(out[i].Group), groupRank(out[j].Group)
		if gi != gj {
			return gi < gj
		}
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// sourceOf is the source of a package id, such as apt in apt:gimp.
func sourceOf(id string) string {
	if i := strings.IndexByte(id, ':'); i >= 0 {
		return id[:i]
	}
	return ""
}

// groupRank is a group's place in the catalogue's order; groups it does
// not know come last.
func groupRank(group string) int {
	for i, g := range groups {
		if g == group {
			return i
		}
	}
	return len(groups)
}
