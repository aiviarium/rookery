package upgrade

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
)

// networkApply changes where the server is reached, as root in the
// upgrade unit, because it installs the server again: ActionEdge sets the
// edge address, and ActionRemoveMesh takes away the mesh an earlier
// release set up. It records its state and log where the server follows
// an upgrade, so a client follows it as it follows one.
func networkApply(ctx context.Context, o Options) (State, error) {
	if o.OS == "" {
		o.OS = runtime.GOOS
	}
	if o.Arch == "" {
		o.Arch = runtime.GOARCH
	}
	if o.HealthTimeout == 0 {
		o.HealthTimeout = DefaultHealthTimeout
	}
	if o.HealthEvery == 0 {
		o.HealthEvery = 2 * time.Second
	}
	if o.System == nil {
		o.System = install.Exec{}
	}
	if o.Units == nil {
		o.Units = []string{install.HubUnit, install.ServeUnit}
	}
	if o.Request.ID == "" {
		o.Request.ID = NewID()
	}
	if o.Reinstall == nil {
		o.Reinstall = func(ctx context.Context, a install.Answers, out io.Writer) error {
			return install.Run(ctx, install.Options{Answers: a, Yes: true, Out: out, Version: o.Version, NewSecretKey: o.NewSecretKey, System: o.System})
		}
	}
	if o.RemoveMesh == nil {
		o.RemoveMesh = func(ctx context.Context) error { return install.RemoveMesh(ctx, o.System) }
	}
	to := "the edge at " + o.Request.EdgeAddress
	if o.Request.Action == ActionRemoveMesh {
		to = "no mesh"
	}
	r := &run{o: o, st: State{ID: o.Request.ID, From: o.Version, To: to, Job: o.Request.Job}}
	if l := o.Layout; l.Dir != "" {
		if err := os.MkdirAll(l.Dir, 0o755); err != nil {
			return r.st, err
		}
		f, err := os.OpenFile(l.logFile(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return r.st, err
		}
		defer f.Close()
		r.logf = f
	}
	r.set(Running, "")
	before, err := os.ReadFile(o.Layout.ServerFile)
	if err != nil {
		return r.fail(Failed, "reading server.json: %v", err), nil
	}
	c, err := config.ReadServer(o.Layout.ServerFile)
	if err != nil {
		return r.fail(Failed, "reading server.json: %v", err), nil
	}
	if c.Install == nil || c.Install.Address == "" {
		return r.fail(Failed, "server.json keeps no install answers to install again from: run `rookery server install` on the server once"), nil
	}
	switch o.Request.Action {
	case ActionEdge:
		c.Install.EdgeAddress = o.Request.EdgeAddress
		if c.Install.Private && install.GloballyRoutable(o.Request.EdgeAddress) {
			// An earlier release's private server kept its hub on the
			// mesh; a public edge address makes its edge public.
			c.Install.Private = false
		}
		c.Install.Relay = ""
		r.log("info", "setting the edge address to %s", o.Request.EdgeAddress)
	case ActionRemoveMesh:
		if c.Mesh == nil {
			r.log("info", "there is no mesh to remove")
			r.set(Done, "there is no mesh")
			return r.st, nil
		}
		r.log("info", "removing the mesh")
		if err := o.RemoveMesh(ctx); err != nil {
			return r.fail(Failed, "removing the mesh: %v", err), nil
		}
		c.Mesh = nil
		c.Install.Relay = ""
	}
	if err := config.Write(o.Layout.ServerFile, c, 0o644); err != nil {
		return r.fail(Failed, "writing server.json: %v", err), nil
	}
	r.set(Restarting, "installing the server again")
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			if t := strings.TrimSpace(sc.Text()); t != "" {
				r.log("info", "%s", t)
			}
		}
	}()
	err = o.Reinstall(ctx, install.FromSaved(c.Install), pw)
	pw.Close()
	<-done
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return r.st, err
		}
		if o.Request.Action == ActionEdge {
			if werr := config.WriteFile(o.Layout.ServerFile, before, 0o644); werr != nil {
				r.log("error", "cannot put server.json back: %v", werr)
			}
		}
		return r.fail(Failed, "installing again: %v", err), nil
	}
	hctx, cancel := context.WithTimeout(ctx, o.HealthTimeout)
	defer cancel()
	healthy := o.Healthy
	if healthy == nil {
		healthy = r.defaultHealthy
	}
	for {
		err := healthy(hctx, o.Version)
		if err == nil {
			break
		}
		select {
		case <-hctx.Done():
			return r.fail(Failed, "the server did not come up healthy: %v", err), nil
		case <-time.After(o.HealthEvery):
		}
	}
	r.log("info", "the server runs with %s", to)
	r.set(Done, "the server runs with "+to)
	return r.st, nil
}
