package upgrade

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// networkApply changes where the server is reached, as root in the
// upgrade unit, because it installs the server again: ActionEdge sets the
// edge address. It records its state and log where the server follows an
// upgrade, so a client follows it as it follows one.
func networkApply(ctx context.Context, o Options) (State, error) {
	if o.Reinstall == nil {
		o.Reinstall = func(ctx context.Context, a install.Answers, out io.Writer) error {
			return install.Run(ctx, install.Options{Answers: a, Yes: true, Out: out, Version: o.Version, NewSecretKey: o.NewSecretKey, System: o.System})
		}
	}
	to := "the edge at " + o.Request.EdgeAddress
	st := State{ID: o.Request.ID, From: o.Version, To: to, Job: o.Request.Job}
	j, err := sparrowupgrade.OpenJournal(o.Layout, st, o.Log)
	if err != nil {
		return st, err
	}
	defer j.Close()
	j.Set(Running, "")
	before, err := os.ReadFile(o.Layout.ServerFile)
	if err != nil {
		return j.Fail(Failed, "reading server.json: %v", err), nil
	}
	c, err := config.ReadServer(o.Layout.ServerFile)
	if err != nil {
		return j.Fail(Failed, "reading server.json: %v", err), nil
	}
	if c.Install == nil || c.Install.Address == "" {
		return j.Fail(Failed, "server.json keeps no install answers to install again from: run `rookery server install` on the server once"), nil
	}
	c.Install.EdgeAddress = o.Request.EdgeAddress
	if c.Install.Private && install.GloballyRoutable(o.Request.EdgeAddress) {
		// A public edge address makes a private server's edge public.
		c.Install.Private = false
	}
	c.Install.Relay = ""
	j.Logf("info", "setting the edge address to %s", o.Request.EdgeAddress)
	if err := config.Write(o.Layout.ServerFile, c, 0o644); err != nil {
		return j.Fail(Failed, "writing server.json: %v", err), nil
	}
	j.Set(Restarting, "installing the server again")
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			if t := strings.TrimSpace(sc.Text()); t != "" {
				j.Logf("info", "%s", t)
			}
		}
	}()
	err = o.Reinstall(ctx, install.FromSaved(c.Install), pw)
	pw.Close()
	<-done
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return j.State(), err
		}
		if werr := config.WriteFile(o.Layout.ServerFile, before, 0o644); werr != nil {
			j.Logf("error", "cannot put server.json back: %v", werr)
		}
		return j.Fail(Failed, "installing again: %v", err), nil
	}
	hctx, cancel := context.WithTimeout(ctx, o.HealthTimeout)
	defer cancel()
	healthy := o.Healthy
	if healthy == nil {
		healthy = func(ctx context.Context, version string) error { return defaultHealthy(ctx, o, version) }
	}
	for {
		err := healthy(hctx, o.Version)
		if err == nil {
			break
		}
		select {
		case <-hctx.Done():
			return j.Fail(Failed, "the server did not come up healthy: %v", err), nil
		case <-time.After(o.HealthEvery):
		}
	}
	j.Logf("info", "the server runs with %s", to)
	j.Set(Done, "the server runs with "+to)
	return j.State(), nil
}
