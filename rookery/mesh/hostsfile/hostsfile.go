// Package hostsfile keeps the mesh's stable names in /etc/hosts, in a
// block of its own, for programs that resolve through the system: the
// hub's clients on the control host, rookeryd on hosts, and a person's
// machine that runs system Nebula (plan section 6). The rest of the file
// is left as it is.
package hostsfile

import (
	"bytes"
	"fmt"
	"net/netip"
	"os"
	"sort"
	"strings"
)

// The block's markers.
const (
	Begin = "# BEGIN rookery mesh (written by Rookery; edits here are replaced)"
	End   = "# END rookery mesh"
)

// Path is the system's hosts file.
const Path = "/etc/hosts"

// Render returns content with the block set to names (name → address);
// empty names remove the block.
func Render(content []byte, names map[string]string) ([]byte, error) {
	var keep [][]byte
	in := false
	for _, l := range bytes.SplitAfter(content, []byte("\n")) {
		t := strings.TrimSpace(string(l))
		switch {
		case t == Begin:
			in = true
			continue
		case t == End && in:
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
	if len(names) == 0 {
		return out, nil
	}
	ks := make([]string, 0, len(names))
	for k := range names {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	out = append(out, Begin+"\n"...)
	for _, k := range ks {
		a, err := netip.ParseAddr(names[k])
		if err != nil {
			return nil, fmt.Errorf("hostsfile: %s: %q is not an address", k, names[k])
		}
		if strings.ContainsAny(k, " \t\n#") || k == "" {
			return nil, fmt.Errorf("hostsfile: %q is not a host name", k)
		}
		out = append(out, fmt.Sprintf("%s\t%s\n", a, k)...)
	}
	out = append(out, End+"\n"...)
	return out, nil
}

// Update sets the block in the file at path, writing only on a change. It
// rewrites the file in place, since /etc/hosts may be a bind mount (in a
// container) that a rename would not reach.
func Update(path string, names map[string]string) (bool, error) {
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	b, err := Render(old, names)
	if err != nil {
		return false, err
	}
	if bytes.Equal(b, old) {
		return false, nil
	}
	return true, os.WriteFile(path, b, 0o644)
}
