//go:build linux

package testenv

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/term/holder"
)

// Holders is a hostd.Options.Holder that serves terminal holders in the
// test's process, so terminals outlive a restart of rookeryd but not the
// test, which stops them and their terminals when it ends.
func Holders(t testing.TB) func(role, dir, build string) error {
	var mu sync.Mutex
	var stops []func()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, stop := range stops {
			stop()
		}
	})
	return func(role, dir, build string) error {
		s, err := holder.Listen(holder.Options{Dir: dir, Version: "test", Build: build, Log: Logger(t), KillWait: 20 * time.Millisecond})
		if err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); _ = s.Serve(ctx) }()
		mu.Lock()
		stops = append(stops, func() {
			cancel()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Errorf("the %s terminal holder did not stop within 20 s", role)
			}
		})
		mu.Unlock()
		return nil
	}
}
