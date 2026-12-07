package exthost

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

type stepRun struct{ steps []rk.Step }

func (r *stepRun) Job() rk.Job                                 { return rk.Job{Kind: "echo.build"} }
func (r *stepRun) Log(context.Context, ...rk.LogLine) error    { return nil }
func (r *stepRun) Progress(context.Context, rk.Progress) error { return nil }
func (r *stepRun) Step(_ context.Context, s rk.Step) error     { r.steps = append(r.steps, s); return nil }

func TestOwnKind(t *testing.T) {
	for kind, ok := range map[string]bool{"notes.reindex": true, "notes.a.b": true, "notes.": false, "notes": false,
		"other.reindex": false, "notesx.reindex": false} {
		if err := ownKind("notes", kind); (err == nil) != ok {
			t.Errorf("ownKind(notes, %q): %v", kind, err)
		}
	}
	if ownKind("", ".x") == nil {
		t.Error("a token of no plugin handles a kind")
	}
}

// The extension host's step goes to the job's attempt, by the job's
// token; a token that is no job's is refused.
func TestJobStep(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := New(Options{})
	f, err := h.hostFacet()
	if err != nil {
		t.Fatal(err)
	}
	server := node.New(node.Options{SchemaName: "rookery", Version: "1"})
	if _, err := server.Add(ctx, f); err != nil {
		t.Fatal(err)
	}
	cc, sc := mem.Pipe(mem.Options{})
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(ctx, sc, nil) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the server did not stop")
		}
	})
	client := node.New(node.Options{SchemaName: "host", Version: "1"})
	if err := client.Connect(ctx, cc, true); err != nil {
		t.Fatal(err)
	}
	s := client.Session()

	call := func(tok, state string) error {
		md := wire.Metadata{}
		SetText(md, TokenKey, tok)
		return func() error {
			pf := s.PeerFacet(HostFacet)
			if pf == nil {
				t.Fatal("no rookery.exthost facet")
			}
			ty := sval.New(pf)
			m, err := node.MethodByName(pf, "ExtHost.jobStep")
			if err != nil {
				return err
			}
			in := ty.MustStruct("Step", map[string]any{"id": "build", "ordinal": uint64(0), "name": "Build",
				"state": ty.Enum("StepState." + state)})
			res, err := s.Call(ctx, pf.ID, m.ID, in, &session.CallOptions{Metadata: md})
			if err != nil {
				return err
			}
			_, err = res.Response(ctx)
			return err
		}()
	}

	run := &stepRun{}
	jobToken, revokeJob := h.Tokens().Issue(Grant{Plugin: "echo", Permissions: []string{"jobs"}, Job: run})
	defer revokeJob()
	if err := call(jobToken, "running"); err != nil {
		t.Fatal(err)
	}
	if len(run.steps) != 1 || run.steps[0].ID != "build" || run.steps[0].Name != "Build" || run.steps[0].State != rk.StepRunning {
		t.Fatalf("steps: %+v", run.steps)
	}
	pluginToken, revokePlugin := h.Tokens().Issue(Grant{Plugin: "echo", Permissions: []string{"jobs"}})
	defer revokePlugin()
	if err := call(pluginToken, "running"); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a step by a plugin's token: %v", err)
	}
}
