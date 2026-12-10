package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/logring"
)

// finding is one thing wrong, with what it is about. Errors sort before
// warnings, so the cause of a failure reads first.
type finding struct {
	Level   string `json:"level"`
	Subject string `json:"subject"`
	Message string `json:"message"`
}

// health is what `rookery health` reads from the server.
type health struct {
	At       time.Time        `json:"at"`
	Findings []finding        `json:"findings"`
	Server   map[string]any   `json:"server,omitempty"`
	Hosts    []map[string]any `json:"hosts"`
	Plugins  []map[string]any `json:"plugins"`
	Problems []map[string]any `json:"problems,omitempty"`
	Jobs     []map[string]any `json:"failedJobs,omitempty"`
	// Unread names what could not be read, such as the server's problems
	// for someone who is not an admin.
	Unread []string `json:"unread,omitempty"`
	// Facets and JobLogs are only in a bundle.
	Facets  []map[string]any    `json:"facets,omitempty"`
	JobLogs map[string][]string `json:"jobLogs,omitempty"`
}

func runHealth(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "health")
	asJSON := fs.Bool("json", false, "print JSON")
	bundle := fs.String("bundle", "", "also write a diagnostics bundle to this file, with secrets redacted")
	if err := parse(fs, args); err != nil {
		return err
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	h := readHealth(ctx, n, *bundle != "")
	if *bundle != "" {
		b, err := json.MarshalIndent(redact(h), "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*bundle, append(b, '\n'), 0o600); err != nil {
			return fmt.Errorf("the diagnostics bundle: %w", err)
		}
	}
	if *asJSON {
		return printJSON(e.Stdout, redact(h))
	}
	h.print(e)
	if *bundle != "" {
		fmt.Fprintf(e.Stdout, "\nWrote the diagnostics bundle to %s. Secrets are redacted; read it before you share it.\n", *bundle)
	}
	return nil
}

func readHealth(ctx context.Context, n *node.Node, full bool) *health {
	h := &health{At: time.Now().UTC(), Hosts: []map[string]any{}, Plugins: []map[string]any{}}
	add := func(level, subject, msg string) {
		h.Findings = append(h.Findings, finding{level, subject, msg})
	}
	call := func(facet, method string, in any) (any, error) {
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		defer cancel()
		return n.Call(cctx, facet, method, in)
	}

	if t, err := facetTypes(n, serverFacet, false); err != nil {
		h.Unread = append(h.Unread, "the server: "+err.Error())
	} else {
		if res, err := call(serverFacet, "Server.status", nil); err != nil {
			h.Unread = append(h.Unread, "the server: "+err.Error())
		} else {
			h.Server = plainOf(t, "ServerInfo", res)
			if r, _ := h.Server["release"].(map[string]any); str(r["problem"]) != "" {
				add("warn", "server", "the release check failed: "+str(r["problem"]))
			}
			if b, _ := h.Server["identityStack"].(bool); b {
				add("warn", "server", "the identity stack of an earlier release still signs people in, and is no longer upgraded or backed up: `rookery server migrate-identity` moves its people to the built-in issuer")
			}
			if u, _ := h.Server["upgrade"].(map[string]any); u["state"] == "failed" || u["state"] == "rolledBack" {
				add("error", "server", fmt.Sprintf("the upgrade to %s %s: %s", str(u["to"]), u["state"], str(u["message"])))
			}
			if nw, _ := h.Server["network"].(map[string]any); nw != nil {
				if r, _ := nw["relay"].(map[string]any); r != nil && r["up"] != true {
					msg := "the link to the relay at " + str(r["address"]) + " is down, and with it the edge"
					if e := str(r["error"]); e != "" {
						msg += ": " + e
					}
					add("error", "server", msg)
				}
			}
		}
		if res, err := call(serverFacet, "Server.problems", nil); err != nil {
			h.Unread = append(h.Unread, "the server's problems: "+err.Error())
		} else {
			h.Problems = plainList(t, "ServerProblem", res)
		}
	}

	if hosts, err := listHosts(ctx, n, "", false); err != nil {
		h.Unread = append(h.Unread, "the hosts: "+err.Error())
	} else {
		for _, x := range hosts {
			name := "host " + str(x["name"])
			switch st := str(x["state"]); st {
			case "online":
				if hv, err := holderVersion(ctx, n, str(x["facet"])); err != nil {
					x["holder"] = map[string]any{"problem": err.Error()}
				} else {
					x["holder"] = hv
					if p := str(hv["problem"]); p != "" {
						add("error", name, "the terminal holder: "+p)
					}
				}
			default:
				add("error", name, "its rookeryd is "+st)
			}
			if p := problemOf(x); p != "" {
				add("error", name, p)
			}
			for _, q := range quarantinedSummary(x["quarantined"]) {
				add("error", name, "quarantined "+q)
			}
			if b, _ := x["behind"].(bool); b {
				add("warn", name, "its rookeryd "+str(x["version"])+" is behind the server's; `rookery host update` updates it")
			}
			h.Hosts = append(h.Hosts, x)
		}
	}

	if t, err := facetTypes(n, pluginsFacet, false); err != nil {
		h.Unread = append(h.Unread, "the plugins: "+err.Error())
	} else if res, err := call(pluginsFacet, "Plugins.list", nil); err != nil {
		h.Unread = append(h.Unread, "the plugins: "+err.Error())
	} else {
		for _, p := range plainList(t, "PluginInfo", res) {
			delete(p, "definition")
			name := "plugin " + str(p["id"])
			if st := str(p["state"]); st == "failed" {
				add("error", name, problemOf(p))
			}
			if r, ok := p["restarts"]; ok {
				add("warn", name, fmt.Sprintf("its server half restarted %v times in the last ten minutes", r))
			}
			h.Plugins = append(h.Plugins, p)
		}
	}

	if t, err := facetTypes(n, "rookery.jobs", false); err != nil {
		h.Unread = append(h.Unread, "the jobs: "+err.Error())
	} else if in, err := t.Struct("JobQuery", map[string]any{"kinds": []any{}, "states": []any{t.Enum("JobState.failed")}, "limit": uint64(10)}); err == nil {
		if res, err := call("rookery.jobs", "Jobs.list", in); err != nil {
			h.Unread = append(h.Unread, "the jobs: "+err.Error())
		} else if page, err := t.Fields("JobPage", res); err == nil {
			h.Jobs = plainList(t, "Job", page["jobs"])
			for _, j := range h.Jobs {
				fl, _ := j["failure"].(map[string]any)
				add("warn", "job "+str(j["kind"]), "failed: "+str(fl["message"]))
			}
			if full {
				h.JobLogs = jobLogs(ctx, n, t, page["jobs"])
			}
		}
	}

	for _, p := range h.Problems {
		if p["level"] == "error" {
			add("error", "server log", str(p["message"]))
		}
	}
	if full {
		h.Facets = facetList(n)
	}
	sort.SliceStable(h.Findings, func(i, j int) bool { return h.Findings[i].Level == "error" && h.Findings[j].Level != "error" })
	return h
}

func holderVersion(ctx context.Context, n *node.Node, facet string) (map[string]any, error) {
	t, err := facetTypes(n, facet, false)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, facet, "Terminals.status", nil)
	if err != nil {
		return nil, callError("the terminal holder", err)
	}
	return plainOf(t, "TerminalsStatus", res), nil
}

// jobLogs are the last lines of each failed job's log.
func jobLogs(ctx context.Context, n *node.Node, t *sval.Types, jobs any) map[string][]string {
	out := map[string][]string{}
	for _, j := range anyList(jobs) {
		f, err := t.Fields("Job", j)
		if err != nil {
			continue
		}
		req := map[string]any{"id": f["id"]}
		if size := sval.Uint(f, "logSize"); size > 50 {
			req["after"] = size - 50
		}
		in, err := t.Struct("LogRequest", req)
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		res, err := n.Call(cctx, "rookery.jobs", "Jobs.log", in)
		cancel()
		if err != nil {
			continue
		}
		page, err := t.Fields("LogPage", res)
		if err != nil {
			continue
		}
		lines := []string{}
		for _, it := range anyList(page["items"]) {
			if li, err := t.Fields("LogItem", it); err == nil {
				lines = append(lines, str(li["text"]))
			}
		}
		out[fmt.Sprintf("%x", f["id"])] = lines
	}
	return out
}

// facetList is the facets the hub offers, with their versions.
func facetList(n *node.Node) []map[string]any {
	s := n.Session()
	if s == nil {
		return nil
	}
	out := []map[string]any{}
	for _, f := range s.PeerSchema().Schema().Facets {
		services := []string{}
		for _, sv := range f.Services {
			services = append(services, sv.Name)
		}
		out = append(out, map[string]any{"name": f.Name, "version": f.Version, "services": services})
	}
	return out
}

// redact replaces the values of keys that may hold a secret, everywhere
// in v, by [redacted].
func redact(h *health) any {
	b, err := json.Marshal(h)
	if err != nil {
		return h
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return h
	}
	return redactValue(v)
}

func redactValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if logring.Secret(k) {
				x[k] = "[redacted]"
			} else {
				x[k] = redactValue(val)
			}
		}
	case []any:
		for i := range x {
			x[i] = redactValue(x[i])
		}
	}
	return v
}

func (h *health) print(e *Env) {
	if len(h.Findings) == 0 {
		fmt.Fprintln(e.Stdout, "Nothing is wrong.")
	}
	for _, f := range h.Findings {
		mark := "!!"
		if f.Level != "error" {
			mark = "! "
		}
		fmt.Fprintf(e.Stdout, "%s %s: %s\n", mark, f.Subject, f.Message)
	}
	for _, u := range h.Unread {
		fmt.Fprintf(e.Stdout, "?  could not read %s\n", u)
	}
	if h.Server != nil {
		fmt.Fprintf(e.Stdout, "\nServer  rookery %s (%s/%s)\n", str(h.Server["version"]), str(h.Server["os"]), str(h.Server["arch"]))
	}
	if len(h.Hosts) > 0 {
		fmt.Fprintln(e.Stdout)
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "HOST\tLINK\tROOKERYD\tHOLDER\tQUARANTINED")
		for _, x := range h.Hosts {
			holder := "-"
			if hv, _ := x["holder"].(map[string]any); hv != nil {
				holder = or(str(hv["version"]), "-")
				if p := str(hv["problem"]); p != "" {
					holder = "!! " + p
				}
			}
			q, _ := x["quarantined"].([]any)
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", x["name"], x["state"], or(str(x["version"]), "-"), holder, quarantinedCount(len(q)))
		}
		_ = tw.Flush()
	}
	if len(h.Plugins) > 0 {
		fmt.Fprintln(e.Stdout)
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PLUGIN\tVERSION\tSTATE\tRESTARTS")
		for _, p := range h.Plugins {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p["id"], p["version"], p["state"], or(str(p["restarts"]), "0"))
		}
		_ = tw.Flush()
	}
	if len(h.Problems) > 0 {
		fmt.Fprintln(e.Stdout, "\nRecent problems in the server's log, newest first:")
		for i, p := range h.Problems {
			if i == 10 {
				fmt.Fprintf(e.Stdout, "  … and %d more (--json shows them)\n", len(h.Problems)-10)
				break
			}
			fmt.Fprintf(e.Stdout, "  %s %-5s %s%s\n", timeText(p["at"]), p["level"], p["message"], attrText(p["attrs"]))
		}
	}
}

func or(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func timeText(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.Local().Format("01-02 15:04:05")
	}
	return str(v)
}

func attrText(v any) string {
	m, _ := v.(map[string]any)
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+str(m[k]))
	}
	return " (" + strings.Join(parts, " ") + ")"
}
