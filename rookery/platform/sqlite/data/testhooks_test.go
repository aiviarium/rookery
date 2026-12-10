package data

import (
	"context"
	"time"
)

// SweepForTest runs the feed housekeeping once as if the clock read now
// (storage.collections.feed.feed_kept_a_week). For conformance tests only:
// the conformance suite lives in another test package and cannot reach
// sweep directly.
func (d *Data) SweepForTest(ctx context.Context, now time.Time) error { return d.sweep(ctx, now) }
