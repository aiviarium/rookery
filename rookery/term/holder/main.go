//go:build linux

package holder

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// Run is `rookery terminals-holder`, which rookeryd starts as an account:
// it serves until it is asked to quit or stopped (SIGTERM), and its
// terminals end with it.
func Run(ctx context.Context, o Options) error {
	// The holder has no terminal of its own, and a viewer that leaves
	// mid-write is no reason to stop.
	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	s, err := Listen(o)
	if err != nil {
		return err
	}
	s.o.Log.Info("the terminal holder serves", "dir", o.Dir, "version", o.Version, "pid", os.Getpid())
	return s.Serve(ctx)
}
