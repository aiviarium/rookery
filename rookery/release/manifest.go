package release

import (
	"runtime/debug"
	"strings"

	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/platform/api/plugindef"
)

// Component is Rookery's name in release manifests.
const Component = "rookery"

// The contracts Rookery defines besides its interfaces: the plugin API a
// plugin's requires.rookery is a range of, and each capability a plugin's
// requires.capabilities names, at 1.0.0 while the release offers it.
const (
	PluginAPIContract  = "rookery.plugin-api"
	CapabilityContract = "rookery.capability."
	capabilityVersion  = "1.0.0"
)

// devVersion stands in for a build that is not a release, such as one made
// by go build, which says dev.
const devVersion = "0.0.0-dev"

// noCommit stands in for the commit of a build that records none.
const noCommit = "0000000000000000000000000000000000000000"

// Manifest is this program's release manifest (release.json): every
// interface it serves, the Sparrow protocol, the plugin API and the
// capabilities it offers, and what its command line calls, each as the
// caret of the version it was built with. version is the program's own,
// and commit the one it was built from; a build that has neither says
// 0.0.0-dev and forty zeros.
func Manifest(version, commit string, calls []*interfaces.Def) *compat.Manifest {
	m := &compat.Manifest{Schema: compat.SchemaVersion, Component: Component,
		Version: ManifestVersion(version), Commit: buildCommit(commit),
		Provides: map[string]string{}, Requires: map[string]string{}}
	for _, d := range interfaces.All() {
		m.Provides[d.Name] = d.Version
	}
	m.Provides["sparrow.protocol"] = compat.ProtocolVersion(session.ProtocolVersion)
	m.Provides[PluginAPIContract] = plugindef.APIVersion
	for c, on := range plugindef.Capabilities {
		if on {
			m.Provides[CapabilityContract+c] = capabilityVersion
		}
	}
	m.Requires["sparrow.protocol"] = "^" + compat.ProtocolVersion(session.ProtocolVersion)
	for _, d := range calls {
		m.Requires[d.Name] = "^" + d.Version
	}
	return m
}

// ManifestVersion is a program's version as a manifest writes it: without
// a leading v, and 0.0.0-dev for one that is not a version.
func ManifestVersion(v string) string {
	v = strings.TrimPrefix(v, "v")
	if _, err := compat.ParseVersion(v); err != nil {
		return devVersion
	}
	return v
}

// buildCommit is the commit set at link time, else the one Go recorded
// from the checkout it built in.
func buildCommit(commit string) string {
	if isCommit(commit) {
		return commit
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && isCommit(s.Value) {
				return s.Value
			}
		}
	}
	return noCommit
}

func isCommit(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
