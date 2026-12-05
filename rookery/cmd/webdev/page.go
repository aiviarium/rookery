package main

import (
	"io/fs"
	"net/http"
)

// desktopConfig is what a desktop app's Go side gives its page
// (window.sparrowHost.HubConfig): here a remote hub, this one, signed in as
// the owner.
func desktopConfig(origin, token string) map[string]any {
	return map[string]any{
		"local":  map[string]any{"baseUrl": origin, "principal": "user:local"},
		"remote": map[string]any{"baseUrl": origin, "token": token, "name": "rookery webdev", "auth": "bearer"},
		"savedProfiles": []any{map[string]any{"id": "webdev", "name": "rookery webdev", "kind": "direct",
			"baseUrl": origin, "token": token, "auth": "bearer"}},
		"peers":           []any{},
		"routes":          []string{"direct"},
		"activeProfileId": "webdev",
		"configPath":      "(webdev)",
	}
}

// static serves a directory: index.html at /, never cached, and the rest
// revalidated.
func static(dir fs.FS) http.Handler {
	files := http.FileServerFS(dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-store")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
