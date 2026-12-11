package serverfacet

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// finding is one thing wrong, with what it is about.
type finding struct{ level, subject, message string }

// health answers what is wrong with the installation, errors first
// (rookery.setup.health.server_health): what `rookery health` reads, from
// any client, without a shell on the server.
func (f *serverFacet) health(ctx context.Context, call *session.ServerCall) (any, error) {
	who, err := f.d.Who(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := facet.NeedAdmin(who); err != nil {
		return nil, err
	}
	var found []finding
	add := func(level, subject, format string, args ...any) {
		found = append(found, finding{level, subject, fmt.Sprintf(format, args...)})
	}
	f.serverFindings(ctx, add)
	f.hostFindings(ctx, add)
	f.pluginFindings(ctx, add)
	f.jobFindings(ctx, add)
	if f.d.Problems != nil {
		for _, e := range f.d.Problems.Entries() {
			if e.Level >= slog.LevelError {
				add("error", "server log", "%s", e.Message)
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].level == "error" && found[j].level != "error" })
	out := make([]any, len(found))
	for i, x := range found {
		out[i] = f.t.MustStruct("HealthFinding", map[string]any{"level": f.t.Enum("HealthLevel." + x.level), "subject": x.subject, "message": x.message})
	}
	return f.t.MustStruct("ServerHealth", map[string]any{"at": time.Now().UTC().Truncate(time.Millisecond), "findings": out}), nil
}

type addFinding func(level, subject, format string, args ...any)

// serverFindings are a failed release check or upgrade, and a relay link
// that is down.
func (f *serverFacet) serverFindings(ctx context.Context, add addFinding) {
	if c, err := release.LastCheck(ctx, f.d.State); err == nil && c.Problem != "" {
		add("warning", "server", "the release check failed: %s", c.Problem)
	}
	if f.d.Upgrade != nil {
		if st, err := f.d.Upgrade.State(); err == nil && st != nil && (st.State == upgrade.Failed || st.State == upgrade.RolledBack) {
			add("error", "server", "the upgrade to %s %s: %s", st.To, st.State, st.Message)
		}
	}
	if st := f.relayStatus(); st != nil && !st.Up {
		address := st.Address
		if address == "" {
			address = f.d.EdgeAddress
		}
		msg := "the link to the relay at " + address + " is down, and with it the edge"
		if st.Error != "" {
			msg += ": " + st.Error
		}
		add("error", "server", "%s", msg)
	}
}

// hostFindings are hosts that are not linked and facets the hub
// quarantines.
func (f *serverFacet) hostFindings(ctx context.Context, add addFinding) {
	page, err := f.d.State.Hosts().List(ctx, rk.HostQuery{Limit: 500})
	if err != nil {
		return
	}
	for _, h := range page.Hosts {
		subject := "host " + h.Name
		if f.d.Nodes != nil {
			if st, _, ok := f.d.Nodes.Node(hosts.NodeID(h.ID)); ok && st != "connected" {
				add("error", subject, "its rookeryd is offline")
			} else if !ok && h.LastSeenAt != nil {
				add("error", subject, "its rookeryd is offline")
			}
			for _, q := range f.d.Nodes.Quarantined(hosts.NodeID(h.ID)) {
				add("error", subject, "quarantined facet %s: %s", q.Facet, q.Reason)
			}
		}
	}
}

// pluginFindings are plugins that failed to load.
func (f *serverFacet) pluginFindings(ctx context.Context, add addFinding) {
	if f.d.PluginRecords == nil {
		return
	}
	recs, err := f.d.PluginRecords.List(ctx)
	if err != nil {
		return
	}
	for _, r := range recs {
		if r.Problem != "" {
			add("error", "plugin "+r.ID, "%s", r.Problem)
		}
	}
}

// jobFindings are the last jobs that failed.
func (f *serverFacet) jobFindings(ctx context.Context, add addFinding) {
	page, err := f.d.State.Jobs().List(ctx, rk.JobQuery{States: []rk.JobState{rk.JobFailed}, Limit: 10})
	if err != nil {
		return
	}
	for _, j := range page.Jobs {
		msg := "failed"
		if j.Failure != nil {
			msg = "failed: " + strings.TrimSpace(j.Failure.Message)
		}
		add("warning", "job "+j.Kind, "%s", msg)
	}
}
