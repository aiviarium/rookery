package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestIntegrationPeerHub runs a second `sparrow hub` beside a single
// machine's hub and links them for real: the second peers with Rookery's
// hub (sparrow.hub.federation) and mounts it with a key (sparrow.hub.mounts).
// Someone of the second hub reaches Rookery's spaces through each link, as
// a guest and as the mount's key, by Rookery's grants on resources alone
// (rookery.hub.ownership.guests_and_programs).
func TestIntegrationPeerHub(t *testing.T) {
	dir, err := os.MkdirTemp("", "rkp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	hubDir := filepath.Join(dir, "hub")
	t.Setenv("SPARROW_HUB_DIR", hubDir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	sparrow := buildSparrow(t, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	stop := startLocal(t, ctx, sparrow)
	defer stop()

	sp := func(stdin []byte, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, sparrow, args...)
		cmd.Stdin = bytes.NewReader(stdin)
		var errOut bytes.Buffer
		cmd.Stderr = &errOut
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("sparrow %s: %v: %s", strings.Join(args, " "), err, errOut.String())
		}
		return out
	}
	write := func(name string, b []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var a struct{ WebTransport, Pin string }
	readJSON(t, filepath.Join(hubDir, "running.json"), &a)

	// The other hub: its administrator, and g1, who calls through its
	// HTTP bridge.
	bDir := filepath.Join(dir, "b")
	cfg, _ := json.Marshal(map[string]any{
		"listen": []map[string]any{{"addr": "127.0.0.1:0"}}, "selfSigned": true, "web": true, "dataDir": filepath.Join(bDir, "data"),
		"bootstrap": []map[string]any{{"principal": "user:b-admin", "credentialFile": write("b-admin.token", []byte("b-admin-token"))}},
		"tokens":    []map[string]any{{"token": "g1-token", "principal": "user:g1"}},
	})
	addrFile := filepath.Join(dir, "b-addrs.json")
	hubB := exec.CommandContext(ctx, sparrow, "hub", "-config", write("b.json", cfg), "-addr-file", addrFile)
	hubB.Stderr = os.Stderr
	hubB.Cancel = func() error { return hubB.Process.Signal(os.Interrupt) }
	if err := hubB.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hubB.Process.Signal(os.Interrupt); _ = hubB.Wait() }()
	var b struct{ WebSocket, Web, CertHash string }
	for b.Web == "" {
		if raw, err := os.ReadFile(addrFile); err == nil {
			_ = json.Unmarshal(raw, &b)
		}
		wait(t, ctx, "the other hub never wrote its addresses")
	}
	bAdmin := func(args ...string) {
		sp(nil, append([]string{"admin", "-url", b.WebSocket, "-cert-hash", b.CertHash, "-token", "b-admin-token"}, args...)...)
	}

	// The mount's key, whose seed is the mount's secret.
	keyFile := filepath.Join(dir, "mount.key")
	sp(nil, "key", "new", keyFile)
	key := strings.Fields(string(sp(nil, "key", "show", keyFile)))
	program := ""
	for _, f := range key {
		if strings.HasPrefix(f, "key:") {
			program = f
		}
	}
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := hex.DecodeString(strings.Fields(string(raw))[1])
	if err != nil || program == "" {
		t.Fatalf("the key %q: %v", raw, err)
	}
	link := write("link.secret", []byte("hub-b-and-hub-a"))
	bAdmin("set-secret", "a-link", "@"+link)
	bAdmin("set-secret", "office-key", "@"+write("mount.seed", seed))
	bDoc, _ := json.Marshal(map[string]any{
		"nodes": map[string]any{
			"hub-a":  map[string]any{"peer": true, "link": map[string]any{"dial": map[string]any{"url": a.WebTransport, "pin": a.Pin, "credential": "a-link"}}},
			"office": map[string]any{"link": map[string]any{"mount": map[string]any{"key": map[string]any{"url": a.WebTransport, "pin": a.Pin, "secret": "office-key"}}}},
		},
		"grants": []map[string]any{{"principal": "user:g1", "target": "hub-a/rookery.spaces", "level": "use"},
			{"principal": "user:g1", "target": "office/rookery.spaces", "level": "use"}},
		"host": map[string]any{"protocols": []string{"http"}},
	})
	bAdmin("commit", write("b-doc.json", bDoc))

	// Rookery's hub takes the other as a peer: its administrator adds the
	// node to the hub's document, Rookery's own slice untouched.
	sp(nil, "admin", "set-secret", "hub-b-link", "@"+link)
	var doc struct{ Config map[string]any }
	if err := json.Unmarshal(sp(nil, "admin", "get"), &doc); err != nil {
		t.Fatal(err)
	}
	nodes, _ := doc.Config["nodes"].(map[string]any)
	if nodes == nil {
		nodes = map[string]any{}
	}
	nodes["hub-b"] = map[string]any{"peer": true, "link": map[string]any{"credential": "hub-b-link"}}
	doc.Config["nodes"] = nodes
	aDoc, _ := json.Marshal(doc.Config)
	sp(nil, "admin", "commit", write("a-doc.json", aDoc))

	// g1 calls rookery.spaces on Rookery's hub, once the link is up.
	bridge := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if sum := sha256.Sum256(cs.PeerCertificates[0].Raw); hex.EncodeToString(sum[:]) != b.CertHash {
				return errors.New("not the other hub's certificate")
			}
			return nil
		}}}}
	spaces := func(facet string) ([]map[string]any, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, b.Web+"/sparrow/call/"+facet+"/list", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer g1-token")
		req.Header.Set("Content-Type", "application/json")
		res, err := bridge.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		var out []map[string]any
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
			return nil, fmt.Errorf("%s: %s", res.Status, body)
		}
		return out, nil
	}
	// Rookery lets g1, as a guest, and the mount's key into one space.
	const guest = "peer:hub-b/user:g1"
	var space struct{ ID string }
	if err := json.Unmarshal(sp(nil, "call", "rookery.spaces", "create", `{"name":"Launch","kind":"project"}`), &space); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{guest, program} {
		in, _ := json.Marshal(map[string]any{"resource": "space://" + strings.ReplaceAll(space.ID, "-", ""), "principal": who, "level": "view"})
		sp(nil, "call", "rookery.access", "grant", string(in))
	}
	for _, f := range []string{"hub-a/rookery.spaces", "office/rookery.spaces"} {
		for {
			l, err := spaces(f)
			if err == nil && len(l) == 1 && l[0]["name"] == "Launch" {
				break
			}
			wait(t, ctx, fmt.Sprintf("g1 never saw the space through %s: %v %v", f, l, err))
		}
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// wait sleeps a moment, and fails the test with msg once ctx ends.
func wait(t *testing.T, ctx context.Context, msg string) {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatal(msg)
	case <-time.After(200 * time.Millisecond):
	}
}
