package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/services"
)

// Docker services on hosts (rookery.services) and the volumes on them.

const servicesFacet = "rookery.services"

type svcConn struct {
	n     *node.Node
	t, ht *sval.Types
}

func openServices(ctx context.Context, e *Env) (*svcConn, error) {
	n, err := connect(ctx, e, false)
	if err != nil {
		return nil, err
	}
	t, err := facetTypes(n, servicesFacet, false)
	if err != nil {
		n.Close()
		return nil, err
	}
	ht, err := facetTypes(n, "rookery.hosts", false)
	if err != nil {
		n.Close()
		return nil, err
	}
	return &svcConn{n: n, t: t, ht: ht}, nil
}

func (c *svcConn) call(ctx context.Context, what, method string, in any) (any, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := c.n.Call(cctx, servicesFacet, method, in)
	if err != nil {
		return nil, callError(what, err)
	}
	return res, nil
}

// hostID finds a host by name.
func (c *svcConn) hostID(ctx context.Context, name string) (value.UUID, error) {
	if name == "" {
		return value.UUID{}, usagef("say which host with --host")
	}
	id, _, err := hostByName(ctx, c.n, c.ht, name)
	return id, err
}

// list is every service the caller may view, on a host or all.
func (c *svcConn) list(ctx context.Context, host *value.UUID) ([]map[string]any, error) {
	out := []map[string]any{}
	var after []byte
	for {
		q := map[string]any{"limit": uint64(500)}
		if host != nil {
			q["host"] = *host
		}
		if after != nil {
			q["after"] = after
		}
		res, err := c.call(ctx, "list the services", "Services.list", c.t.MustStruct("ServiceQuery", q))
		if err != nil {
			return nil, err
		}
		page, _ := c.t.Fields("ServicePage", res)
		out = append(out, plainList(c.t, "Service", page["services"])...)
		next, _ := page["next"].([]byte)
		if len(next) == 0 {
			return out, nil
		}
		after = next
	}
}

// service finds a service by its name, on --host when given, or its id.
func (c *svcConn) service(ctx context.Context, name, hostName string) (value.UUID, map[string]any, error) {
	var host *value.UUID
	if hostName != "" {
		h, err := c.hostID(ctx, hostName)
		if err != nil {
			return value.UUID{}, nil, err
		}
		host = &h
	}
	all, err := c.list(ctx, host)
	if err != nil {
		return value.UUID{}, nil, err
	}
	var found []map[string]any
	for _, s := range all {
		if s["name"] == name || s["id"] == strings.ReplaceAll(name, "-", "") {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return value.UUID{}, nil, fmt.Errorf("there is no service %s; `rookery service list` lists them", name)
	case 1:
	default:
		return value.UUID{}, nil, fmt.Errorf("%d hosts have a service %s; say which with --host", len(found), name)
	}
	b, _ := hex.DecodeString(found[0]["id"].(string))
	return value.UUID(b), found[0], nil
}

func runServiceList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service list")
	hostName := fs.String("host", "", "only this host's")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	var host *value.UUID
	names := map[string]string{}
	if *hostName != "" {
		h, err := c.hostID(ctx, *hostName)
		if err != nil {
			return err
		}
		host = &h
	}
	all, err := c.list(ctx, host)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, all)
	}
	if len(all) == 0 {
		fmt.Fprintln(e.Stdout, "No services: make one with `rookery service create NAME --host HOST --image IMAGE`.")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tHOST\tSTATE\tREVISION\tDEPLOYED\tIMAGE")
	for _, s := range all {
		hid, _ := s["host"].(string)
		if _, ok := names[hid]; !ok {
			names[hid] = c.hostName(ctx, hid)
		}
		deployed := "-"
		if d, ok := s["deployed"].(map[string]any); ok {
			deployed = fmt.Sprint(d["revision"])
			if d["ok"] != true {
				deployed += " (failed)"
			}
		}
		fmt.Fprintf(tw, "%v\t%s\t%v\t%v\t%s\t%v\n", s["name"], names[hid], s["state"], s["revision"], deployed, s["image"])
	}
	return tw.Flush()
}

// hostName is a host's name by its id in hex, or the id.
func (c *svcConn) hostName(ctx context.Context, hid string) string {
	b, err := hex.DecodeString(hid)
	if err != nil || len(b) != 16 {
		return hid
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := c.n.Call(cctx, "rookery.hosts", "Hosts.get", value.UUID(b))
	if err != nil {
		return hid
	}
	f, _ := c.ht.Fields("HostInfo", res)
	return sval.String(f, "name")
}

// revisionSpec is a revision's spec in its plain form.
func (c *svcConn) revisionSpec(ctx context.Context, id value.UUID, rev uint64) (map[string]any, error) {
	res, err := c.call(ctx, "read the revision", "Services.revision", c.t.MustStruct("RevisionAt", map[string]any{"id": id, "revision": rev}))
	if err != nil {
		return nil, err
	}
	return plainOf(c.t, "Revision", res), nil
}

func runServiceShow(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service show")
	hostName := fs.String("host", "", "the host, when several have a service of that name")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := words(fs, args, 1, "service show SERVICE [--host H] [--json]")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, s, err := c.service(ctx, pos[0], *hostName)
	if err != nil {
		return err
	}
	rev, err := c.revisionSpec(ctx, id, s["revision"].(uint64))
	if err != nil {
		return err
	}
	var st map[string]any
	if res, err := c.call(ctx, "read the service's status", "Deploys.status", id); err == nil {
		st = plainOf(c.t, "ServiceStatus", res)
	}
	if *asJSON {
		return printJSON(e.Stdout, map[string]any{"service": s, "spec": rev["spec"], "status": st})
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "Name\t%v\n", s["name"])
	fmt.Fprintf(tw, "Id\t%v\n", s["id"])
	fmt.Fprintf(tw, "Host\t%s\n", c.hostName(ctx, s["host"].(string)))
	state := s["state"]
	if st != nil && st["state"] != nil {
		state = st["state"]
	}
	fmt.Fprintf(tw, "State\t%v\n", state)
	fmt.Fprintf(tw, "Revision\t%v\n", s["revision"])
	if d, ok := s["deployed"].(map[string]any); ok {
		at := whenOf(d["at"])
		failed := ""
		if ok, _ := d["ok"].(bool); !ok {
			failed = ", failed"
		}
		fmt.Fprintf(tw, "Deployed\trevision %v at %s%s\n", d["revision"], at, failed)
	}
	if p, ok := s["problem"].(map[string]any); ok {
		fmt.Fprintf(tw, "Problem\t%v\n", p["message"])
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if st != nil {
		if cs, _ := st["containers"].([]any); len(cs) > 0 {
			fmt.Fprintln(e.Stdout)
			tw = tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "CONTAINER\tSTATE\tHEALTH\tSTATUS\tPORTS")
			for _, x := range cs {
				m, _ := x.(map[string]any)
				var ports []string
				for _, p := range anyMaps(m["ports"]) {
					ports = append(ports, fmt.Sprintf("%v:%v->%v/%v", orEmpty(p["reach"]), orEmpty(p["host"]), p["container"], p["protocol"]))
				}
				fmt.Fprintf(tw, "%v\t%v\t%v\t%v\t%s\n", m["name"], m["state"], m["health"], m["status"], strings.Join(ports, ", "))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
		}
	}
	fmt.Fprintln(e.Stdout)
	b, err := yaml.Marshal(rev["spec"])
	if err != nil {
		return err
	}
	_, err = e.Stdout.Write(b)
	return err
}

func anyMaps(v any) []map[string]any {
	l, _ := v.([]any)
	var out []map[string]any
	for _, x := range l {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// specFlags are the flags that build a spec on the command line.
type specFlags struct {
	file, image, restart string
	ports, env, secrets  listFlag
	mounts               listFlag
}

func (s *specFlags) add(fs *flag.FlagSet) {
	fs.StringVar(&s.file, "file", "", "read the spec from this file, YAML or JSON, as `rookery service show` prints it (- for standard input)")
	fs.StringVar(&s.image, "image", "", "the image, such as nginx:1.27")
	fs.StringVar(&s.restart, "restart", "", "no, onFailure, unlessStopped (the default) or always")
	fs.Var(&s.ports, "port", "publish a port: [local:|public:]HOST:CONTAINER[/udp], on the mesh address unless local or public (repeatable)")
	fs.Var(&s.env, "env", "a variable, NAME=VALUE (repeatable)")
	fs.Var(&s.secrets, "secret", "a variable from a secret of rookery.services, NAME=SECRET (repeatable)")
	fs.Var(&s.mounts, "mount", "VOLUME:/target, /host/path:/target or tmpfs:/target, with :ro to mount read-only (repeatable)")
}

func (s *specFlags) given() bool {
	return s.image != "" || s.restart != "" || len(s.ports)+len(s.env)+len(s.secrets)+len(s.mounts) > 0
}

// spec builds a spec from the flags, over base.
func (s *specFlags) spec(e *Env, base services.Spec) (services.Spec, error) {
	if s.file != "" {
		if s.given() {
			return base, usagef("give the spec with --file or with flags, not both")
		}
		return readSpecFile(e, s.file)
	}
	if s.image != "" {
		base.Image = s.image
	}
	if s.restart != "" {
		base.Restart = s.restart
	}
	for _, p := range s.ports {
		port, err := parsePort(p)
		if err != nil {
			return base, err
		}
		base.Ports = append(base.Ports, port)
	}
	for _, kv := range s.env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return base, usagef("--env is NAME=VALUE")
		}
		base.Env = setEnv(base.Env, services.EnvVar{Name: k, Value: services.EnvValue{Literal: &v}})
	}
	for _, kv := range s.secrets {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			return base, usagef("--secret is NAME=SECRET")
		}
		base.Env = setEnv(base.Env, services.EnvVar{Name: k, Value: services.EnvValue{Secret: &services.SecretRef{Name: v}}})
	}
	for _, m := range s.mounts {
		mt, err := parseMount(m)
		if err != nil {
			return base, err
		}
		base.Mounts = append(base.Mounts, mt)
	}
	return base.Normalized(), nil
}

func setEnv(l []services.EnvVar, v services.EnvVar) []services.EnvVar {
	for i := range l {
		if l[i].Name == v.Name {
			l[i] = v
			return l
		}
	}
	return append(l, v)
}

func parsePort(s string) (services.Port, error) {
	p := services.Port{}
	bad := usagef("--port is [local:|public:]HOST:CONTAINER[/udp], such as 8080:80")
	rest := s
	if b, r, ok := strings.Cut(s, ":"); ok && (b == services.BindLocal || b == services.BindPublic || b == services.BindMesh) {
		p.Bind, rest = b, r
	}
	if r, proto, ok := strings.Cut(rest, "/"); ok {
		p.Protocol, rest = proto, r
	}
	host, ctr, ok := strings.Cut(rest, ":")
	if !ok {
		ctr, host = rest, ""
	}
	cp, err := strconv.ParseUint(ctr, 10, 16)
	if err != nil {
		return p, bad
	}
	p.Container = cp
	if host != "" {
		if p.Host, err = strconv.ParseUint(host, 10, 16); err != nil {
			return p, bad
		}
	}
	return p, nil
}

func parseMount(s string) (services.Mount, error) {
	m := services.Mount{}
	if r, ok := strings.CutSuffix(s, ":ro"); ok {
		m.ReadOnly, s = true, r
	}
	src, target, ok := strings.Cut(s, ":")
	if !ok {
		return m, usagef("--mount is VOLUME:/target, /host/path:/target or tmpfs:/target")
	}
	m.Target = target
	switch {
	case src == "tmpfs":
		m.Kind = services.MountTmpfs
	case strings.HasPrefix(src, "/"):
		m.Kind, m.Source = services.MountBind, src
	default:
		m.Kind, m.Volume = services.MountNamed, src
	}
	return m, nil
}

func readSpecFile(e *Env, path string) (services.Spec, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(io.LimitReader(e.Stdin, 4<<20))
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return services.Spec{}, err
	}
	var plain any
	if err := yaml.Unmarshal(b, &plain); err != nil {
		return services.Spec{}, fmt.Errorf("%s: %w", path, err)
	}
	s, err := services.SpecFromPlain(plain)
	if err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// checkSpec says what is wrong with a spec before it is sent.
func checkSpec(s services.Spec) error {
	if probs := services.Check(s); len(probs) > 0 {
		return fmt.Errorf("the spec: %s", probs[0].Error())
	}
	return nil
}

func runServiceCreate(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service create")
	hostName := fs.String("host", "", "the host it runs on, which needs docker/engine")
	deploy := fs.Bool("deploy", false, "deploy it at once and follow the job")
	var sf specFlags
	sf.add(fs)
	pos, err := words(fs, args, 1, "service create NAME --host H (--image IMAGE [...] | --file SPEC) [--deploy]")
	if err != nil {
		return err
	}
	spec, err := sf.spec(e, services.Spec{})
	if err != nil {
		return err
	}
	if err := checkSpec(spec); err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	host, err := c.hostID(ctx, *hostName)
	if err != nil {
		return err
	}
	sv, err := spec.Value(c.t)
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "make the service", "Services.create", c.t.MustStruct("CreateService", map[string]any{"name": pos[0], "host": host, "spec": sv}))
	if err != nil {
		return err
	}
	s := plainOf(c.t, "Service", res)
	fmt.Fprintf(e.Stdout, "made %v at revision 1 (id %v)\n", s["name"], s["id"])
	if !*deploy {
		fmt.Fprintf(e.Stdout, "deploy it with `rookery service deploy %v`\n", s["name"])
		return nil
	}
	b, _ := hex.DecodeString(s["id"].(string))
	sid := value.UUID(b)
	return c.startJob(ctx, e, "deploy the service", "Deploys.deploy", c.t.MustStruct("DeployRequest", map[string]any{"id": sid, "pull": false}), false)
}

func (c *svcConn) startJob(ctx context.Context, e *Env, what, method string, in any, noFollow bool) error {
	res, err := c.call(ctx, what, method, in)
	if err != nil {
		return err
	}
	return startedJob(ctx, e, c.n, c.t, res, noFollow)
}

func runServiceEdit(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service edit")
	hostName := fs.String("host", "", "the host, when several have a service of that name")
	note := fs.String("note", "", "what changed, for the revision's history")
	deploy := fs.Bool("deploy", false, "deploy the new revision and follow the job")
	var sf specFlags
	sf.add(fs)
	pos, err := words(fs, args, 1, "service edit SERVICE [--file SPEC | --image IMAGE ...] [--note TEXT] [--deploy]")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, s, err := c.service(ctx, pos[0], *hostName)
	if err != nil {
		return err
	}
	base := s["revision"].(uint64)
	rev, err := c.revisionSpec(ctx, id, base)
	if err != nil {
		return err
	}
	cur, err := services.SpecFromPlain(rev["spec"])
	if err != nil {
		return err
	}
	var spec services.Spec
	if sf.file != "" || sf.given() {
		// Flags add to the current spec; a file replaces it.
		if spec, err = sf.spec(e, cur); err != nil {
			return err
		}
	} else if spec, err = editSpec(e, cur); err != nil {
		return err
	}
	if err := checkSpec(spec); err != nil {
		return err
	}
	sv, err := spec.Value(c.t)
	if err != nil {
		return err
	}
	in := map[string]any{"id": id, "base": base, "spec": sv}
	if *note != "" {
		in["note"] = *note
	}
	res, err := c.call(ctx, "save the revision", "Services.put", c.t.MustStruct("PutSpec", in))
	if err != nil {
		return err
	}
	r := plainOf(c.t, "Revision", res)
	fmt.Fprintf(e.Stdout, "saved %v revision %v\n", s["name"], r["revision"])
	if !*deploy {
		return nil
	}
	return c.startJob(ctx, e, "deploy the service", "Deploys.deploy", c.t.MustStruct("DeployRequest", map[string]any{"id": id, "revision": r["revision"], "pull": false}), false)
}

// editSpec opens a spec in $EDITOR and reads it back.
func editSpec(e *Env, cur services.Spec) (services.Spec, error) {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		return cur, usagef("give the new spec with --file or flags, or set EDITOR to edit it")
	}
	dir, err := os.MkdirTemp("", "rookery-service-")
	if err != nil {
		return cur, err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "spec.yaml")
	b, err := yaml.Marshal(cur.Plain())
	if err != nil {
		return cur, err
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return cur, err
	}
	cmd := exec.Command("sh", "-c", editor+` "$1"`, "sh", p)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return cur, fmt.Errorf("the editor: %w", err)
	}
	return readSpecFile(e, p)
}

func runServiceDeploy(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service deploy")
	hostName := fs.String("host", "", "the host, when several have a service of that name")
	rev := fs.Uint64("revision", 0, "the revision (default the latest)")
	pull := fs.Bool("pull", false, "pull the image even when the host has it")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := words(fs, args, 1, "service deploy SERVICE [--revision N] [--pull] [--no-follow]")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, _, err := c.service(ctx, pos[0], *hostName)
	if err != nil {
		return err
	}
	in := map[string]any{"id": id, "pull": *pull}
	if *rev > 0 {
		in["revision"] = *rev
	}
	return c.startJob(ctx, e, "deploy the service", "Deploys.deploy", c.t.MustStruct("DeployRequest", in), *noFollow)
}

func runServiceRollback(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service rollback")
	hostName := fs.String("host", "", "the host, when several have a service of that name")
	rev := fs.Uint64("revision", 0, "the revision (default the one before the deployed one)")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := words(fs, args, 1, "service rollback SERVICE [--revision N] [--no-follow]")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, _, err := c.service(ctx, pos[0], *hostName)
	if err != nil {
		return err
	}
	in := map[string]any{"id": id}
	if *rev > 0 {
		in["revision"] = *rev
	}
	return c.startJob(ctx, e, "roll the service back", "Deploys.rollback", c.t.MustStruct("RollbackRequest", in), *noFollow)
}

func runServiceRevisions(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service revisions")
	hostName := fs.String("host", "", "the host, when several have a service of that name")
	asJSON := fs.Bool("json", false, "print JSON, with each revision's spec")
	pos, err := words(fs, args, 1, "service revisions SERVICE [--json]")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, s, err := c.service(ctx, pos[0], *hostName)
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "list the revisions", "Services.revisions", c.t.MustStruct("RevisionQuery", map[string]any{"id": id}))
	if err != nil {
		return err
	}
	revs := plainList(c.t, "Revision", res)
	if *asJSON {
		return printJSON(e.Stdout, revs)
	}
	deployed := uint64(0)
	if d, ok := s["deployed"].(map[string]any); ok {
		deployed, _ = d["revision"].(uint64)
	}
	names := c.people(ctx)
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "REVISION\tAT\tBY\tIMAGE\tNOTE")
	for _, r := range revs {
		mark := ""
		if r["revision"] == deployed {
			mark = " (deployed)"
		}
		spec, _ := r["spec"].(map[string]any)
		fmt.Fprintf(tw, "%v%s\t%v\t%v\t%v\t%s\n", r["revision"], mark, whenOf(r["at"]), whoOf(names, r["by"]), spec["image"], orEmpty(r["note"]))
	}
	return tw.Flush()
}

func serviceAct(verb string) func(ctx context.Context, e *Env, args []string) error {
	return func(ctx context.Context, e *Env, args []string) error {
		fs := flags(e, "service "+verb)
		hostName := fs.String("host", "", "the host, when several have a service of that name")
		noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
		pos, err := words(fs, args, 1, "service "+verb+" SERVICE [--no-follow]")
		if err != nil {
			return err
		}
		c, err := openServices(ctx, e)
		if err != nil {
			return err
		}
		defer c.n.Close()
		id, _, err := c.service(ctx, pos[0], *hostName)
		if err != nil {
			return err
		}
		return c.startJob(ctx, e, verb+" the service", "Deploys."+verb, id, *noFollow)
	}
}

func runServiceLogs(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service logs")
	hostName := fs.String("host", "", "the host, when several have a service of that name")
	tail := fs.Int("n", 100, "the last this many lines")
	follow := fs.Bool("follow", false, "then each new line, until interrupted")
	pos, err := words(fs, args, 1, "service logs SERVICE [-n N] [--follow]")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, _, err := c.service(ctx, pos[0], *hostName)
	if err != nil {
		return err
	}
	if !*follow {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, CallTimeout*4)
		defer cancel()
	}
	cc, err := c.n.Open(ctx, servicesFacet, "Deploys.logs", c.t.MustStruct("ServiceLogs", map[string]any{"id": id, "tail": uint64(max(*tail, 0)), "follow": *follow}), nil)
	if err != nil {
		return callError("read the service's logs", err)
	}
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if werr := cc.Wait(ctx); werr != nil {
				return callError("read the service's logs", werr)
			}
			return callError("read the service's logs", err)
		}
		li, _ := c.t.Fields("LogItem", v)
		fmt.Fprintln(e.Stdout, sval.String(li, "text"))
	}
	if err := cc.Wait(ctx); err != nil && session.Code(err) != status.Cancelled {
		return callError("read the service's logs", err)
	}
	return nil
}

func runServiceRemove(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service remove")
	hostName := fs.String("host", "", "the host, when several have a service of that name")
	keep := fs.Bool("keep-volumes", false, "keep every named volume it mounts")
	drop := fs.Bool("delete-volumes", false, "remove the named volumes it mounts that no other service mounts")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := words(fs, args, 1, "service remove SERVICE [--keep-volumes | --delete-volumes] [--no-follow]")
	if err != nil {
		return err
	}
	if *keep && *drop {
		return usagef("give --keep-volumes or --delete-volumes, not both")
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, _, err := c.service(ctx, pos[0], *hostName)
	if err != nil {
		return err
	}
	in := map[string]any{"id": id}
	if *keep || *drop {
		in["keepVolumes"] = *keep
	}
	return c.startJob(ctx, e, "remove the service", "Services.remove", c.t.MustStruct("RemoveService", in), *noFollow)
}

// ---- Volumes

func runVolumeList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "volume list")
	hostName := fs.String("host", "", "the host")
	all := fs.Bool("all", false, "every volume of the engine, not only Rookery's")
	sizes := fs.Bool("sizes", false, "measure how much each holds")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	host, err := c.hostID(ctx, *hostName)
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "list the volumes", "Volumes.list", c.t.MustStruct("VolumeQuery", map[string]any{"host": host, "all": *all, "sizes": *sizes}))
	if err != nil {
		return err
	}
	vs := plainList(c.t, "Volume", res)
	if *asJSON {
		return printJSON(e.Stdout, vs)
	}
	if len(vs) == 0 {
		fmt.Fprintln(e.Stdout, "No volumes.")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tROOKERY\tSIZE\tKEEP\tOWNER\tSERVICES\tCONTAINERS")
	for _, v := range vs {
		size := "-"
		if n, ok := v["sizeBytes"].(uint64); ok {
			size = humanBytes(n)
		}
		svcs, _ := v["services"].([]any)
		ctrs, _ := v["containers"].([]any)
		fmt.Fprintf(tw, "%v\t%v\t%s\t%v\t%s\t%d\t%d\n", v["name"], v["managed"], size, v["keep"], orDash(orEmpty(v["owner"])), len(svcs), len(ctrs))
	}
	return tw.Flush()
}

func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func runVolumeCreate(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "volume create")
	hostName := fs.String("host", "", "the host")
	owner := fs.String("owner", "", "uid:gid to give its root folder, for images that do not run as root")
	noKeep := fs.Bool("no-keep", false, "remove it with the last service that mounts it")
	var labels labelFlags
	fs.Var(&labels, "label", "a label, key=value (repeatable)")
	pos, err := words(fs, args, 1, "volume create NAME --host H [--owner UID:GID] [--no-keep]")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	host, err := c.hostID(ctx, *hostName)
	if err != nil {
		return err
	}
	lm := map[string]any{}
	for k, v := range labels {
		lm[k] = v
	}
	in := map[string]any{"host": host, "name": pos[0], "labels": lm, "keep": !*noKeep}
	if *owner != "" {
		in["owner"] = *owner
	}
	if _, err := c.call(ctx, "make the volume", "Volumes.create", c.t.MustStruct("CreateVolume", in)); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "made the volume %s on %s\n", pos[0], *hostName)
	return nil
}

func runVolumeRemove(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "volume remove")
	hostName := fs.String("host", "", "the host")
	pos, err := words(fs, args, 1, "volume remove NAME --host H")
	if err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	host, err := c.hostID(ctx, *hostName)
	if err != nil {
		return err
	}
	if _, err := c.call(ctx, "remove the volume", "Volumes.remove", c.t.MustStruct("VolumeRef", map[string]any{"host": host, "name": pos[0]})); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "removed the volume %s from %s\n", pos[0], *hostName)
	return nil
}

func runVolumePrune(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "volume prune")
	hostName := fs.String("host", "", "the host")
	dry := fs.Bool("dry-run", false, "only say which would go")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := openServices(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	host, err := c.hostID(ctx, *hostName)
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "prune the volumes", "Volumes.prune", c.t.MustStruct("PruneVolumes", map[string]any{"host": host, "dryRun": *dry}))
	if err != nil {
		return err
	}
	names, _ := res.([]any)
	if *asJSON {
		return printJSON(e.Stdout, names)
	}
	if len(names) == 0 {
		fmt.Fprintln(e.Stdout, "No orphaned volumes.")
		return nil
	}
	what := "removed"
	if *dry {
		what = "would remove"
	}
	for _, n := range names {
		fmt.Fprintf(e.Stdout, "%s %v\n", what, n)
	}
	return nil
}

func runServiceSecret(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "service secret")
	pos, err := words(fs, args, 1, "service secret NAME < VALUE")
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(e.Stdin, 64<<10+1))
	if err != nil {
		return err
	}
	if len(b) > 64<<10 {
		return fmt.Errorf("a secret is at most 64 KiB")
	}
	b = []byte(strings.TrimSuffix(string(b), "\n"))
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	st, err := facetTypes(n, "rookery.secrets", false)
	if err != nil {
		return err
	}
	key := st.MustStruct("SecretKey", map[string]any{"namespace": services.SecretNamespace, "name": pos[0], "scope": st.Enum("SecretScope.global")})
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	if _, err := n.Call(cctx, "rookery.secrets", "Secrets.set", st.MustStruct("SetSecret", map[string]any{"key": key, "value": b})); err != nil {
		return callError("set the secret", err)
	}
	fmt.Fprintf(e.Stdout, "set the secret %s; a service takes it with --secret VAR=%s\n", pos[0], pos[0])
	return nil
}

// whenOf prints a time to the minute, in local time.
func whenOf(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.Local().Format("2006-01-02 15:04")
	}
	return fmt.Sprint(v)
}

// people are the installation's people by principal, or none when the
// caller may not list them.
func (c *svcConn) people(ctx context.Context) map[string]string {
	out := map[string]string{}
	t, err := facetTypes(c.n, usersFacet, false)
	if err != nil {
		return out
	}
	in, err := t.Struct("UserQuery", map[string]any{"includeDisabled": true, "limit": uint64(500)})
	if err != nil {
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := c.n.Call(cctx, usersFacet, "Users.list", in)
	if err != nil {
		return out
	}
	page, err := t.Fields("UserPage", res)
	if err != nil {
		return out
	}
	for _, u := range plainList(t, "User", page["users"]) {
		if p, _ := u["principal"].(string); p != "" {
			if n, _ := u["name"].(string); n != "" {
				out[p] = n
			}
		}
	}
	return out
}

// whoOf names a principal by the person's name when it is known.
func whoOf(names map[string]string, p any) string {
	s := fmt.Sprint(p)
	if n, ok := names[s]; ok {
		return n
	}
	return s
}
