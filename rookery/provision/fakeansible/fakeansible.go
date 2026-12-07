// Package fakeansible is an Ansible for tests: it runs a bundle the way
// provision.Playbook does, in process and in milliseconds, without
// changing the machine. It keeps the contract rookeryd relies on, which
// contract_test.go checks against real Ansible: the same events for the
// role's start and end, a task per feature, the same totals and exit
// codes.
//
// It reads the features from rookery_features, as rookeryd writes them
// in local.json. A feature whose config holds fail: true fails its task,
// as a feature whose tasks fail does.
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

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
)

// Play is the play's name, as apply.yml names it.
const Play = "Apply the profile"

// Ansible is the fake. Runs records each invocation.
type Ansible struct {
	// Delay is how long each task takes.
	Delay time.Duration
	// PlayName, if set, names the play a task belongs to; by default
	// every task is in the one play, Play.
	PlayName func(task string) string
	// BeforeRun, if set, runs once at the start of Run after recording
	// the invocation.
	BeforeRun func(ctx context.Context)

	mu    sync.Mutex
	runs  []provision.Invocation
	varss []map[string]any
}

// Vars are the variables each run was given, vars.json and local.json
// together, in the order of the runs, as the tasks would read them.
func (a *Ansible) Vars() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]map[string]any(nil), a.varss...)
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
	if a.BeforeRun != nil {
		a.BeforeRun(ctx)
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
	}
	vars := map[string]any{}
	for _, f := range []string{provision.VarsFile, provision.LocalVarsFile} {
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
	a.mu.Lock()
	a.varss = append(a.varss, vars)
	a.mu.Unlock()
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
		play := Play
		if a.PlayName != nil {
			play = a.PlayName(name)
		}
		e := provision.Event{Play: play, Task: name, Status: status, Ms: uint64(a.Delay.Milliseconds())}
		if status == "failed" {
			e.Message = "the profile asked for a failure"
		}
		events(e)
		return true
	}
	typ, _ := vars["rookery_type"].(string)
	was, _ := vars["rookery_applied_type"].(string)
	ok := (typ == "nest" || typ == "workstation") && (typ != "nest" || was != "workstation")
	if !task("Check the host before any changes", okUnless(!ok)) {
		return -1, ctx.Err()
	}
	write := "changed"
	if inv.Check {
		write = "ok"
	}
	if ok {
		task("Install the base packages", "ok")
		if typ == "workstation" {
			task("Create the agent's account", write)
		}
		features, _ := vars[provision.FeaturesVar].([]any)
		for _, x := range features {
			fm, _ := x.(map[string]any)
			id, _ := fm["id"].(string)
			plugin, _ := fm["plugin"].(string)
			fv, _ := fm["vars"].(map[string]any)
			status := write
			if fail, _ := fv["rookery_"+strings.ReplaceAll(plugin, "-", "_")+"_fail"].(bool); fail {
				status = "failed"
			}
			if !task("Run the feature's tasks "+id, status) {
				return -1, ctx.Err()
			}
			if status == "failed" {
				ok = false
				break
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

// Demo is a plugin for tests with two features for nests and
// workstations. demo/thing declares the provisioner type demo/thing and
// has the actions hello (input who) and boom, which exits with 3; with
// the argument fail it fails, in real Ansible as here. demo/other only
// says so.
func Demo() (*provision.Plugin, error) {
	m, err := plugindef.ParseManifest([]byte(`{"id":"demo","version":"1.0.0","name":"Demo","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`))
	if err != nil {
		return nil, err
	}
	both := []string{"nest", "workstation"}
	d := &plugindef.Definition{Features: []plugindef.Feature{
		{ID: "thing", Label: "A thing", HostTypes: both, Tasks: "tasks/thing.yml", Script: "scripts/thing.sh", Units: []string{"thing.service"},
			Offers: []plugindef.Offer{{Type: "thing", Label: "Demo thing"}}, Facet: thingFacet()},
		{ID: "other", Label: "Another thing", HostTypes: both, Tasks: "tasks/other.yml", Facet: plugindef.FeatureFacet("demo.other", "1.0.0")},
	}}
	if _, err := d.Encode(); err != nil {
		return nil, err
	}
	return provision.NewPlugin(m, d, fstest.MapFS{
		"plugin.json":     {Data: m.Raw},
		"tasks/other.yml": {Data: []byte("---\n- name: Say so\n  ansible.builtin.debug:\n    msg: another thing\n")},
		"tasks/thing.yml": {Data: []byte(`---
- name: Fail when the profile asks
  ansible.builtin.fail:
    msg: the profile asked demo/thing to fail
  when: rookery_demo_fail | bool
`)},
		"scripts/thing.sh": {Data: []byte(DemoScript)},
	})
}

// DemoScript is demo/thing's script.
const DemoScript = `#!/bin/sh
case $1 in
  hello) echo "hello, $2"; echo "from $ROOKERY_FEATURE" ;;
  boom) echo "going"; exit 3 ;;
  state) printf '{"state":"ok","summary":"A thing is well.","details":[{"label":"Thing","value":"ready"}]}' ;;
  account) printf '{"state":"ok","summary":"signed in as ada","details":[]}' ;;
  hidden) echo "hidden" ;;
  bad) printf 'not json' ;;
  big) head -c 1048577 /dev/zero | tr '\0' x ;;
  *) echo "usage: thing.sh hello WHO | boom | state | bad | big" >&2; exit 2 ;;
esac
`

// thingFacet is demo/thing's facet: Config with fail and a secret token,
// and the actions hello and boom.
func thingFacet() *schema.Facet {
	f := plugindef.FeatureFacet("demo.thing", "1.0.0", plugindef.ConfigField("fail", schema.Named(schema.TypeBool), "Fail", false),
		plugindef.ConfigField("token", schema.Named(schema.TypeString), "Token", ""))
	f.Types[0].Fields[1].Annotations["rookery.ui.secret"] = cbor.AppendBool(nil, true)
	str := schema.Named(schema.TypeString)
	f.Types = append(f.Types, schema.TypeDef{ID: 129, Kind: schema.KindStruct, Name: "HelloInput", Annotations: schema.Annotations{},
		Fields: []schema.Field{{Tag: 0, Name: "who", Type: str, Annotations: schema.Annotations{}}}},
		schema.TypeDef{ID: 130, Kind: schema.KindStruct, Name: "BoomInput", Fields: []schema.Field{}, Annotations: schema.Annotations{}})
	ann := func(label, account string) schema.Annotations {
		return schema.Annotations{"rookery.ui.label": cbor.AppendText(nil, label), "rookery.account": cbor.AppendText(nil, account),
			"sparrow.level": cbor.AppendText(nil, map[string]string{"agent": "use", "root": "manage"}[account])}
	}
	f.Types = append(f.Types, schema.TypeDef{ID: 131, Kind: schema.KindEnum, Name: "StatusState", Values: []uint64{131, 132, 133, 134},
		Annotations: schema.Annotations{}}, schema.TypeDef{ID: 132, Kind: schema.KindStruct, Name: "StatusDetail", Annotations: schema.Annotations{},
		Fields: []schema.Field{{Tag: 0, Name: "label", Type: str, Annotations: schema.Annotations{}},
			{Tag: 1, Name: "value", Type: str, Annotations: schema.Annotations{}}}},
		schema.TypeDef{ID: 133, Kind: schema.KindStruct, Name: "StatusResult", Annotations: schema.Annotations{},
			Fields: []schema.Field{{Tag: 0, Name: "state", Type: schema.Named(131), Annotations: schema.Annotations{}},
				{Tag: 1, Name: "summary", Type: str, Annotations: schema.Annotations{}},
				{Tag: 2, Name: "details", Type: schema.List(schema.Named(132)), Annotations: schema.Annotations{}}}})
	f.Sigils = append(f.Sigils, schema.Sigil{ID: 131, Name: "StatusState.ok", Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}},
		schema.Sigil{ID: 132, Name: "StatusState.warning", Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}},
		schema.Sigil{ID: 133, Name: "StatusState.error", Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}},
		schema.Sigil{ID: 134, Name: "StatusState.off", Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}})
	result := func(label string) schema.Method {
		a := ann(label, "agent")
		a["rookery.ui.result"] = cbor.AppendText(nil, "status")
		return schema.Method{Input: schema.Named(schema.TypeUnit), Output: schema.Named(133), Flags: 0, Errors: []uint64{}, Annotations: a}
	}
	state, bad, big := result("A thing's state"), result("A bad result"), result("A big result")
	state.Annotations["rookery.role"] = cbor.AppendText(nil, "status")
	account := result("The signed-in account")
	account.Annotations["rookery.role"] = cbor.AppendText(nil, "account")
	hidden := ann("A hidden helper", "agent")
	hidden["rookery.ui.hidden"] = cbor.AppendBool(nil, true)
	f.Services = []schema.Service{{ID: 0, Name: "Actions", Annotations: schema.Annotations{}, Methods: []schema.Method{
		{ID: 0, Name: "hello", Input: schema.Named(129), Output: schema.Stream(str), Flags: schema.MethodOutputEnd, Errors: []uint64{}, Annotations: ann("Say hello", "agent")},
		{ID: 1, Name: "boom", Input: schema.Named(130), Output: schema.Stream(str), Flags: schema.MethodOutputEnd, Errors: []uint64{}, Annotations: ann("Fail", "root")},
		{ID: 2, Name: "state", Input: state.Input, Output: state.Output, Errors: []uint64{}, Annotations: state.Annotations},
		{ID: 3, Name: "bad", Input: bad.Input, Output: bad.Output, Errors: []uint64{}, Annotations: bad.Annotations},
		{ID: 4, Name: "big", Input: big.Input, Output: big.Output, Errors: []uint64{}, Annotations: big.Annotations},
		{ID: 5, Name: "hidden", Input: schema.Named(schema.TypeUnit), Output: schema.Stream(str), Flags: schema.MethodOutputEnd, Errors: []uint64{}, Annotations: hidden},
		{ID: 6, Name: "account", Input: account.Input, Output: account.Output, Errors: []uint64{}, Annotations: account.Annotations},
	}}}
	return f
}
