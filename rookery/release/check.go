package release

import (
	"context"
	"time"

	"github.com/aiviarium/rookery/platform/api"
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
}

// Newer reports whether the newest release is newer than the version that
// runs.
func (c Check) Newer(running string) bool { return c.Latest != "" && Newer(c.Latest, running) }

var checkKey = api.StorageKey{Namespace: api.RookeryNamespace, Scope: api.StorageGlobal, Key: "release/check"}

// LastCheck reads the last check; the zero Check when there was none.
func LastCheck(ctx context.Context, p api.Platform) (Check, error) {
	e, err := p.Storage().Get(ctx, checkKey)
	if err != nil || e == nil {
		return Check{}, err
	}
	v, _ := e.Value.(api.Values)
	var c Check
	c.Latest, _ = v["latest"].(string)
	c.Notes, _ = v["notes"].(string)
	c.Problem, _ = v["problem"].(string)
	if ms, ok := v["checkedAt"].(int64); ok {
		c.Checked = time.UnixMilli(ms).UTC()
	}
	return c, nil
}

// Look reads the source now and stores what it finds. A source that does
// not answer is recorded as a problem, with the version found before.
func Look(ctx context.Context, p api.Platform, s Source, now time.Time) (Check, error) {
	c, err := LastCheck(ctx, p)
	if err != nil {
		return c, err
	}
	c.Checked = now.UTC().Truncate(time.Millisecond)
	tag, notes, lerr := s.Latest(ctx)
	if lerr != nil {
		c.Problem = lerr.Error()
	} else {
		c.Latest, c.Notes, c.Problem = tag, notes, ""
	}
	_, err = p.Storage().Set(ctx, checkKey, api.Values{"latest": c.Latest, "notes": c.Notes, "problem": c.Problem, "checkedAt": c.Checked.UnixMilli()}, nil)
	return c, err
}

// The upgrade switch, kept in Rookery's storage. Off unless an admin
// turns it on.
var autoUpgradeKey = api.StorageKey{Namespace: api.RookeryNamespace, Scope: api.StorageGlobal, Key: "release/autoUpgrade"}

// AutoUpgrade reports whether the server upgrades itself to a newer
// release.
func AutoUpgrade(ctx context.Context, p api.Platform) (bool, error) {
	e, err := p.Storage().Get(ctx, autoUpgradeKey)
	if err != nil || e == nil {
		return false, err
	}
	v, _ := e.Value.(api.Values)
	on, _ := v["on"].(bool)
	return on, nil
}

// SetAutoUpgrade turns upgrading by itself on or off.
func SetAutoUpgrade(ctx context.Context, p api.Platform, on bool) error {
	_, err := p.Storage().Set(ctx, autoUpgradeKey, api.Values{"on": on}, nil)
	return err
}
