// Package serverfacet is the facet rookery.server (interface
// rookery.server@1): the server itself, the version of the rookery
// program it runs and the newest release its release source offers. The
// leader reads the source on a schedule; an admin can ask for it at once.
package serverfacet

import (
	"context"
	"runtime"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/release"
)

// Name is the facet's name.
const Name = "rookery.server"

// Module is rookery.server as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

// CheckEvery is how often the leader reads the release source.
const CheckEvery = 6 * time.Hour

type serverFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes rookery.server.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &serverFacet{d: d, t: sval.New(conform.Facet(interfaces.Server, Name))}
	return conform.Bind(interfaces.Server, Name, map[string]session.Handler{
		"Server.status":         session.HandlerFunc(f.status),
		"Server.checkRelease":   session.HandlerFunc(f.checkRelease),
		"Server.setAutoUpgrade": session.HandlerFunc(f.setAutoUpgrade),
	})
}

func (f *serverFacet) version() string {
	if f.d.Release != nil {
		return f.d.Release.Version()
	}
	return "dev"
}

func (f *serverFacet) value(ctx context.Context) (any, error) {
	c, err := release.LastCheck(ctx, f.d.Platform)
	if err != nil {
		return nil, err
	}
	rel := map[string]any{"source": f.d.ReleaseSource.Name(), "newer": c.Newer(f.version())}
	if c.Latest != "" {
		rel["latest"] = c.Latest
	}
	if c.Notes != "" {
		rel["notes"] = c.Notes
	}
	if !c.Checked.IsZero() {
		rel["checkedAt"] = c.Checked
	}
	if c.Problem != "" {
		rel["problem"] = c.Problem
	}
	auto, err := release.AutoUpgrade(ctx, f.d.Platform)
	if err != nil {
		return nil, err
	}
	return f.t.Struct("ServerInfo", map[string]any{"version": f.version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
		"release": f.t.MustStruct("ReleaseCheck", rel), "autoUpgrade": auto})
}

func (f *serverFacet) status(ctx context.Context, _ *session.ServerCall) (any, error) {
	return f.value(ctx)
}

func (f *serverFacet) checkRelease(ctx context.Context, _ *session.ServerCall) (any, error) {
	c, err := release.Look(ctx, f.d.Platform, f.d.ReleaseSource, time.Now())
	if err != nil {
		return nil, err
	}
	if c.Problem != "" {
		return nil, &session.Error{Code: status.Unavailable, Message: "the release source did not answer: " + c.Problem}
	}
	return f.value(ctx)
}

func (f *serverFacet) setAutoUpgrade(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	on, _ := in.(bool)
	if err := release.SetAutoUpgrade(ctx, f.d.Platform, on); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

// Watch has the leader read the release source now and then, until ctx
// ends. A source that does not answer is recorded and tried again at the
// next time, not louder.
func Watch(ctx context.Context, d facet.Deps, every time.Duration) {
	if every <= 0 {
		every = CheckEvery
	}
	for {
		// Right away unless it was read less than every ago, by this
		// server before it restarted, or by another that led.
		var wait time.Duration
		if c, err := release.LastCheck(ctx, d.Platform); err == nil && !c.Checked.IsZero() {
			wait = max(0, every-time.Since(c.Checked))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		cctx, cancel := context.WithTimeout(ctx, 2*release.RequestTimeout)
		c, err := release.Look(cctx, d.Platform, d.ReleaseSource, time.Now())
		cancel()
		switch {
		case err != nil:
			d.Log.Warn("cannot record the release check", "err", err)
		case c.Problem != "":
			d.Log.Info("the release source did not answer", "source", d.ReleaseSource.Name(), "err", c.Problem)
		default:
			d.Log.Info("checked for a newer release", "latest", c.Latest, "running", d.Release.Version())
		}
	}
}
