package tui

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed profiles/*.yaml
var builtin embed.FS

// Library is the profiles a host knows: those built into Rookery, then
// those in its folder, a file each, where a plugin's feature puts its own.
// A profile of a folder replaces a built-in one with its id.
type Library struct {
	Profiles []*Profile
	// Problems are the files that could not be read, and why.
	Problems []string
}

// Builtin is the profiles built into Rookery.
func Builtin() []*Profile {
	files, _ := builtin.ReadDir("profiles")
	var out []*Profile
	for _, f := range files {
		b, _ := builtin.ReadFile("profiles/" + f.Name())
		p, err := ParseProfile(b, "builtin:"+f.Name())
		if err != nil {
			// The tests read every built-in profile, so this is a bug.
			panic(err)
		}
		out = append(out, p)
	}
	return out
}

// LoadLibrary is the built-in profiles with those of a folder over them.
func LoadLibrary(dir string) *Library {
	l := &Library{}
	by := map[string]*Profile{}
	for _, p := range Builtin() {
		by[p.ID()] = p
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err == nil {
			var p *Profile
			if p, err = ParseProfile(b, f); err == nil {
				by[p.ID()] = p
				continue
			}
		}
		l.Problems = append(l.Problems, fmt.Sprintf("%s: %v", f, strings.TrimPrefix(err.Error(), f+": ")))
	}
	for _, p := range by {
		l.Profiles = append(l.Profiles, p)
	}
	sort.Slice(l.Profiles, func(i, j int) bool { return l.Profiles[i].ID() < l.Profiles[j].ID() })
	return l
}

// Get is the profile with an id, or nil.
func (l *Library) Get(id string) *Profile {
	for _, p := range l.Profiles {
		if p.ID() == id {
			return p
		}
	}
	return nil
}

// For is the profile for a program, by its process name, or nil.
func (l *Library) For(command string) *Profile {
	for _, p := range l.Profiles {
		if p.Matches(command, "") {
			return p
		}
	}
	return nil
}
