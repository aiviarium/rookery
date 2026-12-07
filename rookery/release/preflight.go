package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/compat"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

// ManifestFile is the release manifest's name among a release's files.
const ManifestFile = "release.json"

// Manifest fetches a release's release.json, checks it against the
// release's SHA256SUMS and reads it. It answers the file as it was read
// too, so it can be kept.
func (s Source) Manifest(ctx context.Context, tag string) ([]byte, *compat.Manifest, error) {
	sums, err := s.Sums(ctx, tag)
	if err != nil {
		return nil, nil, err
	}
	sum, ok := sums[ManifestFile]
	if !ok {
		return nil, nil, fmt.Errorf("the SHA256SUMS of %s lists no %s", tag, ManifestFile)
	}
	b, err := s.get(ctx, s.file(tag, ManifestFile), maxSmall, RequestTimeout)
	if err != nil {
		return nil, nil, err
	}
	if h := sha256.Sum256(b); !bytes.Equal(h[:], sum) {
		return nil, nil, fmt.Errorf("the %s of %s is not the file its SHA256SUMS names", ManifestFile, tag)
	}
	m, err := compat.ParseManifest(b)
	if err != nil {
		return nil, nil, fmt.Errorf("the %s of %s: %w", ManifestFile, tag, err)
	}
	return b, m, nil
}

// Blocker is an installed plugin that would stop working on a release,
// or the release's manifest that is missing, so nothing can be checked.
type Blocker struct {
	// Plugin and Version are the installed plugin's; empty for a missing
	// manifest.
	Plugin, Version string
	// Message says what would break and what to do.
	Message string
}

// Blockers checks every installed plugin's requires against what the
// manifest of the release target provides: requires.rookery against
// rookery.plugin-api, and each capability against
// rookery.capability.<name>. A nil manifest, which missing says the reason
// for, is one blocker of its own. Blockers are in the order of the
// plugins' ids.
func Blockers(target string, m *compat.Manifest, missing string, plugins []*plugindef.Manifest) []Blocker {
	target = strings.TrimPrefix(target, "v")
	if m == nil {
		return []Blocker{{Message: fmt.Sprintf("The installed plugins can't be checked against Rookery %s: %s. Upgrade with force to go ahead without the check.", target, missing)}}
	}
	ps := append([]*plugindef.Manifest{}, plugins...)
	sort.Slice(ps, func(i, j int) bool { return ps[i].ID < ps[j].ID })
	api := m.Provides[PluginAPIContract]
	shown := api
	if shown == "" {
		shown = "none"
	}
	var out []Blocker
	for _, p := range ps {
		if r := p.Requires.Rookery; r != "" {
			ok := false
			if api != "" {
				ok, _ = plugindef.InRange(api, r)
			}
			if !ok {
				out = append(out, Blocker{Plugin: p.ID, Version: p.Version, Message: fmt.Sprintf(
					"Rookery %s has plugin API %s, and the installed plugin %s %s needs %s: it would stop working. Update the plugin's source first, or upgrade with force.",
					target, shown, p.ID, p.Version, r)})
			}
		}
		for _, c := range p.Requires.Capabilities {
			if _, ok := m.Provides[CapabilityContract+c]; !ok {
				out = append(out, Blocker{Plugin: p.ID, Version: p.Version, Message: fmt.Sprintf(
					"Rookery %s has plugin API %s, and the installed plugin %s %s needs capability %s, which Rookery %s drops: it would stop working. Update the plugin's source first, or upgrade with force.",
					target, shown, p.ID, p.Version, c, target)})
			}
		}
	}
	return out
}

// MeshContract is the interface a release that runs the mesh provides.
const MeshContract = "rookery.mesh"

// MeshBlocker is the blocker of a release that runs no mesh, which its
// manifest says by providing no rookery.mesh, while hosts are still on the
// mesh: they would lose their link
// (rookery.network.mesh_leftovers.upgrade_waits_for_mesh_hosts). Nil
// without such hosts, or without a manifest, which is a blocker already.
func MeshBlocker(target string, m *compat.Manifest, notMoved []string) *Blocker {
	if m == nil || len(notMoved) == 0 {
		return nil
	}
	if _, ok := m.Provides[MeshContract]; ok {
		return nil
	}
	names := append([]string{}, notMoved...)
	sort.Strings(names)
	return &Blocker{Message: fmt.Sprintf(
		"Rookery %s runs no mesh, and these hosts are still on it: %s. They would lose their link. Let them move to a direct link first (each needs to be online), or upgrade with force and run rookery host rehome as root on each.",
		strings.TrimPrefix(target, "v"), strings.Join(names, ", "))}
}
