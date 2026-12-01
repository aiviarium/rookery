package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
)

// desktopConfig is what the desktop's Go side gives its page (App.HubConfig
// in Sparrow's desktop/app.go): here a remote hub, this one, signed in as
// the owner, with the web root to check modules against.
func desktopConfig(origin, token, rootKey string) map[string]any {
	return map[string]any{
		"local":    map[string]any{"baseUrl": origin, "principal": "user:local"},
		"remote":   map[string]any{"baseUrl": origin, "token": token, "name": "rookery webdev", "auth": "bearer"},
		"rootKeys": []string{rootKey},
		"savedProfiles": []any{map[string]any{"id": "webdev", "name": "rookery webdev", "kind": "direct",
			"baseUrl": origin, "token": token, "auth": "bearer", "rootKeys": []string{rootKey}}},
		"peers":           []any{},
		"routes":          []string{"direct"},
		"activeProfileId": "webdev",
		"configPath":      "(webdev)",
	}
}

// stub stands in for window.sparrowHost, the page's host (the desktop's Go side). Every
// call that would change the saved hubs returns the same configuration;
// sign-in and the WebTransport bridge are absent, so the page connects
// straight to this hub.
const stub = `<script>
(() => {
  const cfg = %s;
  const same = async () => cfg;
  window.sparrowHost = {
    on: () => () => {},
    HubConfig: same, SaveRemote: same, AddPeer: same, AddUserLink: same, RemovePeer: same, SelectProfile: same,
    DeleteProfile: same, RenameProfile: same, UpdateSettings: same, SignOut: same, ClearRemote: same,
    ParseConnectURI: async () => ({}), DiscoverAuth: async () => ({ modes: ['bearer'] }), BuildConnectURI: async () => '',
    PendingConnectURI: async () => '', EnterRecovery: () => {}, LeaveRecovery: () => {},
    CancelOIDCLogin: () => {}, ReopenOIDCLogin: () => {}, ConsumeOIDCToken: async () => ({}),
    StartOIDCLogin: async () => { throw new Error('webdev signs in with a token') },
    WaitOIDCLogin: async () => { throw new Error('webdev signs in with a token') },
    // No Go bridge here: a browser without WebTransport (WebKit) then connects straight to the hub.
    EnsureWTBridge: async () => { throw new Error('webdev has no WebTransport bridge') },
    EscapeHotkey: () => {}, UserLinkState: async () => ({}),
  };
})();
</script>
`

// page serves Sparrow's web client, with the stub before the page's first
// module script.
func page(dist fs.FS, cfg map[string]any) http.Handler {
	files := http.FileServer(http.FS(dist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			files.ServeHTTP(w, r)
			return
		}
		raw, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		c := cfg
		if k := r.URL.Query().Get("rootKey"); k != "" {
			// Another root to trust, for the e2e's check that a module
			// signed by a key the client does not trust is refused.
			c = map[string]any{}
			for n, v := range cfg {
				c[n] = v
			}
			c["rootKeys"] = []string{k}
		}
		js, _ := json.Marshal(c)
		tag := []byte(`<script type="module">`)
		i := bytes.Index(raw, tag)
		if i < 0 {
			http.Error(w, "the desktop page has no module script", http.StatusInternalServerError)
			return
		}
		out := append([]byte{}, raw[:i]...)
		out = append(out, []byte(fmt.Sprintf(stub, js))...)
		out = append(out, raw[i:]...)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(out)
	})
}
