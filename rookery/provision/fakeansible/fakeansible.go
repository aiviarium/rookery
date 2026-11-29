// Package fakeansible is an Ansible for tests: it runs a bundle the way
// provision.Playbook does, in process and in milliseconds, without
// changing the machine. It keeps the contract rookeryd relies on, which
// contract_test.go checks against real Ansible: the same events for the
// role's start and end, a task per feature, the same totals and exit
// codes, and the same record of a successful apply (provision.Applied),
// written where host.json says, unless the run only checks.
//
// A feature whose arguments hold fail: true fails its task, as a feature
// whose tasks fail does. The record of the apply holds the units each
// feature's manifest names (units), as the role's tasks report them.
package fakeansible

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing/fstest"
	"time"

	"github.com/aiviarium/rookery/rookery/provision"
)

// Play is the play's name, as apply.yml names it.
const Play = "Apply the profile"

// Ansible is the fake. Runs records each invocation.
type Ansible struct {
	// Delay is how long each task takes.
	Delay time.Duration

	mu   sync.Mutex
	runs []provision.Invocation
}

// Runs are the invocations so far.
func (a *Ansible) Runs() []provision.Invocation {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]provision.Invocation(nil), a.runs...)
}

// Run implements provision.Ansible.
func (a *Ansible) Run(ctx context.Context, inv provision.Invocation, out io.Writer, events func(provision.Event)) (int, error) {
	a.mu.Lock()
	a.runs = append(a.runs, inv)
	a.mu.Unlock()
	vars := map[string]any{}
	for _, f := range []string{provision.VarsFile, provision.HostVarsFile} {
		b, err := os.ReadFile(filepath.Join(inv.Dir, f))
		if err != nil {
			fmt.Fprintf(out, "ERROR! the file %s could not be read: %v\n", f, err)
			return 1, nil
		}
		if err := json.Unmarshal(b, &vars); err != nil {
			fmt.Fprintf(out, "ERROR! %s: %v\n", f, err)
			return 1, nil
		}
	}
	vars["playbook_dir"] = inv.Dir
	if _, err := os.Stat(filepath.Join(inv.Dir, provision.PlaybookFile)); err != nil {
		fmt.Fprintf(out, "ERROR! the playbook: %s could not be found\n", provision.PlaybookFile)
		return 1, nil
	}
	fmt.Fprintf(out, "\nPLAY [%s] ***\n", Play)
	var changed, failed, skipped uint64
	task := func(name, status string) bool {
		if a.Delay > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(a.Delay):
			}
		}
		if ctx.Err() != nil {
			return false
		}
		switch status {
		case "changed":
			changed++
		case "failed":
			failed++
		case "skipped":
			skipped++
		}
		fmt.Fprintf(out, "\nTASK [rookery : %s] ***\n%s: [localhost]\n", name, status)
		e := provision.Event{Play: Play, Task: name, Status: status, Ms: uint64(a.Delay.Milliseconds())}
		if status == "failed" {
			e.Message = "the profile asked for a failure"
		}
		events(e)
		return true
	}
	typ, _ := vars["rookery_type"].(string)
	if !task("Check the host before any changes", okUnless(typ != "node" && typ != "workstation")) {
		return -1, ctx.Err()
	}
	ok := typ == "node" || typ == "workstation"
	write := "changed"
	if inv.Check {
		write = "ok"
	}
	if ok {
		task("Install the base packages", "ok")
		if typ == "workstation" {
			task("Create the agent's account", write)
		}
		args, _ := vars["rookery_feature_args"].(map[string]any)
		for _, f := range list(vars["rookery_features"]) {
			fa, _ := args[f].(map[string]any)
			status := write
			if fail, _ := fa["fail"].(bool); fail {
				status = "failed"
			}
			if !task("Run the feature's tasks "+f, status) {
				return -1, ctx.Err()
			}
			if status == "failed" {
				ok = false
				break
			}
		}
	}
	if ok {
		task("Record what this apply came from", write)
		if !inv.Check {
			if err := record(vars); err != nil {
				fmt.Fprintf(out, "fatal: [localhost]: FAILED! => %v\n", err)
				failed++
				ok = false
			}
		}
	}
	events(provision.Event{End: true, OK: ok, Changed: changed, Failed: failed, Skipped: skipped})
	fmt.Fprintf(out, "\nPLAY RECAP ***\nlocalhost : changed=%d failed=%d skipped=%d\n", changed, failed, skipped)
	if !ok {
		return 2, nil
	}
	return 0, nil
}

func okUnless(fail bool) string {
	if fail {
		return "failed"
	}
	return "ok"
}

func list(v any) []string {
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, e := range l {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// record writes provision.Applied as the role does. A node's features
// offer every provisioner type their manifest declares; every feature
// reports the units its manifest names.
func record(vars map[string]any) error {
	path, _ := vars["rookery_applied_file"].(string)
	if path == "" {
		return fmt.Errorf("host.json names no rookery_applied_file")
	}
	rev, _ := vars["rookery_revision"].(float64)
	typ, _ := vars["rookery_type"].(string)
	sum, _ := vars["rookery_bundle_sha256"].(string)
	a := provision.Applied{Revision: uint64(rev), SHA256: sum, Type: typ, Features: list(vars["rookery_features"]),
		Offers: []provision.Offer{}, Units: []string{}}
	dirs, _ := vars["rookery_plugin_dirs"].(map[string]any)
	seen := map[string]bool{}
	for _, f := range a.Features {
		id, name, _ := strings.Cut(f, "/")
		dir, _ := dirs[id].(string)
		m := readFeature(vars, dir, name)
		if typ == "node" && len(m.Offers) > 0 {
			a.Offers = append(a.Offers, provision.Offer{Feature: f, Provisioners: m.Offers})
		}
		for _, u := range m.Units {
			if !seen[u] {
				seen[u] = true
				a.Units = append(a.Units, u)
			}
		}
	}
	b, err := json.MarshalIndent(a, "", "    ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// featureManifest is what a feature's manifest, the plugin's plugin.json
// in the bundle, says it offers and reports.
type featureManifest struct {
	ID     string
	Offers []string
	Units  []string
}

func readFeature(vars map[string]any, dir, feature string) featureManifest {
	root, _ := vars["playbook_dir"].(string)
	b, err := os.ReadFile(filepath.Join(root, dir, "plugin.json"))
	if err != nil {
		return featureManifest{}
	}
	var m struct {
		Contributes struct {
			HostFeatures []featureManifest `json:"hostFeatures"`
		}
	}
	if json.Unmarshal(b, &m) != nil {
		return featureManifest{}
	}
	for _, f := range m.Contributes.HostFeatures {
		if f.ID == feature {
			return f
		}
	}
	return featureManifest{}
}

// Demo is a plugin for tests with two features for nodes and
// workstations. On a node demo/thing offers the provisioner type
// demo/thing; with the argument fail it fails, in real Ansible as here.
// demo/other only says so.
func Demo() (*provision.Plugin, error) {
	return provision.ReadPlugin(fstest.MapFS{
		"plugin.json": {Data: []byte(`{"id":"demo","version":"1.0.0","name":"Demo",
  "contributes":{
    "hostFeatures":[{"id":"thing","label":"A thing","types":["node","workstation"],"offers":["thing"],"tasks":"tasks/thing.yml",
      "arguments":[{"name":"fail","label":"Fail","kind":"boolean","default":false}]},
      {"id":"other","label":"Another thing","types":["node","workstation"],"tasks":"tasks/other.yml"}],
    "provisioners":[{"id":"thing","label":"Demo thing"}]}}
`)},
		"tasks/other.yml": {Data: []byte("---\n- name: Say so\n  ansible.builtin.debug:\n    msg: another thing\n")},
		"tasks/thing.yml": {Data: []byte(`---
- name: Fail when the profile asks
  ansible.builtin.fail:
    msg: the profile asked demo/thing to fail
  when: rookery_demo_fail | bool
- name: Offer the thing
  ansible.builtin.set_fact:
    rookery_offer:
      provisioners: [thing]
`)},
	})
}
