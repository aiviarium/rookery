// Package meshleftover is what is left of the Nebula mesh an earlier
// release set up: enough to find it on a machine and take it away
// (rookery.network.mesh_leftovers).
package meshleftover

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const (
	// Unit is the unit an earlier release ran Nebula as.
	Unit = "rookery-mesh.service"
	// ProfileName is the mesh profile's file name in the mesh's directory.
	ProfileName = "mesh.json"
	// HostsPath is the system's hosts file, where the mesh kept its names.
	HostsPath = "/etc/hosts"

	begin = "# BEGIN rookery mesh (written by Rookery; edits here are replaced)"
	end   = "# END rookery mesh"
)

// Present reports whether dir holds a mesh profile.
func Present(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ProfileName))
	return err == nil
}

// HostsFile is the hosts file the profile in dir named; "" when it named
// none or cannot be read.
func HostsFile(dir string) string { return read(dir).HostsFile }

// Control reports whether the profile in dir is the server's own: the
// server takes its leftovers away, not a host daemon on it.
func Control(dir string) bool { return read(dir).Role == "control" }

type profile struct {
	Role      string `json:"role"`
	HostsFile string `json:"hostsFile"`
}

func read(dir string) profile {
	var p profile
	if dir == "" {
		return p
	}
	if b, err := os.ReadFile(filepath.Join(dir, ProfileName)); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	return p
}

// DropNames removes the mesh's block of names from a hosts file, and
// leaves every other line as it is. A missing file is not an error.
func DropNames(path string) error {
	old, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	b := withoutNames(old)
	if bytes.Equal(b, old) {
		return nil
	}
	return os.WriteFile(path, b, 0o644)
}

func withoutNames(content []byte) []byte {
	var keep [][]byte
	in := false
	for _, l := range bytes.SplitAfter(content, []byte("\n")) {
		t := strings.TrimSpace(string(l))
		switch {
		case t == begin:
			in = true
			continue
		case t == end && in:
			in = false
			continue
		case in, len(l) == 0:
			continue
		}
		keep = append(keep, l)
	}
	out := bytes.Join(keep, nil)
	if len(out) > 0 && !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, '\n')
	}
	return out
}
