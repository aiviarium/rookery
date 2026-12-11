package cli

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/seed"
)

// The provisioners at the hub (rookery.provisioners) and the machines
// they make (rookery.machines).

const (
	provisionersFacet = "rookery.provisioners"
	machinesFacet     = "rookery.machines"
)

// provConn is a session with both facets' types.
type provConn struct {
	n      *node.Node
	pt, mt *sval.Types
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
	mt, err := facetTypes(n, machinesFacet, false)
	if err != nil {
		n.Close()
		return nil, err
	}
	return &provConn{n: n, pt: pt, mt: mt}, nil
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

// provisioners are the provisioners at the hub, by field name.
func (c *provConn) provisioners(ctx context.Context) ([]map[string]any, error) {
	res, err := c.call(ctx, "list the provisioners", provisionersFacet, "Provisioners.list", nil)
	if err != nil {
		return nil, err
	}
	return plainList(c.pt, "ProvisionerInfo", res), nil
}

// provisioner finds one by its facet, or by its type when one nest
// offers it.
func (c *provConn) provisioner(ctx context.Context, name string) (string, error) {
	all, err := c.provisioners(ctx)
	if err != nil {
		return "", err
	}
	var found []string
	for _, p := range all {
		if p["facet"] == name {
			return name, nil
		}
		if p["type"] == name {
			found = append(found, p["facet"].(string))
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("there is no provisioner %s; `rookery provisioner list` lists them", name)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d nodes offer %s; give the facet: %s", len(found), name, strings.Join(found, ", "))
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
	ps, err := c.provisioners(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, ps)
	}
	if len(ps) == 0 {
		fmt.Fprintln(e.Stdout, "No provisioners: apply a nest with a feature that offers one, such as incus/server.")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TYPE\tLABEL\tMACHINES\tFACET")
	for _, p := range ps {
		fmt.Fprintf(tw, "%v\t%v\t%v\t%v\n", p["type"], p["label"], p["machines"], p["facet"])
	}
	return tw.Flush()
}

func runProvisionerCheck(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "provisioner check")
	pos, err := leading(fs, args, 1, "provisioner check PROVISIONER")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	name, err := c.provisioner(ctx, pos[0])
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "check the provisioner", provisionersFacet, "Provisioners.check", name)
	if err != nil {
		return err
	}
	h, err := machine.HealthIn(c.pt, res)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "%s: %s", name, h.State)
	if h.Message != "" {
		fmt.Fprintf(e.Stdout, ": %s", h.Message)
	}
	fmt.Fprintln(e.Stdout)
	for _, d := range h.Details {
		fmt.Fprintf(e.Stdout, "  %s: %s\n", d.Label, d.Value)
	}
	if h.State != machine.Ready {
		return exitCode(1)
	}
	return nil
}

// words parses flags anywhere among the arguments and answers the other
// words, at least min of them.
func words(fs *flag.FlagSet, args []string, min int, usage string) ([]string, error) {
	pos, rest := splitArgs(fs, args)
	if err := parse(fs, rest); err != nil {
		return nil, err
	}
	if len(pos) < min {
		return nil, usagef("usage: rookery %s", usage)
	}
	return pos, nil
}

// splitArgs separates the words from the flags and their values, which
// may stand anywhere among them.
func splitArgs(fs *flag.FlagSet, args []string) (pos, rest []string) {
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
	return pos, rest
}

// machines are the machines the caller may view, by field name.
func (c *provConn) machines(ctx context.Context) ([]map[string]any, error) {
	out := []map[string]any{}
	var after []byte
	for {
		q := map[string]any{"limit": uint64(500)}
		if after != nil {
			q["after"] = after
		}
		res, err := c.call(ctx, "list the machines", machinesFacet, "Machines.list", c.mt.MustStruct("MachineQuery", q))
		if err != nil {
			return nil, err
		}
		page, _ := c.mt.Fields("MachinePage", res)
		out = append(out, plainList(c.mt, "Machine", page["machines"])...)
		next, _ := page["next"].([]byte)
		if len(next) == 0 {
			break
		}
		after = next
	}
	return out, nil
}

// machineByName finds a machine by its name, or its id.
func (c *provConn) machineByName(ctx context.Context, name string) (value.UUID, error) {
	all, err := c.machines(ctx)
	if err != nil {
		return value.UUID{}, err
	}
	var found []map[string]any
	for _, r := range all {
		if r["name"] == name || r["id"] == strings.ReplaceAll(name, "-", "") {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return value.UUID{}, fmt.Errorf("there is no machine %s; `rookery machine list` lists them", name)
	case 1:
	default:
		return value.UUID{}, fmt.Errorf("%d machines are called %s; give its id from `rookery machine list --json`", len(found), name)
	}
	b, _ := hex.DecodeString(found[0]["id"].(string))
	var id value.UUID
	copy(id[:], b)
	return id, nil
}

func runMachineList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine list")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	ms, err := c.machines(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, ms)
	}
	if len(ms) == 0 {
		fmt.Fprintln(e.Stdout, "No machines: make one with `rookery machine create NAME --provisioner P`.")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATE\tPROVISIONER\tADDRESS\tPROBLEM")
	for _, m := range ms {
		problem := ""
		if p, ok := m["problem"].(map[string]any); ok {
			problem, _ = p["message"].(string)
		}
		fmt.Fprintf(tw, "%v\t%v\t%v\t%s\t%s\n", m["name"], m["state"], m["provisioner"], orEmpty(m["address"]), problem)
	}
	return tw.Flush()
}

func orEmpty(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func runMachineCreate(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine create")
	prov := fs.String("provisioner", "", "the provisioner: its facet, or its type when one nest offers it (`rookery provisioner list`)")
	typ := fs.String("type", "managed", "the host it becomes: managed, nest or workstation")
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
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	facetName, err := c.provisioner(ctx, *prov)
	if err != nil {
		return err
	}
	m := map[string]any{"name": pos[0], "provisioner": facetName, "arguments": map[string]any{}}
	// The arguments are typed by the provisioner's facet. Without any, the
	// facet need not be in reach: over the local socket only rookery serve's
	// are, and the machines facet checks the provisioner itself.
	if len(pos) > 1 {
		def := c.n.Session().PeerFacet(facetName)
		if def == nil {
			return fmt.Errorf("the hub does not give you %s", facetName)
		}
		st := machine.ArgumentsOf(def)
		if st == nil {
			return fmt.Errorf("%s makes no machines", facetName)
		}
		vals, err := parseKVPlain(def, st, pos[1:])
		if err != nil {
			return err
		}
		if a := sval.ValuesOut(c.mt, vals); a != nil {
			m["arguments"] = a
		}
	}
	if !*noHost {
		fl := []any{}
		for _, f := range features {
			fl = append(fl, f)
		}
		ls := map[string]any{}
		for k, v := range labels {
			ls[k] = v
		}
		m["host"] = c.mt.MustStruct("NewHost", map[string]any{"name": pos[0], "type": c.mt.Enum("HostType." + *typ), "features": fl, "labels": ls})
	}
	in, err := c.mt.Struct("CreateMachine", m)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, machine.CallTimeout+5*time.Second)
	res, err := c.n.Call(cctx, machinesFacet, "Machines.create", in)
	cancel()
	if err != nil {
		return callError("make the machine", err)
	}
	made, _ := c.mt.Fields("Created", res)
	return c.followRef(ctx, e, made["job"], *noFollow)
}

func (c *provConn) followRef(ctx context.Context, e *Env, ref any, noFollow bool) error {
	r, err := c.mt.Fields("JobRef", ref)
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
	id, err := c.machineByName(ctx, pos[0])
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "destroy the machine", machinesFacet, "Machines.destroy", id)
	if err != nil {
		return err
	}
	return c.followRef(ctx, e, res, *noFollow)
}

func runMachineRetry(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "machine retry")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 1, "machine retry NAME [--no-follow]")
	if err != nil {
		return err
	}
	c, err := openProvisioning(ctx, e)
	if err != nil {
		return err
	}
	defer c.n.Close()
	id, err := c.machineByName(ctx, pos[0])
	if err != nil {
		return err
	}
	res, err := c.call(ctx, "retry the machine", machinesFacet, "Machines.retry", id)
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
		id, err := c.machineByName(ctx, pos[0])
		if err != nil {
			return err
		}
		st := map[bool]string{true: "PowerState.running", false: "PowerState.stopped"}[running]
		res, err := c.call(ctx, verb+" the machine", machinesFacet, "Machines.setPower", c.mt.MustStruct("SetPower", map[string]any{"id": id, "state": c.mt.Enum(st)}))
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
	id, err := c.machineByName(ctx, name)
	if err != nil {
		return err
	}
	cmd := make([]any, len(rest))
	for i, w := range rest {
		cmd[i] = w
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute+10*time.Second)
	defer cancel()
	res, err := c.n.Call(cctx, machinesFacet, "Machines.exec", c.mt.MustStruct("ExecRequest", map[string]any{"id": id, "command": cmd}))
	if err != nil {
		return callError("run the command", err)
	}
	out, _ := c.mt.Fields("ExecResult", res)
	so, _ := out["stdout"].([]byte)
	se, _ := out["stderr"].([]byte)
	_, _ = e.Stdout.Write(so)
	_, _ = e.Stderr.Write(se)
	if code, _ := out["exit"].(int64); code != 0 {
		return exitCode(code)
	}
	return nil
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
	id, err := c.machineByName(ctx, pos[0])
	if err != nil {
		return err
	}
	if !*follow {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, machine.CallTimeout)
		defer cancel()
	}
	cc, err := c.n.Open(ctx, machinesFacet, "Machines.logs", c.mt.MustStruct("LogsRequest", map[string]any{"id": id, "tail": uint64(max(*tail, 0)), "follow": *follow}), nil)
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
		li, _ := c.mt.Fields("LogItem", v)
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
	typ := fs.String("type", "managed", "the host it becomes: managed, nest or workstation")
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
	over := map[string]any{"binaryUrl": *binURL, "sha256": *sum}
	if *agent != "" {
		over["agent"] = *agent
	}
	inv, err := inviteHost(ctx, e, pos[0], *typ, features, labels, SeedLife, false, over)
	if err != nil {
		return err
	}
	ud := str(inv.v["cloudInit"])
	if ud == "" {
		return fmt.Errorf("the server answered no first-boot document for %s", pos[0])
	}
	if *out == "" {
		_, err = io.WriteString(e.Stdout, ud)
		return err
	}
	if err := os.WriteFile(*out, []byte(ud), 0o600); err != nil {
		return err
	}
	at, _ := inv.invite()["expiresAt"].(time.Time)
	fmt.Fprintf(e.Stdout, "Wrote the seed of %s to %s. It holds a one-time invite until %s: give it to the machine as its user-data.\n",
		pos[0], *out, at.Local().Format("2006-01-02 15:04"))
	return nil
}
