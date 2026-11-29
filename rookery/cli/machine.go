package cli

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/seed"
)

// Registered provisioners (rookery.provisioners) and the machines they
// make (rookery.resources).

const (
	provisionersFacet = "rookery.provisioners"
	resourcesFacet    = "rookery.resources"
)

// provConn is a session with both facets' types.
type provConn struct {
	n      *node.Node
	pt, rt *sval.Types
}

func openProvisioning(ctx context.Context, e *Env) (*provConn, error) {
	n, err := connect(ctx, e, false)
	if err != nil {
		return nil, err
	}
	pt, err := facetTypes(n, provisionersFacet, false)
	if err != nil {
		n.Close()
		return nil, err
	}
	rt, err := facetTypes(n, resourcesFacet, false)
	if err != nil {
		n.Close()
		return nil, err
	}
	return &provConn{n: n, pt: pt, rt: rt}, nil
}

func (c *provConn) call(ctx context.Context, what, facetName, method string, in any) (any, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := c.n.Call(cctx, facetName, method, in)
	if err != nil {
		return nil, callError(what, err)
	}
	return res, nil
}

// provisionerJSON is a provisioner in --json output.
type provisionerJSON struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Facet     string          `json:"facet"`
	Node      string          `json:"node,omitempty"`
	Settings  map[string]any  `json:"settings"`
	Secrets   map[string]bool `json:"secrets"`
	Health    string          `json:"health,omitempty"`
	Message   string          `json:"message,omitempty"`
	Resources uint64          `json:"resources"`
	Level     string          `json:"level"`
}

func (c *provConn) provisioners(ctx context.Context) ([]provisionerJSON, error) {
	res, err := c.call(ctx, "list the provisioners", provisionersFacet, "Provisioners.list", nil)
	if err != nil {
		return nil, err
	}
	out := []provisionerJSON{}
	l, _ := res.([]any)
	for _, x := range l {
		f, _ := c.pt.Fields("ProvisionerInfo", x)
		id, _ := f["id"].(value.UUID)
		p := provisionerJSON{ID: hex.EncodeToString(id[:]), Name: sval.String(f, "name"), Type: sval.String(f, "type"), Facet: sval.String(f, "facet"),
			Secrets: map[string]bool{}, Resources: sval.Uint(f, "resources"), Level: c.pt.EnumName(f["level"])}
		if nid, ok := f["node"].(value.UUID); ok {
			p.Node = hex.EncodeToString(nid[:])
		}
		p.Settings, _ = sval.ValuesIn(c.pt, f["settings"])
		for _, s := range sval.List(f, "secrets") {
			sf, _ := c.pt.Fields("SecretSet", s)
			p.Secrets[sval.String(sf, "name")], _ = sf["set"].(bool)
		}
		if hf, err := c.pt.Fields("Health", f["health"]); err == nil {
			p.Health, p.Message = c.pt.EnumName(hf["state"]), sval.String(hf, "message")
		}
		out = append(out, p)
	}
	return out, nil
}

// provisioner finds one by name or id.
func (c *provConn) provisioner(ctx context.Context, name string) (provisionerJSON, value.UUID, error) {
	all, err := c.provisioners(ctx)
	if err != nil {
		return provisionerJSON{}, value.UUID{}, err
	}
	for _, p := range all {
		if p.Name == name || p.ID == strings.ReplaceAll(name, "-", "") {
			b, _ := hex.DecodeString(p.ID)
			var id value.UUID
			copy(id[:], b)
			return p, id, nil
		}
	}
	return provisionerJSON{}, value.UUID{}, fmt.Errorf("there is no provisioner %s; `rookery provisioner list` lists them", name)
}

func runProvisionerList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "provisioner list")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	all, err := c.provisioners(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, all)
	}
	if len(all) == 0 {
		fmt.Fprintln(e.Stdout, "No provisioners: apply a node with incus/server or docker/engine, or add one with `rookery provisioner add`.")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTYPE\tHEALTH\tRESOURCES\tFACET")
	for _, p := range all {
		h := p.Health
		if h == "" {
			h = "unchecked"
		}
		if p.Message != "" {
			h += ": " + p.Message
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", p.Name, p.Type, h, p.Resources, p.Facet)
	}
	return tw.Flush()
}

func runProvisionerShow(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "provisioner show")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := leading(fs, args, 1, "provisioner show NAME [--json]")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	p, _, err := c.provisioner(ctx, pos[0])
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, p)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 1, ' ', 0)
	fmt.Fprintf(tw, "Name\t%s\nType\t%s\nFacet\t%s\nResources\t%d\nYour level\t%s\n", p.Name, p.Type, p.Facet, p.Resources, p.Level)
	if p.Health != "" {
		fmt.Fprintf(tw, "Health\t%s %s\n", p.Health, p.Message)
	}
	keys := make([]string, 0, len(p.Settings))
	for k := range p.Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(tw, "Setting %s\t%v\n", k, p.Settings[k])
	}
	for k, set := range p.Secrets {
		fmt.Fprintf(tw, "Secret %s\t%s\n", k, map[bool]string{true: "set", false: "not set"}[set])
	}
	return tw.Flush()
}

// words parses flags anywhere among the arguments and answers the other
// words, at least min of them.
func words(fs *flag.FlagSet, args []string, min int, usage string) ([]string, error) {
	var pos, rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		rest = append(rest, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		if f := fs.Lookup(name); f != nil {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				i++
				rest = append(rest, args[i])
			}
		}
	}
	if err := parse(fs, rest); err != nil {
		return nil, err
	}
	if len(pos) < min {
		return nil, usagef("usage: rookery %s", usage)
	}
	return pos, nil
}

// settingsArgs reads K=V words, with numbers and booleans as such.
func settingsArgs(words []string) (api.Values, error) {
	out := api.Values{}
	for _, w := range words {
		k, v, ok := strings.Cut(w, "=")
		if !ok || k == "" {
			return nil, usagef("%q is not NAME=VALUE", w)
		}
		out[k] = v
	}
	return out, nil
}

// typed gives values the kinds the arguments declare.
func typed(vs api.Values, decl []machineArg) api.Values {
	kinds := map[string]string{}
	for _, a := range decl {
		kinds[a.Name] = a.Kind
	}
	for k, v := range vs {
		s, ok := v.(string)
		if !ok {
			continue
		}
		switch kinds[k] {
		case "number":
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				vs[k] = n
			} else if f, err := strconv.ParseFloat(s, 64); err == nil {
				vs[k] = f
			}
		case "boolean":
			if b, err := strconv.ParseBool(s); err == nil {
				vs[k] = b
			}
		case "list":
			l := []any{}
			for _, x := range strings.Split(s, ",") {
				l = append(l, strings.TrimSpace(x))
			}
			vs[k] = l
		}
	}
	return vs
}

type machineArg struct{ Name, Kind string }

// describe is what the implementation behind a facet says of itself.
func (c *provConn) describe(ctx context.Context, facetName string) (machine.Description, error) {
	res, err := c.call(ctx, "list the provisioner types", provisionersFacet, "Provisioners.types", nil)
	if err != nil {
		return machine.Description{}, err
	}
	l, _ := res.([]any)
	for _, x := range l {
		f, _ := c.pt.Fields("ProvisionerType", x)
		if sval.String(f, "facet") == facetName {
			return machine.DescriptionIn(c.pt, f["description"])
		}
	}
	return machine.Description{}, fmt.Errorf("the hub has no provisioner at %s; `rookery provisioner types` lists them", facetName)
}

func argsOf(d machine.Description, kind string) []machineArg {
	var out []machineArg
	as := d.Settings
	if kind != "" {
		if k, ok := d.Kind(kind); ok {
			as = k.Arguments
		}
	}
	for _, a := range as {
		out = append(out, machineArg{a.Name, a.Kind})
	}
	return out
}

func runProvisionerAdd(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "provisioner add")
	facetName := fs.String("facet", "", "the implementation's facet, as `rookery provisioner types` lists it")
	var secrets listFlag
	fs.Var(&secrets, "secret", "NAME=FILE: a secret read from a file, such as client_key=key.pem (repeatable)")
	pos, err := words(fs, args, 1, "provisioner add NAME --facet FACET [SETTING=VALUE...] [--secret NAME=FILE]")
	if err != nil {
		return err
	}
	if *facetName == "" {
		return usagef("say which implementation with --facet; `rookery provisioner types` lists them")
	}
	settings, err := settingsArgs(pos[1:])
	if err != nil {
		return err
	}
	sec := map[string]any{}
	for _, s := range secrets {
		k, file, ok := strings.Cut(s, "=")
		if !ok {
			return usagef("a secret is NAME=FILE")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		sec[k] = b
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	d, err := c.describe(ctx, *facetName)
	if err != nil {
		return err
	}
	in, err := c.pt.Struct("Register", map[string]any{"name": pos[0], "facet": *facetName, "settings": sval.ValuesOut(c.pt, typed(settings, argsOf(d, ""))),
		"secrets": sec})
	if err != nil {
		return err
	}
	if _, err := c.call(ctx, "add the provisioner", provisionersFacet, "Provisioners.register", in); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Added the provisioner %s (%s).\n", pos[0], d.Type)
	return nil
}

func runProvisionerSet(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "provisioner set")
	rename := fs.String("name", "", "a new name")
	pos, err := words(fs, args, 1, "provisioner set NAME [SETTING=VALUE...] [SETTING=] [--name NEW]")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	p, id, err := c.provisioner(ctx, pos[0])
	if err != nil {
		return err
	}
	m := map[string]any{"id": id}
	if *rename != "" {
		m["name"] = *rename
	}
	if len(pos) > 1 {
		changes, err := settingsArgs(pos[1:])
		if err != nil {
			return err
		}
		d, err := c.describe(ctx, p.Facet)
		if err != nil {
			return err
		}
		changes = typed(changes, argsOf(d, ""))
		for k, v := range changes {
			if v == "" {
				changes[k] = nil
			}
		}
		m["settings"] = sval.ValuesOut(c.pt, changes)
	}
	in, err := c.pt.Struct("UpdateProvisioner", m)
	if err != nil {
		return err
	}
	if _, err := c.call(ctx, "change the provisioner", provisionersFacet, "Provisioners.update", in); err != nil {
		return err
	}
	name := p.Name
	if *rename != "" {
		name = *rename
		fmt.Fprintf(e.Stdout, "%s is called %s now.\n", p.Name, name)
	} else {
		fmt.Fprintf(e.Stdout, "Changed %s.\n", name)
	}
	return nil
}

func runProvisionerRemove(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "provisioner remove")
	pos, err := leading(fs, args, 1, "provisioner remove NAME")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	p, id, err := c.provisioner(ctx, pos[0])
	if err != nil {
		return err
	}
	if _, err := c.call(ctx, "remove the provisioner", provisionersFacet, "Provisioners.remove", id); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Removed the provisioner %s.\n", p.Name)
	return nil
}

func runProvisionerCheck(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "provisioner check")
	pos, err := leading(fs, args, 1, "provisioner check NAME")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	p, id, err := c.provisioner(ctx, pos[0])
	if err != nil {
		return err
	}
	in := c.pt.MustStruct("CheckRequest", map[string]any{"id": id, "settings": map[string]any{}})
	cctx, cancel := context.WithTimeout(ctx, machine.CallTimeout+5*time.Second)
	defer cancel()
	res, err := c.n.Call(cctx, provisionersFacet, "Provisioners.check", in)
	if err != nil {
		return callError("check the provisioner", err)
	}
	h, err := machine.HealthIn(c.pt, res)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "%s: %s", p.Name, h.State)
	if h.Message != "" {
		fmt.Fprintf(e.Stdout, ": %s", h.Message)
	}
	fmt.Fprintln(e.Stdout)
	for _, d := range h.Details {
		fmt.Fprintf(e.Stdout, "  %s: %s\n", d.Label, d.Value)
	}
	if h.State != machine.Ready {
		return fmt.Errorf("%s is %s", p.Name, h.State)
	}
	return nil
}

// resourceJSON is a resource in --json output.
type resourceJSON struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Kind        string             `json:"kind"`
	Provisioner string             `json:"provisioner"`
	Host        string             `json:"host,omitempty"`
	ExternalID  string             `json:"externalId,omitempty"`
	State       string             `json:"state"`
	Address     string             `json:"address,omitempty"`
	Endpoints   []machine.Endpoint `json:"endpoints"`
	Arguments   map[string]any     `json:"arguments"`
	Problem     string             `json:"problem,omitempty"`
}

func (c *provConn) resources(ctx context.Context) ([]resourceJSON, map[string]string, error) {
	provs, err := c.provisioners(ctx)
	if err != nil {
		return nil, nil, err
	}
	names := map[string]string{}
	for _, p := range provs {
		names[p.ID] = p.Name
	}
	out := []resourceJSON{}
	var after []byte
	for {
		q := map[string]any{"limit": uint64(500)}
		if after != nil {
			q["after"] = after
		}
		res, err := c.call(ctx, "list the machines", resourcesFacet, "Resources.list", c.rt.MustStruct("ResourceQuery", q))
		if err != nil {
			return nil, nil, err
		}
		page, _ := c.rt.Fields("ResourcePage", res)
		for _, x := range sval.List(page, "resources") {
			f, _ := c.rt.Fields("Resource", x)
			out = append(out, c.resource(f, names))
		}
		next, _ := page["next"].([]byte)
		if len(next) == 0 {
			break
		}
		after = next
	}
	return out, names, nil
}

func (c *provConn) resource(f map[string]any, provNames map[string]string) resourceJSON {
	id, _ := f["id"].(value.UUID)
	pid, _ := f["provisioner"].(value.UUID)
	r := resourceJSON{ID: hex.EncodeToString(id[:]), Name: sval.String(f, "name"), Kind: sval.String(f, "kind"), Provisioner: hex.EncodeToString(pid[:]),
		ExternalID: sval.String(f, "externalId"), State: c.rt.EnumName(f["state"]), Address: sval.String(f, "address"),
		Endpoints: machine.EndpointsIn(c.rt, sval.List(f, "endpoints"))}
	if n := provNames[r.Provisioner]; n != "" {
		r.Provisioner = n
	}
	if r.Endpoints == nil {
		r.Endpoints = []machine.Endpoint{}
	}
	if h, ok := f["host"].(value.UUID); ok {
		r.Host = hex.EncodeToString(h[:])
	}
	r.Arguments, _ = sval.ValuesIn(c.rt, f["arguments"])
	if pf, err := c.rt.Fields("Failure", f["problem"]); err == nil {
		r.Problem = sval.String(pf, "message")
	}
	return r
}

// machineByName finds a machine by its name, or its id.
func (c *provConn) machineByName(ctx context.Context, name string) (resourceJSON, value.UUID, error) {
	all, _, err := c.resources(ctx)
	if err != nil {
		return resourceJSON{}, value.UUID{}, err
	}
	var found []resourceJSON
	for _, r := range all {
		if r.Name == name || r.ID == strings.ReplaceAll(name, "-", "") {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return resourceJSON{}, value.UUID{}, fmt.Errorf("there is no machine %s; `rookery machine list` lists them", name)
	case 1:
	default:
		return resourceJSON{}, value.UUID{}, fmt.Errorf("%d resources are called %s; give its id from `rookery machine list --json`", len(found), name)
	}
	b, _ := hex.DecodeString(found[0].ID)
	var id value.UUID
	copy(id[:], b)
	return found[0], id, nil
}

func runMachineList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine list")
	asJSON := fs.Bool("json", false, "print JSON")
	all := fs.Bool("all", false, "every resource, not only machines")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	rs, _, err := c.resources(ctx)
	if err != nil {
		return err
	}
	out := []resourceJSON{}
	for _, r := range rs {
		if *all || r.Kind == machine.KindMachine {
			out = append(out, r)
		}
	}
	if *asJSON {
		return printJSON(e.Stdout, out)
	}
	if len(out) == 0 {
		fmt.Fprintln(e.Stdout, "No machines: make one with `rookery machine create NAME --provisioner P`.")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATE\tPROVISIONER\tADDRESS\tPROBLEM")
	for _, r := range out {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.State, r.Provisioner, r.Address, r.Problem)
	}
	return tw.Flush()
}

func runMachineCreate(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine create")
	prov := fs.String("provisioner", "", "the provisioner, as `rookery provisioner list` names it")
	typ := fs.String("type", "managed", "the host it becomes: managed, node or workstation")
	noHost := fs.Bool("no-host", false, "make the machine only, without a host that joins")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	var features listFlag
	fs.Var(&features, "feature", "a plugin feature for the host's profile, such as docker/engine (repeatable)")
	var labels labelFlags
	fs.Var(&labels, "label", "a label of the host, key=value (repeatable)")
	pos, err := words(fs, args, 1, "machine create NAME --provisioner P [ARGUMENT=VALUE...] [--type T] [--feature F] [--no-host]")
	if err != nil {
		return err
	}
	if *prov == "" {
		return usagef("say which provisioner makes it with --provisioner; `rookery provisioner list` lists them")
	}
	vals, err := settingsArgs(pos[1:])
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	p, pid, err := c.provisioner(ctx, *prov)
	if err != nil {
		return err
	}
	d, err := c.describe(ctx, p.Facet)
	if err != nil {
		return err
	}
	m := map[string]any{"name": pos[0], "kind": machine.KindMachine, "provisioner": pid,
		"arguments": sval.ValuesOut(c.rt, typed(vals, argsOf(d, machine.KindMachine))), "secrets": []any{}}
	if !*noHost {
		fl := []any{}
		for _, f := range features {
			fl = append(fl, f)
		}
		ls := map[string]any{}
		for k, v := range labels {
			ls[k] = v
		}
		m["host"] = c.rt.MustStruct("NewHost", map[string]any{"name": pos[0], "type": c.rt.Enum("HostType." + *typ), "features": fl, "labels": ls})
	}
	in, err := c.rt.Struct("CreateResource", m)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, machine.CallTimeout+5*time.Second)
	res, err := c.n.Call(cctx, resourcesFacet, "Resources.create", in)
	cancel()
	if err != nil {
		return callError("make the machine", err)
	}
	made, _ := c.rt.Fields("Created", res)
	return c.followRef(ctx, e, made["job"], *noFollow)
}

func (c *provConn) followRef(ctx context.Context, e *Env, ref any, noFollow bool) error {
	r, err := c.rt.Fields("JobRef", ref)
	if err != nil {
		return err
	}
	id, _ := r["id"].(value.UUID)
	if noFollow {
		fmt.Fprintf(e.Stdout, "job %s (%s)\n", hex.EncodeToString(id[:]), sval.String(r, "kind"))
		return nil
	}
	fmt.Fprintf(e.Stderr, "job %s (%s)\n", hex.EncodeToString(id[:]), sval.String(r, "kind"))
	return followJob(ctx, e, c.n, id)
}

func runMachineDelete(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine delete")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 1, "machine delete NAME [--no-follow]")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	_, id, err := c.machineByName(ctx, pos[0])
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "destroy the machine", resourcesFacet, "Resources.destroy", id)
	if err != nil {
		return err
	}
	return c.followRef(ctx, e, res, *noFollow)
}

func machinePower(running bool) func(ctx context.Context, e *Env, args []string) error {
	verb := map[bool]string{true: "start", false: "stop"}[running]
	return func(ctx context.Context, e *Env, args []string) error {
		fs := flags(e, "machine "+verb)
		noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
		pos, err := leading(fs, args, 1, "machine "+verb+" NAME")
		if err != nil {
			return err
		}
		c, err := openProvisioning(ctx, e)
		if err != nil {
			return err
		}
		defer c.n.Close()
		_, id, err := c.machineByName(ctx, pos[0])
		if err != nil {
			return err
		}
		st := map[bool]string{true: "PowerState.running", false: "PowerState.stopped"}[running]
		res, err := c.call(ctx, verb+" the machine", resourcesFacet, "Resources.setPower", c.rt.MustStruct("SetPower", map[string]any{"id": id, "state": c.rt.Enum(st)}))
		if err != nil {
			return err
		}
		return c.followRef(ctx, e, res, *noFollow)
	}
}

func runMachineExec(ctx context.Context, e *Env, args []string) error {
	if len(args) < 2 {
		return usagef("rookery machine exec NAME -- COMMAND...")
	}
	name, rest := args[0], args[1:]
	if rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return usagef("give the command: rookery machine exec NAME -- COMMAND...")
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	_, id, err := c.machineByName(ctx, name)
	if err != nil {
		return err
	}
	in := c.rt.MustStruct("ActRequest", map[string]any{"id": id, "action": "exec", "arguments": sval.ValuesOut(c.rt, api.Values{"command": shellJoin(rest)})})
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute+10*time.Second)
	defer cancel()
	res, err := c.n.Call(cctx, resourcesFacet, "Resources.act", in)
	if err != nil {
		return callError("run the command", err)
	}
	_, x := c.rt.Variant("ActionResult", res)
	v, _ := sval.ValueIn(c.rt, x)
	out, _ := v.(api.Values)
	s, _ := out["stdout"].(string)
	es, _ := out["stderr"].(string)
	_, _ = io.WriteString(e.Stdout, s)
	_, _ = io.WriteString(e.Stderr, es)
	if code, _ := out["exit"].(int64); code != 0 {
		return exitCode(code)
	}
	return nil
}

// shellJoin quotes words for sh -c.
func shellJoin(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		if w != "" && strings.Trim(w, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:,@%+") == "" {
			q[i] = w
		} else {
			q[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		}
	}
	return strings.Join(q, " ")
}

func runMachineLogs(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine logs")
	tail := fs.Int("n", 50, "start with this many of the last lines")
	follow := fs.Bool("follow", false, "go on with what follows")
	pos, err := leading(fs, args, 1, "machine logs NAME [-n N] [--follow]")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	_, id, err := c.machineByName(ctx, pos[0])
	if err != nil {
		return err
	}
	if !*follow {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, machine.CallTimeout)
		defer cancel()
	}
	cc, err := c.n.Open(ctx, resourcesFacet, "Resources.logs", c.rt.MustStruct("LogsRequest", map[string]any{"id": id, "tail": uint64(max(*tail, 0)), "follow": *follow}), nil)
	if err != nil {
		return callError("read the machine's log", err)
	}
	for {
		v, err := cc.Recv(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			return callError("read the machine's log", err)
		}
		li, _ := c.rt.Fields("LogItem", v)
		fmt.Fprintln(e.Stdout, sval.String(li, "text"))
	}
	if err := cc.Wait(ctx); err != nil {
		return callError("read the machine's log", err)
	}
	return nil
}

// SeedLife is how long a seed's invite works.
const SeedLife = 24 * time.Hour

func runMachineSeed(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine seed")
	binURL := fs.String("binary-url", "", "where the machine downloads rookery, such as a release asset (https)")
	sum := fs.String("sha256", "", "the binary's SHA-256, as hex")
	typ := fs.String("type", "managed", "the host it becomes: managed, node or workstation")
	agent := fs.String("agent", "", "the account sessions act as (default agent)")
	out := fs.String("out", "", "write the user-data to this file (mode 0600) instead of standard output")
	var features listFlag
	fs.Var(&features, "feature", "a plugin feature for the host's profile (repeatable)")
	var labels labelFlags
	fs.Var(&labels, "label", "a label of the host, key=value (repeatable)")
	pos, err := words(fs, args, 1, "machine seed NAME --binary-url URL --sha256 HEX [--type T] [--feature F] [--out FILE]")
	if err != nil {
		return err
	}
	if *binURL == "" || *sum == "" {
		return usagef("a seed needs --binary-url and --sha256 of the rookery binary the machine downloads")
	}
	// Check what can be checked before a host is added.
	if _, err := seed.UserData(seed.Options{BinaryURL: *binURL, SHA256: *sum, Invite: "x", Name: pos[0], Agent: *agent}); err != nil {
		return usageError{err}
	}
	inv, err := inviteHost(ctx, e, pos[0], *typ, features, labels, SeedLife)
	if err != nil {
		return err
	}
	ud, err := seed.UserData(seed.Options{BinaryURL: *binURL, SHA256: *sum, Invite: inv.Token, Name: pos[0], Agent: *agent})
	if err != nil {
		return err
	}
	if *out == "" {
		_, err = io.WriteString(e.Stdout, ud)
		return err
	}
	if err := os.WriteFile(*out, []byte(ud), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Wrote the seed of %s to %s. It holds a one-time invite until %s: give it to the machine as its user-data.\n",
		pos[0], *out, inv.ExpiresAt.Local().Format("2006-01-02 15:04"))
	return nil
}
