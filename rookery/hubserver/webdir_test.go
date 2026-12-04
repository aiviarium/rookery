package hubserver

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

func buildOf(t *testing.T, store *webbuild.Store, page string) webbuild.Staged {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: "index.html", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(page))}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte(page))
	_ = tw.Close()
	_ = zw.Close()
	g, err := store.Stage(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func get(h http.Handler) (int, string, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	return rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control")
}

// Without Hub.WebDir the hub serves the build the store's current link
// names, and a switch shows at the next request.
func TestHubServesTheCurrentWebBuild(t *testing.T) {
	hubDir := t.TempDir()
	store := &webbuild.Store{Dir: WebBuildsDir(hubDir)}
	if err := store.Init(); err != nil {
		t.Fatal(err)
	}
	h := webDir(webServeDir(&config.Hub{}, hubDir))
	if code, _, _ := get(h); code != http.StatusNotFound {
		t.Fatalf("before the first build: %d", code)
	}
	v1, err := store.Install(buildOf(t, store, "one"), "ada", "upload")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := store.Install(buildOf(t, store, "two"), "ada", "upload")
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := get(h); code != http.StatusNotFound {
		t.Fatalf("a build that is not switched to: %d", code)
	}
	for _, v := range []struct{ id, page string }{{v1.ID, "one"}, {v2.ID, "two"}, {v1.ID, "one"}} {
		if err := store.Use(v.id); err != nil {
			t.Fatal(err)
		}
		code, body, cache := get(h)
		if code != http.StatusOK || !strings.Contains(body, v.page) || cache != "no-cache" {
			t.Fatalf("%s: %d %q %q", v.id, code, body, cache)
		}
	}
	// Hub.WebDir wins.
	if got := webServeDir(&config.Hub{WebDir: "/srv/web"}, hubDir); got != "/srv/web" {
		t.Fatalf("%s", got)
	}
	if got := webServeDir(&config.Hub{}, hubDir); got != filepath.Join(hubDir, "web", "current") {
		t.Fatalf("%s", got)
	}
}
