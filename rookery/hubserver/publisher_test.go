package hubserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/web"
)

// The hub names rookery serve's web root key as its modules' publisher once
// the key file is there, and keeps the web server's own answer otherwise.
func TestAuthNamesThePublisher(t *testing.T) {
	info := &web.AuthDiscovery{Modes: []string{"oidc"}, OIDC: &web.OIDCDiscoveryInfo{Issuer: "https://id.example"}}
	// Stands in for web.Server's answer: its origin check, headers and JSON.
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && o != "https://hub.example" {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(info)
	})
	file := filepath.Join(t.TempDir(), "web-root.pub")
	h := withPublisher(mux, info, file)

	get := func(path, origin string) (*httptest.ResponseRecorder, web.AuthDiscovery) {
		r := httptest.NewRequest(http.MethodGet, "https://hub.example"+path, nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var d web.AuthDiscovery
		_ = json.Unmarshal(w.Body.Bytes(), &d)
		return w, d
	}

	if _, d := get(web.AuthPath, ""); d.Modules != nil || d.OIDC == nil {
		t.Fatalf("before rookery serve wrote the key: %+v", d)
	}
	key := strings.Repeat("ab", 32)
	if err := os.WriteFile(file, []byte(key+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, d := get(web.AuthPath, "")
	if w.Code != http.StatusOK || d.Modules == nil || d.Modules.Publisher != Publisher || len(d.Modules.Keys) != 1 || d.Modules.Keys[0] != key {
		t.Fatalf("with the key: %d %+v", w.Code, d.Modules)
	}
	if d.OIDC == nil || d.OIDC.Issuer != "https://id.example" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("the rest of the answer changed: %+v %v", d, w.Header())
	}
	// The web server's origin check still applies.
	if w, _ := get(web.AuthPath, "https://evil.example"); w.Code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", w.Code)
	}
	if err := os.WriteFile(file, []byte("not a key"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, d := get(web.AuthPath, ""); d.Modules != nil {
		t.Fatalf("a malformed key was advertised: %+v", d.Modules)
	}
}
