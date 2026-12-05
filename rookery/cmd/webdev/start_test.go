package main

import (
	"context"
	"testing"
	"time"
)

// webdev starts on its SQLite state, serves a console's facets of Rookery's
// own, and none of the platform's.
func TestWebdevStartsWithoutPlatformFacets(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info := startTestWebdev(t, ctx, options{})
	c := connectWebdev(t, ctx, info)
	for _, f := range []string{"rookery.hosts", "rookery.jobs", "rookery.plugins"} {
		c.waitFacet(ctx, f)
	}
	for _, f := range []string{"rookery.spaces", "rookery.documents", "rookery.users"} {
		if c.sess.PeerFacet(f) != nil {
			t.Errorf("webdev serves %s", f)
		}
	}
	cancel()
}
