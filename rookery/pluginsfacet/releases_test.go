package pluginsfacet_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
)

// releases are a repository's published releases, as GitHub or a mirror
// serve them: the latest tag, and each tag's SHA256SUMS when it has one.
type releases struct {
	mu     sync.Mutex
	latest string
	sums   map[string]string
}

func (r *releases) set(latest string, withSums bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.latest = latest
	if withSums {
		sum := sha256.Sum256([]byte("tools " + latest))
		r.sums[latest] = hex.EncodeToString(sum[:]) + "  tools-linux-amd64\n"
	}
}

// serve answers GitHub's API and downloads under /gh, and a mirror under
// /mirror.
func (r *releases) serve(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	file := func(rw http.ResponseWriter, tag, name string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sums[tag]; ok && name == "SHA256SUMS" {
			fmt.Fprint(rw, s)
			return
		}
		http.NotFound(rw, nil)
	}
	mux.HandleFunc("/gh/api/repos/acme/tools/releases/latest", func(rw http.ResponseWriter, _ *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		_ = json.NewEncoder(rw).Encode(map[string]string{"tag_name": r.latest, "html_url": "https://github.invalid/" + r.latest})
	})
	mux.HandleFunc("/gh/dl/acme/tools/releases/download/", func(rw http.ResponseWriter, req *http.Request) {
		tag, name, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/gh/dl/acme/tools/releases/download/"), "/")
		file(rw, tag, name)
	})
	mux.HandleFunc("/mirror/", func(rw http.ResponseWriter, req *http.Request) {
		rest := strings.TrimPrefix(req.URL.Path, "/mirror/")
		if rest == "latest" {
			r.mu.Lock()
			fmt.Fprintln(rw, r.latest)
			r.mu.Unlock()
			return
		}
		tag, name, _ := strings.Cut(rest, "/")
		file(rw, tag, name)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// tagged commits the plugins at a version and tags it, annotated.
func tagged(t *testing.T, repo, version string) string {
	t.Helper()
	writePlugins(t, repo, `{"id":"notes","version":"`+version+`","name":"Notes","entry":{"definition":"plugin.ts","client":"client.js"},"permissions":["jobs"]}`,
		`{"id":"shelf","version":"`+version+`","name":"Shelf","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`)
	run := func(args ...string) string {
		t.Helper()
		out, err := execGit(repo, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if _, err := os.Stat(repo + "/.git"); err != nil {
		run("init", "-q", "-b", "main")
	}
	run("add", ".")
	run("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", version)
	run("-c", "user.name=t", "-c", "user.email=t@example.invalid", "tag", "-a", "v"+version, "-m", version)
	return run("rev-parse", "HEAD")
}

func (w *world) defineReleases() {
	for _, v := range []string{"1.0.0", "1.1.0"} {
		w.rt.Define("notes", v, &plugindef.Definition{})
		w.rt.Define("shelf", v, books("1.0.0", schema.Named(schema.TypeInt), int64(1)))
	}
}

func TestAGitSourceThatFollowsGitHubReleases(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("no git")
	}
	repo := t.TempDir()
	rel := &releases{sums: map[string]string{}}
	srv := rel.serve(t)
	// git reaches the GitHub repository at the local one.
	t.Cleanup(pluginsfacet.SetGitHub(srv.URL+"/gh/api", srv.URL+"/gh/dl", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=url.file://"+repo+".insteadOf", "GIT_CONFIG_VALUE_0=https://github.com/acme/tools"))
	w := newSerialWorld(t)
	w.defineReleases()
	c1 := tagged(t, repo, "1.0.0")
	rel.set("v1.0.0", true)

	add := func(f map[string]any) (any, error) {
		f["kind"] = w.t.Enum("SourceKind.git")
		return w.call(t, "Sources.add", w.t.MustStruct("AddSource", f))
	}
	for _, bad := range []map[string]any{
		{"location": "https://github.com/acme/tools", "releases": true, "ref": "main"},
		{"location": "https://git.example/acme/tools.git", "releases": true},
		{"location": "https://github.com/acme/tools", "releaseUrl": srv.URL + "/mirror"},
	} {
		if _, err := add(bad); session.Code(err) != status.InvalidArgument {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	res, err := add(map[string]any{"location": "https://github.com/acme/tools", "releases": true})
	if err != nil {
		t.Fatal(err)
	}
	added, _ := w.t.Fields("SourceAdded", res)
	srcID := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	src := w.source(t, srcID)
	if sval.String(src, "commit") != c1 || sval.String(src, "version") != "1.0.0" || src["releases"] != true {
		t.Fatalf("the source: %v (want %s)", src, c1)
	}

	rs := w.review(t, srcID, "", "shelf")
	w.succeeds(t, w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": w.accepted(rs)})))
	if p := w.plugins(t)["shelf"]; sval.String(p, "release") != "1.0.0" {
		t.Fatalf("shelf: %v", p)
	}
	avail, err := pluginsfacet.Available(w.p, w.recs)(w.e.Ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := avail["shelf"].Source
	want := sha256.Sum256([]byte("tools v1.0.0"))
	if s.Version != "1.0.0" || s.Release != srv.URL+"/gh/dl/acme/tools/releases/download/v1.0.0/" || s.SHA256["tools-linux-amd64"] != hex.EncodeToString(want[:]) {
		t.Fatalf("shelf's source: %+v", s)
	}

	// A release whose SHA256SUMS isn't there yet is the source's problem,
	// and the source stays where it is.
	c2 := tagged(t, repo, "1.1.0")
	rel.set("v1.1.0", false)
	check := func() any {
		return w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)}))
	}
	w.jobFails(t, check(), "plugins.source_unreadable")
	src = w.source(t, srcID)
	if p, _ := w.t.Fields("Failure", src["problem"]); !strings.Contains(sval.String(p, "message"), "has no SHA256SUMS yet") || sval.String(src, "commit") != c1 || src["latest"] != nil {
		t.Fatalf("without SHA256SUMS: %v", src)
	}

	// Once it is complete, a check sees it, and accepting its version
	// moves the source and its plugins to it.
	rel.set("v1.1.0", true)
	w.succeeds(t, check())
	src = w.source(t, srcID)
	if sval.String(src, "latest") != c2 || sval.String(src, "latestVersion") != "1.1.0" || sval.String(src, "version") != "1.0.0" {
		t.Fatalf("after the release: %v", src)
	}
	rs = w.review(t, srcID, c2, "shelf")
	w.succeeds(t, w.must(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{"source": value.UUID(srcID), "commit": c2, "plugins": w.accepted(rs)})))
	src = w.source(t, srcID)
	if sval.String(src, "commit") != c2 || sval.String(src, "version") != "1.1.0" || src["latestVersion"] != nil {
		t.Fatalf("accepted: %v", src)
	}
	avail, _ = pluginsfacet.Available(w.p, w.recs)(w.e.Ctx)
	if s := avail["shelf"].Source; s.Version != "1.1.0" || s.Commit != c2 || !strings.HasSuffix(s.Release, "/v1.1.0/") {
		t.Fatalf("shelf's source after accept: %+v", s)
	}

	// A release whose plugins say another version is refused.
	run := func(args ...string) {
		if out, err := execGit(repo, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "1.2.0")
	run("-c", "user.name=t", "-c", "user.email=t@example.invalid", "tag", "-a", "v1.2.0", "-m", "1.2.0")
	rel.set("v1.2.0", true)
	w.jobFails(t, check(), "plugins.source_unreadable")
	src = w.source(t, srcID)
	if p, _ := w.t.Fields("Failure", src["problem"]); !strings.Contains(sval.String(p, "message"), "not its version 1.2.0") || sval.String(src, "commit") != c2 {
		t.Fatalf("a release of another version: %v", src)
	}
}

func TestAGitSourceThatFollowsAMirror(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("no git")
	}
	w := newWorld(t)
	w.defineReleases()
	repo := t.TempDir()
	rel := &releases{sums: map[string]string{}}
	srv := rel.serve(t)
	c1 := tagged(t, repo, "1.0.0")
	rel.set("v1.0.0", true)
	res := w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.git"), "location": "file://" + repo,
		"releases": true, "releaseUrl": srv.URL + "/mirror/"}))
	added, _ := w.t.Fields("SourceAdded", res)
	srcID := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	src := w.source(t, srcID)
	if sval.String(src, "commit") != c1 || sval.String(src, "version") != "1.0.0" || sval.String(src, "releaseUrl") != srv.URL+"/mirror" {
		t.Fatalf("the source: %v", src)
	}
	// A pre-release the mirror names as latest is passed over.
	tagged(t, repo, "1.1.0")
	rel.set("v1.1.0-rc.1", true)
	w.jobFails(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)})), "plugins.source_unreadable")
	if src := w.source(t, srcID); sval.String(src, "commit") != c1 || src["latest"] != nil {
		t.Fatalf("after a pre-release: %v", src)
	}
}

func TestAGitSourceSwitchesToReleasesInPlace(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("no git")
	}
	w := newWorld(t)
	w.defineReleases()
	repo := t.TempDir()
	rel := &releases{sums: map[string]string{}}
	srv := rel.serve(t)
	c1 := tagged(t, repo, "1.0.0")
	res := w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.git"), "location": "file://" + repo}))
	added, _ := w.t.Fields("SourceAdded", res)
	srcID := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	set := func(f map[string]any) any {
		f["source"] = value.UUID(srcID)
		return w.must(t, "Sources.set", w.t.MustStruct("SetSource", f))
	}
	follow := map[string]any{"releases": true, "releaseUrl": srv.URL + "/mirror/"}

	// Its commit already is the newest release: it only learns which.
	rel.set("v1.0.0", true)
	w.succeeds(t, set(follow))
	src := w.source(t, srcID)
	if sval.String(src, "commit") != c1 || sval.String(src, "version") != "1.0.0" || src["latest"] != nil || src["releases"] != true {
		t.Fatalf("switched: %v", src)
	}
	// A newer release is a candidate to accept; setting the same again reads again.
	c2 := tagged(t, repo, "1.1.0")
	rel.set("v1.1.0", true)
	w.succeeds(t, set(map[string]any{"releases": true, "releaseUrl": srv.URL + "/mirror"}))
	if src := w.source(t, srcID); sval.String(src, "commit") != c1 || sval.String(src, "latest") != c2 || sval.String(src, "latestVersion") != "1.1.0" {
		t.Fatalf("after a newer release: %v", src)
	}
	// Back to a ref: the release is forgotten, the commit stays.
	w.succeeds(t, set(map[string]any{"ref": "main"}))
	if src := w.source(t, srcID); sval.String(src, "commit") != c1 || src["releases"] != nil || src["version"] != nil || sval.String(src, "latest") != c2 {
		t.Fatalf("back to a ref: %v", src)
	}
	if _, err := w.call(t, "Sources.set", w.t.MustStruct("SetSource", map[string]any{"source": value.UUID(srcID), "ref": "main", "releases": true})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a ref and releases: %v", err)
	}
}

// bundle is a release's rookery-plugin.tar.gz with notes and shelf at a
// version.
func bundle(t *testing.T, version string) []byte {
	t.Helper()
	files := map[string]string{}
	for n, b := range heronFiles(t, map[string]string{
		"notes/plugin.json": `{"id":"notes","version":"` + version + `","name":"Notes","entry":{"definition":"plugin.ts","client":"client.js"},"permissions":["jobs"]}`,
		"notes/plugin.ts":   "// evaluated by the test's runtime\n",
		"notes/client.js":   "export default {}\n",
		"shelf/plugin.json": `{"id":"shelf","version":"` + version + `","name":"Shelf","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`,
		"shelf/plugin.ts":   "// evaluated by the test's runtime\n",
	}) {
		files["rookery-plugin/"+n] = b
	}
	return tgz(t, files)
}

func TestAReleaseSource(t *testing.T) {
	w := newWorld(t)
	w.defineReleases()
	var mu sync.Mutex
	latest, files := "", map[string][]byte{}
	publish := func(tag string, b []byte, listed bool) {
		mu.Lock()
		defer mu.Unlock()
		latest = tag
		files[tag+"/"+pluginsfacet.BundleFile] = b
		sum := sha256.Sum256(b)
		if listed {
			files[tag+"/SHA256SUMS"] = []byte(hex.EncodeToString(sum[:]) + "  " + pluginsfacet.BundleFile + "\n")
		} else {
			files[tag+"/SHA256SUMS"] = []byte(hex.EncodeToString(sum[:]) + "  tools-linux-amd64\n")
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		rest := strings.TrimPrefix(req.URL.Path, "/pkg/")
		if rest == "latest/latest" {
			fmt.Fprintln(rw, latest)
			return
		}
		if b, ok := files[rest]; ok {
			_, _ = rw.Write(b)
			return
		}
		http.NotFound(rw, req)
	}))
	t.Cleanup(srv.Close)

	add := func(f map[string]any) (any, error) {
		f["kind"] = w.t.Enum("SourceKind.release")
		return w.call(t, "Sources.add", w.t.MustStruct("AddSource", f))
	}
	if _, err := add(map[string]any{"location": srv.URL + "/pkg", "ref": "main"}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a release source with a ref: %v", err)
	}
	if _, err := add(map[string]any{"location": "/srv/plugins"}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a release source that is no URL: %v", err)
	}

	publish("v1.0.0", bundle(t, "1.0.0"), true)
	res, err := add(map[string]any{"location": srv.URL + "/pkg/"})
	if err != nil {
		t.Fatal(err)
	}
	added, _ := w.t.Fields("SourceAdded", res)
	srcID := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	src := w.source(t, srcID)
	c1 := sval.String(src, "commit")
	if !strings.HasPrefix(c1, "sha256:") || sval.String(src, "version") != "1.0.0" || src["releases"] != true || sval.String(src, "location") != srv.URL+"/pkg" {
		t.Fatalf("the source: %v", src)
	}
	if ps := sval.List(src, "plugins"); len(ps) != 2 {
		t.Fatalf("its plugins: %v", ps)
	}

	// A release whose SHA256SUMS doesn't list the archive is refused.
	publish("v1.1.0", bundle(t, "1.1.0"), false)
	w.jobFails(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)})), "plugins.source_unreadable")

	// A newer release is a candidate, with its version.
	publish("v1.1.0", bundle(t, "1.1.0"), true)
	w.succeeds(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)})))
	src = w.source(t, srcID)
	if sval.String(src, "commit") != c1 || sval.String(src, "latestVersion") != "1.1.0" || sval.String(src, "latest") == "" {
		t.Fatalf("after v1.1.0: %v", src)
	}
}
