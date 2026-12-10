//go:build linux

package hostd

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
)

// An apply unpacks the bundle Rookery streams into the state directory,
// writes local.json beside its vars.json with what this host adds (the
// features as the role reads them, from the request's definitions and
// configs, and where things are), and runs ansible-playbook -c local on
// it. Only one runs at a time. rookeryd's record (record.go) keeps the
// last apply, failed or not; an apply that succeeds also sets the host's
// type, features and accounts, and publishes the features' facets and the
// provisioners they offer (features.go).

// applyState is what rookeryd knows of applies.
type applyState struct {
	run       sync.Mutex // held while an apply runs
	mu        sync.Mutex
	rec       Record
	pub       sync.Mutex // held while the facets are published
	published []string   // the feature and provisioner facets published
}

// record is rookeryd's record as it is now.
func (d *Daemon) record() Record {
	d.apl.mu.Lock()
	defer d.apl.mu.Unlock()
	return d.apl.rec
}

// accountVars adds the account the features install for: the folder of a
// single-machine install, or on a host the agent account sessions,
// terminals and feature services run as, so the features install for it
// rather than for root wherever it exists.
func (d *Daemon) accountVars(local map[string]any) {
	if d.layout.Single {
		local["rookery_home"] = d.layout.Home
	} else if a, err := d.resolve("agent"); err == nil {
		local["rookery_host_agent"] = a.Name
	}
}

// hostType is the type and features the host was applied as; managed
// before its first apply.
func (d *Daemon) hostType() (string, []string) {
	r := d.record()
	if r.Type == "" {
		return provision.TypeManaged, []string{}
	}
	ids := []string{}
	for _, a := range d.appliedFeatures() {
		ids = append(ids, a.id())
	}
	return r.Type, ids
}

func (d *Daemon) lastApplied() value.Struct {
	l := d.record().Last
	if l == nil {
		return nil
	}
	sum, _ := hex.DecodeString(l.SHA256)
	return d.t.MustStruct("Applied", map[string]any{"revision": l.Revision, "sha256": sum, "at": l.At, "ok": l.OK})
}

func (d *Daemon) ansible() provision.Ansible {
	if d.o.Ansible != nil {
		return d.o.Ansible
	}
	return provision.Playbook{}
}

func (d *Daemon) apply(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ApplyRequest")
	if err != nil {
		return nil, err
	}
	tok, ok := f["bundle"].(value.Token)
	if !ok {
		return nil, fmt.Errorf("%w: the bundle is a byte stream", errInvalid)
	}
	sum, _ := f["sha256"].([]byte)
	if len(sum) != 32 {
		return nil, fmt.Errorf("%w: sha256 is the bundle's 32-byte SHA-256", errInvalid)
	}
	rev := sval.Uint(f, "revision")
	check, _ := f["check"].(bool)
	var tags []string
	for _, t := range sval.List(f, "tags") {
		if s, ok := t.(string); ok && s != "" {
			tags = append(tags, s)
		}
	}
	features, err := d.requestFeatures(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	if !d.apl.run.TryLock() {
		return nil, fmt.Errorf("%w: an apply is running on this host; wait for it to end", errAborted)
	}
	defer d.apl.run.Unlock()

	ev := &applyEvents{d: d, call: call}
	dir := filepath.Join(d.layout.State, "apply", fmt.Sprintf("run-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	err = provision.Unpack(call.Reader(uint64(tok)), sum, func(name string, mode int64, r io.Reader) error {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		w, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, r); err != nil {
			w.Close()
			return err
		}
		// The mode of the file in the bundle, not the umask's.
		if err := w.Chmod(os.FileMode(mode & 0o777)); err != nil {
			w.Close()
			return err
		}
		return w.Close()
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &session.Error{Code: status.DataLoss, Message: err.Error()}
	}
	vars, err := bundleVars(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	roleFeatures, err := provision.RoleFeatures(features)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	local := map[string]any{"rookery_etc": filepath.Dir(d.layout.Identity), "rookery_applied_type": d.record().Type,
		"rookery_start_services": d.systemd(), "rookery_single": d.layout.Single, provision.FeaturesVar: roleFeatures}
	d.accountVars(local)
	lb, _ := json.MarshalIndent(local, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, provision.LocalVarsFile), lb, 0o600); err != nil {
		return nil, err
	}
	a := d.ansible()
	if err := d.ensureAnsible(ctx, a, ev); err != nil {
		return nil, err
	}
	what := "applying"
	if check {
		what = "checking"
	}
	d.log.Info("an apply starts", "revision", rev, "check", check, "by", c.Principal)
	ev.log("info", fmt.Sprintf("rookeryd on %s is %s revision %d", hostname(), what, rev), nil)
	out := &lineWriter{line: func(s string) { ev.log("info", s, nil) }}
	var end provision.Event
	exit, runErr := a.Run(ctx, provision.Invocation{Dir: dir, Check: check, Tags: tags}, out, func(e provision.Event) {
		if e.End {
			end = e
			return
		}
		ev.task(e)
	})
	out.Flush()
	if runErr != nil && ctx.Err() != nil {
		d.recordApply(rev, sum, false, check, vars, nil)
		return nil, ctx.Err()
	}
	res := map[string]any{"ok": runErr == nil && exit == 0 && (end.OK || !end.End), "revision": rev,
		"changed": end.Changed, "failed": end.Failed, "skipped": end.Skipped}
	if !end.End {
		res["changed"], res["failed"], res["skipped"] = ev.changed, ev.failed, ev.skipped
	}
	if msg := applyFailure(exit, runErr, ev.lastFailed); msg != "" {
		res["ok"] = false
		res["failure"] = d.t.MustStruct("Failure", map[string]any{"status": uint64(2), "message": msg})
	}
	ok = res["ok"].(bool)
	d.recordApply(rev, sum, ok, check, vars, features)
	if ok && !check {
		d.publishFeatures(context.WithoutCancel(ctx))
	}
	d.log.Info("an apply ended", "revision", rev, "ok", ok, "exit", exit)
	return nil, ev.send(ctx, "result", d.t.MustStruct("ApplyResult", res))
}

func applyFailure(exit int, err error, task string) string {
	switch {
	case err != nil:
		return "ansible-playbook did not run: " + err.Error()
	case exit == 0:
		return ""
	case exit == 2 && task != "":
		return "the task " + task + " failed"
	case exit == 2:
		return "a task failed"
	case exit == 4:
		return "ansible-playbook could not reach localhost"
	}
	return fmt.Sprintf("ansible-playbook exited with %d before the play ran; its log says why", exit)
}

// ensureAnsible installs ansible-core when the host has none, which only
// a host's own rookeryd (running as root) can.
func (d *Daemon) ensureAnsible(ctx context.Context, a provision.Ansible, ev *applyEvents) error {
	p, ok := a.(provision.Playbook)
	if !ok {
		return nil
	}
	if _, err := p.Find(); err == nil {
		return nil
	}
	if d.layout.Single || os.Geteuid() != 0 {
		return d.precondition("host.no_ansible", "ansible-playbook is not installed on this host", "install ansible-core (apt install ansible-core) and apply again")
	}
	ev.log("info", "installing ansible-core, which applies run with", nil)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out := &lineWriter{line: func(s string) { ev.log("debug", s, nil) }}
	for _, args := range [][]string{{"update", "-q"}, {"install", "-y", "-q", "--no-install-recommends", "ansible-core"}} {
		cmd := exec.CommandContext(ctx, "apt-get", args...)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			out.Flush()
			return d.precondition("host.no_ansible", "apt-get "+strings.Join(args, " ")+": "+err.Error(), "install ansible-core by hand and apply again")
		}
	}
	out.Flush()
	if _, err := p.Find(); err != nil {
		return d.precondition("host.no_ansible", err.Error(), "install ansible-core by hand and apply again")
	}
	return nil
}

// bundleVars reads the variables of an unpacked bundle.
func bundleVars(dir string) (map[string]any, error) {
	b, err := os.ReadFile(filepath.Join(dir, provision.VarsFile))
	if err != nil {
		return nil, fmt.Errorf("the bundle has no %s", provision.VarsFile)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("the bundle's %s: %v", provision.VarsFile, err)
	}
	return v, nil
}

// requestFeatures reads the features of an ApplyRequest.
func (d *Daemon) requestFeatures(f map[string]any) ([]provision.AppliedFeature, error) {
	var out []provision.AppliedFeature
	for _, x := range sval.List(f, "features") {
		m, err := d.t.Fields("AppliedFeature", x)
		if err != nil {
			return nil, err
		}
		feat, err := plugindef.FeatureIn(d.t, m["definition"])
		if err != nil {
			return nil, err
		}
		cfg, _ := m["config"].([]byte)
		a := provision.AppliedFeature{Plugin: sval.String(m, "plugin"), Version: sval.String(m, "version"), Feature: feat, Config: cfg,
			CatalogueFile: sval.String(m, "catalogue")}
		for _, x := range sval.List(m, "interfaces") {
			if b, ok := x.([]byte); ok {
				a.Interfaces = append(a.Interfaces, b)
			}
		}
		// The packages its selections resolve to, which the role installs
		// and removes, and each selection's list for its tasks.
		if a.Packages, err = provision.PackagesIn(d.t, sval.List(m, "packages")); err != nil {
			return nil, err
		}
		if fields, ok := m["packageFields"].(map[string]any); ok {
			a.PackageFields = make(map[string][]provision.Package, len(fields))
			for name, v := range fields {
				list, _ := v.([]any)
				ps, err := provision.PackagesIn(d.t, list)
				if err != nil {
					return nil, err
				}
				a.PackageFields[name] = ps
			}
		}
		if err := plugindef.ValidID(a.Plugin); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// recordApply keeps an apply in the record. One that succeeded also sets
// what the host is now: its type and features, and on a workstation the
// agent's and the operator's accounts the role made.
func (d *Daemon) recordApply(rev uint64, sum []byte, ok, check bool, vars map[string]any, features []provision.AppliedFeature) {
	if check {
		return
	}
	d.apl.mu.Lock()
	r := d.apl.rec
	r.Last = &LastApply{Revision: rev, SHA256: hex.EncodeToString(sum), At: time.Now().UTC().Truncate(time.Millisecond), OK: ok}
	if ok {
		r.Good = r.Last
		r.Type, _ = vars["rookery_type"].(string)
		r.Applied = append(d.featureRecords(features), d.o.ExtraApplied...)
		if r.Type == provision.TypeWorkstation {
			if a, _ := vars["rookery_agent"].(string); a != "" {
				r.Agent = a
			}
			r.Operator, _ = vars["rookery_operator"].(string)
		}
	}
	d.apl.rec = r
	d.apl.mu.Unlock()
	if err := WriteRecord(d.layout, r); err != nil {
		d.log.Warn("the record of the apply cannot be written", "err", err)
	}
}

// FeatureRecords are features as the record keeps them.
func FeatureRecords(features []provision.AppliedFeature) ([]FeatureRecord, error) {
	out := []FeatureRecord{}
	for _, a := range features {
		def, err := plugindef.EncodeFeature(a.Feature)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", a.ID(), err)
		}
		cfg, err := provision.DecodeConfig(a.Feature, a.Config)
		if err != nil {
			return nil, err
		}
		if a.Config, err = provision.EncodeConfig(a.Feature, cfg); err != nil {
			return nil, err
		}
		out = append(out, FeatureRecord{Plugin: a.Plugin, Version: a.Version, Definition: def, Config: a.Config, Interfaces: a.Interfaces})
	}
	return out, nil
}

func (d *Daemon) featureRecords(features []provision.AppliedFeature) []FeatureRecord {
	out := []FeatureRecord{}
	for _, a := range features {
		r, err := FeatureRecords([]provision.AppliedFeature{a})
		if err != nil {
			d.log.Warn("a feature cannot be recorded", "feature", a.ID(), "err", err)
			continue
		}
		out = append(out, r...)
	}
	return out
}

// applyEvents sends an apply's events in order.
type applyEvents struct {
	d    *Daemon
	call *session.ServerCall

	mu                       sync.Mutex
	seq                      uint64
	changed, failed, skipped uint64
	lastFailed               string
	err                      error
}

func (e *applyEvents) send(ctx context.Context, variant string, v any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return e.err
	}
	e.err = e.call.Send(ctx, e.d.t.MustUnion("ApplyEvent", variant, v))
	return e.err
}

func (e *applyEvents) log(level, text string, fields map[string]any) {
	e.mu.Lock()
	e.seq++
	seq := e.seq
	e.mu.Unlock()
	item := map[string]any{"seq": seq, "at": time.Now().UTC(), "level": e.d.t.Enum("LogLevel." + level), "text": text}
	if fields != nil {
		item["fields"] = fields
	}
	_ = e.send(context.Background(), "log", e.d.t.MustStruct("LogItem", item))
}

func (e *applyEvents) task(ev provision.Event) {
	e.mu.Lock()
	switch ev.Status {
	case "changed":
		e.changed++
	case "failed":
		e.failed++
		e.lastFailed = ev.Task
		if ev.Message != "" {
			e.lastFailed += ": " + ev.Message
		}
	case "skipped":
		e.skipped++
	}
	e.mu.Unlock()
	item := map[string]any{"play": ev.Play, "task": ev.Task, "status": e.d.t.Enum("TaskStatus." + ev.Status), "durationMs": ev.Ms}
	if ev.Feature != "" {
		item["feature"] = ev.Feature
	}
	if ev.Message != "" {
		item["message"] = ev.Message
	}
	_ = e.send(context.Background(), "task", e.d.t.MustStruct("TaskEvent", item))
}

// lineWriter turns output into lines.
type lineWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	line func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		i := bytes.IndexByte(w.buf.Bytes(), '\n')
		if i < 0 {
			if w.buf.Len() > 16<<10 {
				w.emit(w.buf.Len())
			}
			return len(p), nil
		}
		w.emit(i + 1)
	}
}

func (w *lineWriter) emit(n int) {
	s := strings.TrimRight(string(w.buf.Next(n)), "\r\n")
	if strings.TrimSpace(s) != "" {
		w.line(s)
	}
}

// Flush sends what is left.
func (w *lineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() > 0 {
		w.emit(w.buf.Len())
	}
}

// ---- Provisioners a nest offers

// ProvisionerFacet is the facet of a provisioner type a nest offers:
// host.<id>.prov.<plugin>.<type>.
func ProvisionerFacet(node, typ string) string {
	return node + ".prov." + strings.Replace(typ, "/", ".", 1)
}

// provisioner is the engine behind a type, or nil. config is the offering
// feature's config on this host, whose values are the arguments' defaults.
func (d *Daemon) provisioner(typ string, config map[string]any) machine.Provisioner {
	if d.o.Provisioners != nil {
		return d.o.Provisioners[typ]
	}
	switch typ {
	case incus.TypeContainer:
		return &incus.Provisioner{Version: d.o.Version, Config: config}
	case incus.TypeVM:
		p := incus.NewVMs()
		p.Version = d.o.Version
		p.Config = config
		return p
	case docker.Type:
		return &docker.Provisioner{Version: d.o.Version, Commit: d.o.Commit, Config: config}
	}
	return nil
}
