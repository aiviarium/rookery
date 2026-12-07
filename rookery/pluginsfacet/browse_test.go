package pluginsfacet_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/pluginfake"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
)

// countingRuntime counts evaluations and the most that ran at once.
type countingRuntime struct {
	*pluginfake.PluginRuntime
	mu        sync.Mutex
	evaluated int
	inFlight  int
	max       int
	hold      time.Duration
}

func (r *countingRuntime) Evaluate(ctx context.Context, dir string) (*plugindef.Manifest, *plugindef.Definition, error) {
	r.mu.Lock()
	r.evaluated++
	r.inFlight++
	if r.inFlight > r.max {
		r.max = r.inFlight
	}
	hold := r.hold
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.inFlight--
		r.mu.Unlock()
	}()
	if hold > 0 {
		time.Sleep(hold)
	}
	return r.PluginRuntime.Evaluate(ctx, dir)
}

func (r *countingRuntime) counts() (evaluated, max int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.evaluated, r.max
}

func newRuntimeWorld(t *testing.T, wrap func(*pluginfake.PluginRuntime) facet.PluginRuntime) *world {
	t.Helper()
	t.Parallel()
	return newSerialWorldWith(t, wrap)
}

// browseLabels order p01 to p07 by label, ignoring case.
var browseLabels = map[string]string{
	"p01": "Echo",
	"p02": "alpha",
	"p03": "Delta",
	"p04": "charlie",
	"p05": "Bravo",
	"p06": "foxtrot",
	"p07": "Golf",
}

// writeBrowsePlugins writes n plugins whose labels sort differently from
// their ids, one with a searchable description.
func writeBrowsePlugins(t *testing.T, dir string, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("p%02d", i)
		label := browseLabels[id]
		if label == "" {
			label = fmt.Sprintf("Plugin %d", i)
		}
		description := "Plugin " + id
		if id == "p03" {
			description = "A searchable lantern"
		}
		manifest := fmt.Sprintf(`{"id":%q,"version":"1.0.0","name":%q,"description":%q,"entry":{"definition":"plugin.ts"},"permissions":["jobs"]}`, id, label, description)
		for name, data := range map[string]string{
			id + "/plugin.json": manifest,
			id + "/plugin.ts":   "// evaluated by the test's runtime\n",
		} {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// defineBrowse gives each browse plugin an empty definition.
func defineBrowse(w *world, n int) {
	for i := 1; i <= n; i++ {
		w.rt.Define(fmt.Sprintf("p%02d", i), "1.0.0", &plugindef.Definition{})
	}
}

func addBrowseSource(t *testing.T, w *world, dir string) [16]byte {
	t.Helper()
	add := w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{
		"kind": w.t.Enum("SourceKind.folder"), "location": dir,
	}))
	added, err := w.t.Fields("SourceAdded", add)
	if err != nil {
		t.Fatal(err)
	}
	src := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	return src
}

func browsePage(t *testing.T, w *world, in map[string]any) map[string]any {
	t.Helper()
	v := w.must(t, "Sources.plugins", w.t.MustStruct("SourcePluginsQuery", in))
	page, err := w.t.Fields("SourcePluginsPage", v)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func browseNames(t *testing.T, w *world, page map[string]any) []string {
	t.Helper()
	var out []string
	for _, x := range sval.List(page, "items") {
		p, err := w.t.Fields("SourcePlugin", x)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, sval.String(p, "name"))
	}
	return out
}

func TestSourcePluginsPagingSearchAndInstalled(t *testing.T) {
	w := newWorld(t)
	w.define()
	defineBrowse(w, 7)
	dir := t.TempDir()
	writeBrowsePlugins(t, dir, 7)
	src := addBrowseSource(t, w, dir)

	page := browsePage(t, w, map[string]any{"source": value.UUID(src), "limit": uint64(3)})
	// alpha, Bravo, charlie: the label's case does not decide the order.
	if got, want := browseNames(t, w, page), []string{"p02", "p05", "p04"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("the first page: %v, want %v", got, want)
	}
	if sval.Uint(page, "total") != 7 || sval.String(page, "next") == "" {
		t.Fatalf("the first page's total and next: %v", page)
	}

	var all []string
	cursor := ""
	for {
		in := map[string]any{"source": value.UUID(src), "limit": uint64(3)}
		if cursor != "" {
			in["cursor"] = cursor
		}
		page := browsePage(t, w, in)
		if sval.Uint(page, "total") != 7 {
			t.Fatalf("a later page's total: %v", page)
		}
		all = append(all, browseNames(t, w, page)...)
		if cursor = sval.String(page, "next"); cursor == "" {
			break
		}
	}
	if want := []string{"p02", "p05", "p04", "p03", "p01", "p06", "p07"}; fmt.Sprint(all) != fmt.Sprint(want) {
		t.Fatalf("the whole list: %v, want %v", all, want)
	}

	if got := browseNames(t, w, browsePage(t, w, map[string]any{"source": value.UUID(src), "search": "lantern"})); fmt.Sprint(got) != "[p03]" {
		t.Fatalf("searching a description: %v", got)
	}
	if got := browseNames(t, w, browsePage(t, w, map[string]any{"source": value.UUID(src), "search": "CHARLIE"})); fmt.Sprint(got) != "[p04]" {
		t.Fatalf("searching a label, ignoring case: %v", got)
	}

	rs := w.review(t, src, "", "p03")
	w.succeeds(t, w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{
		"source": value.UUID(src), "plugins": w.accepted(rs),
	})))
	installedPage := browsePage(t, w, map[string]any{"source": value.UUID(src), "installed": true})
	if got := browseNames(t, w, installedPage); fmt.Sprint(got) != "[p03]" {
		t.Fatalf("only installed: %v", got)
	}
	p, _ := w.t.Fields("SourcePlugin", sval.List(installedPage, "items")[0])
	if sval.String(p, "installed") != "1.0.0" {
		t.Fatalf("the installed version: %v", p)
	}
	if got := browseNames(t, w, browsePage(t, w, map[string]any{"source": value.UUID(src), "installed": false})); len(got) != 6 {
		t.Fatalf("only not installed: %v", got)
	}

	if _, err := w.call(t, "Sources.plugins", w.t.MustStruct("SourcePluginsQuery", map[string]any{"source": value.UUID(pluginsfacet.NewID())})); session.Code(err) != status.NotFound {
		t.Fatalf("an unknown source: %v", err)
	}
}

func TestSourcePluginsRunsNoPluginCode(t *testing.T) {
	var counter *countingRuntime
	w := newRuntimeWorld(t, func(rt *pluginfake.PluginRuntime) facet.PluginRuntime {
		counter = &countingRuntime{PluginRuntime: rt}
		return counter
	})
	w.define()
	defineBrowse(w, 3)
	dir := t.TempDir()
	writeBrowsePlugins(t, dir, 3)
	src := addBrowseSource(t, w, dir)
	browsePage(t, w, map[string]any{"source": value.UUID(src)})
	if evaluated, _ := counter.counts(); evaluated != 0 {
		t.Fatalf("listing a source evaluated %d plugins", evaluated)
	}
}

func TestReviewRunsFourAtOnceKeepsOrderAndCaches(t *testing.T) {
	var counter *countingRuntime
	w := newRuntimeWorld(t, func(rt *pluginfake.PluginRuntime) facet.PluginRuntime {
		counter = &countingRuntime{PluginRuntime: rt, hold: 20 * time.Millisecond}
		return counter
	})
	w.define()
	defineBrowse(w, 8)
	dir := t.TempDir()
	writeBrowsePlugins(t, dir, 8)
	src := addBrowseSource(t, w, dir)

	ids := []string{"p05", "p02", "p08", "p01", "p07", "p03", "p06", "p04"}
	v := w.must(t, "Plugins.review", w.t.MustStruct("ReviewPlugins", map[string]any{
		"source": value.UUID(src), "plugins": anyList(ids),
	}))
	var got []string
	for _, x := range v.([]any) {
		p, err := w.t.Fields("PluginReview", x)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, sval.String(p, "plugin"))
	}
	if fmt.Sprint(got) != fmt.Sprint(ids) {
		t.Fatalf("the reviews' order: %v, want %v", got, ids)
	}
	if _, most := counter.counts(); most > 4 || most < 2 {
		t.Fatalf("reviews ran %d at once", most)
	}

	// The same commit and plugin files reuse the review.
	before, _ := counter.counts()
	w.review(t, src, "", "p01")
	after, _ := counter.counts()
	if after != before {
		t.Fatalf("a second review evaluated %d more plugins", after-before)
	}

	// A read of the source forgets the reviews, even at the same commit.
	w.succeeds(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(src)})))
	w.review(t, src, "", "p01")
	if final, _ := counter.counts(); final <= after {
		t.Fatalf("a review after a re-read did not evaluate again: %d, %d", after, final)
	}
}
