package release

import (
	"context"
	"time"

	"github.com/aiviarium/sparrow/go/compat"

	"github.com/aiviarium/rookery/rookery/rk"
)

// Check is what the last look at the release source found, kept in
// Rookery's storage so every server sees the same one.
type Check struct {
	// Latest is the newest release's version as the source names it, "" before
	// the first successful check.
	Latest  string
	Notes   string
	Checked time.Time
	// Problem is why the last check failed; Latest is then the one before.
	Problem string
	// Manifest is the release.json of Latest, checked against its
	// SHA256SUMS, and ManifestProblem why there is none.
	Manifest        []byte
	ManifestProblem string
}

// ReleaseManifest reads Manifest; nil when there is none, with why.
func (c Check) ReleaseManifest() (*compat.Manifest, string) {
	if len(c.Manifest) == 0 {
		if c.ManifestProblem == "" {
			return nil, "its release.json was not read yet"
		}
		return nil, c.ManifestProblem
	}
	m, err := compat.ParseManifest(c.Manifest)
	if err != nil {
		return nil, err.Error()
	}
	return m, ""
}

// Newer reports whether the newest release is newer than the version that
// runs.
func (c Check) Newer(running string) bool { return c.Latest != "" && Newer(c.Latest, running) }

var checkKey = rk.StorageKey{Namespace: rk.RookeryNamespace, Scope: rk.StorageGlobal, Key: "release/check"}

// LastCheck reads the last check; the zero Check when there was none.
func LastCheck(ctx context.Context, p rk.State) (Check, error) {
	e, err := p.Storage().Get(ctx, checkKey)
	if err != nil || e == nil {
		return Check{}, err
	}
	v, _ := e.Value.(rk.Values)
	var c Check
	c.Latest, _ = v["latest"].(string)
	c.Notes, _ = v["notes"].(string)
	c.Problem, _ = v["problem"].(string)
	if m, _ := v["manifest"].(string); m != "" {
		c.Manifest = []byte(m)
	}
	c.ManifestProblem, _ = v["manifestProblem"].(string)
	if ms, ok := v["checkedAt"].(int64); ok {
		c.Checked = time.UnixMilli(ms).UTC()
	}
	return c, nil
}

// Look reads the source now and stores what it finds, with the newest
// release's manifest, which is read again until it has been read once. A
// source that does not answer is recorded as a problem, with the version
// found before.
func Look(ctx context.Context, p rk.State, s Source, now time.Time) (Check, error) {
	c, err := LastCheck(ctx, p)
	if err != nil {
		return c, err
	}
	c.Checked = now.UTC().Truncate(time.Millisecond)
	tag, notes, lerr := s.Latest(ctx)
	if lerr != nil {
		c.Problem = lerr.Error()
	} else {
		if tag != c.Latest || len(c.Manifest) == 0 {
			c.Manifest, c.ManifestProblem = nil, ""
			if b, _, err := s.Manifest(ctx, tag); err != nil {
				c.ManifestProblem = err.Error()
			} else {
				c.Manifest = b
			}
		}
		c.Latest, c.Notes, c.Problem = tag, notes, ""
	}
	_, err = p.Storage().Set(ctx, checkKey, rk.Values{"latest": c.Latest, "notes": c.Notes, "problem": c.Problem, "checkedAt": c.Checked.UnixMilli(),
		"manifest": string(c.Manifest), "manifestProblem": c.ManifestProblem}, nil)
	return c, err
}

// The upgrade switch, kept in Rookery's storage. Off unless an admin
// turns it on.
var autoUpgradeKey = rk.StorageKey{Namespace: rk.RookeryNamespace, Scope: rk.StorageGlobal, Key: "release/autoUpgrade"}

// AutoUpgrade reports whether the server upgrades itself to a newer
// release.
func AutoUpgrade(ctx context.Context, p rk.State) (bool, error) {
	e, err := p.Storage().Get(ctx, autoUpgradeKey)
	if err != nil || e == nil {
		return false, err
	}
	v, _ := e.Value.(rk.Values)
	on, _ := v["on"].(bool)
	return on, nil
}

// SetAutoUpgrade turns upgrading by itself on or off.
func SetAutoUpgrade(ctx context.Context, p rk.State, on bool) error {
	_, err := p.Storage().Set(ctx, autoUpgradeKey, rk.Values{"on": on}, nil)
	return err
}
